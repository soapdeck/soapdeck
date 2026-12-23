package soapclient

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type pki struct {
	caPEM, srvCert, srvKey, cliCert, cliKey []byte
	caCert                                  *x509.Certificate
}

func eku(isCA bool, u x509.ExtKeyUsage) []x509.ExtKeyUsage {
	if isCA {
		return nil
	}
	return []x509.ExtKeyUsage{u}
}

func issue(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey, cn string, isCA bool, usage x509.ExtKeyUsage) (*x509.Certificate, *ecdsa.PrivateKey, []byte, []byte) {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: isCA, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: eku(isCA, usage),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, DNSNames: []string{"localhost"}}
	parent, pk := tpl, k
	if ca != nil {
		parent, pk = ca, caKey
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, parent, &k.PublicKey, pk)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	kb, _ := x509.MarshalECPrivateKey(k)
	return c, k, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
}

func TestMutualTLSAndWSSecurity(t *testing.T) {
	ca, caKey, caPEM, _ := issue(t, nil, nil, "Test CA", true, x509.ExtKeyUsageServerAuth)
	srvC, _, srvCertPEM, srvKeyPEM := issue(t, ca, caKey, "localhost", false, x509.ExtKeyUsageServerAuth)
	_ = srvC
	_, _, cliCertPEM, cliKeyPEM := issue(t, ca, caKey, "client-1", false, x509.ExtKeyUsageClientAuth)

	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	srvPair, err := tls.X509KeyPair(srvCertPEM, srvKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	var gotBody, gotCT, gotAction, gotCN string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody, gotCT, gotAction = string(b), r.Header.Get("Content-Type"), r.Header.Get("SOAPAction")
		gotCN = r.TLS.PeerCertificates[0].Subject.CommonName
		w.Header().Set("Content-Type", "application/soap+xml")
		w.WriteHeader(500)
		io.WriteString(w, `<env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope"><env:Body><env:Fault><env:Code><env:Value>env:Sender</env:Value></env:Code><env:Reason><env:Text xml:lang="en">bad input</env:Text></env:Reason></env:Fault></env:Body></env:Envelope>`)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{srvPair}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert}
	srv.StartTLS()
	defer srv.Close()

	env := `<soapenv:Envelope xmlns:soapenv="http://www.w3.org/2003/05/soap-envelope"><soapenv:Header/><soapenv:Body><x/></soapenv:Body></soapenv:Envelope>`
	req := Request{Endpoint: srv.URL, SOAPVersion: "1.2", Action: "urn:go", Body: env,
		TLS:      TLSConfig{CAPEM: string(caPEM), ClientCertPEM: string(cliCertPEM), ClientKeyPEM: string(cliKeyPEM)},
		Security: Security{UsernameToken: true, Username: "bob", Password: "p<w", PasswordType: "digest", Timestamp: true}}

	resp, err := Send(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if gotCN != "client-1" {
		t.Errorf("server saw client CN %q", gotCN)
	}
	if !strings.Contains(gotCT, `application/soap+xml`) || !strings.Contains(gotCT, `action="urn:go"`) || gotAction != "" {
		t.Errorf("headers: ct=%q action=%q", gotCT, gotAction)
	}
	for _, w := range []string{"<wsse:Username>bob</wsse:Username>", "PasswordDigest", "<wsu:Timestamp", "<soapenv:Header><wsse:Security"} {
		if !strings.Contains(gotBody, w) {
			t.Errorf("body missing %q:\n%s", w, gotBody)
		}
	}
	if resp.Fault == nil || resp.Fault.Reason != "bad input" || resp.Fault.Code != "env:Sender" {
		t.Errorf("fault: %+v", resp.Fault)
	}
	if resp.TLS == nil || !resp.TLS.ClientCert || len(resp.TLS.Peer) == 0 {
		t.Errorf("tls info: %+v", resp.TLS)
	}

	// Without a client certificate the handshake must fail.
	req.TLS = TLSConfig{CAPEM: string(caPEM)}
	if _, err := Send(context.Background(), req); err == nil {
		t.Error("expected failure without client cert")
	}
	// Without the CA, verification must fail.
	req.TLS = TLSConfig{}
	if _, err := Send(context.Background(), req); err == nil {
		t.Error("expected untrusted server error")
	}
}

// A server that names other CAs in its certificate request must still get the configured client
// certificate: Go's default would quietly send none, unlike the connection test.
func TestClientCertSentWhenIssuerNotInServerCAList(t *testing.T) {
	ca, caKey, caPEM, _ := issue(t, nil, nil, "Test CA", true, x509.ExtKeyUsageServerAuth)
	_, _, srvCertPEM, srvKeyPEM := issue(t, ca, caKey, "localhost", false, x509.ExtKeyUsageServerAuth)
	_, _, cliCertPEM, cliKeyPEM := issue(t, ca, caKey, "client-1", false, x509.ExtKeyUsageClientAuth)
	other, _, _, _ := issue(t, nil, nil, "Some Other CA", true, x509.ExtKeyUsageServerAuth)
	listed := x509.NewCertPool()
	listed.AddCert(other)
	srvPair, err := tls.X509KeyPair(srvCertPEM, srvKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	var got int
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = len(r.TLS.PeerCertificates)
		w.Header().Set("Content-Type", "text/xml")
		io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`)
	}))
	// RequestClientCert asks without verifying; ClientCAs only fills the CA list sent to the client.
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{srvPair}, ClientCAs: listed, ClientAuth: tls.RequestClientCert}
	srv.StartTLS()
	defer srv.Close()

	for _, v := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		srv.TLS.MaxVersion = v
		srv.CloseClientConnections()
		got = -1
		req := Request{Endpoint: srv.URL, SOAPVersion: "1.1", Body: `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`,
			TLS: TLSConfig{CAPEM: string(caPEM), ClientCertPEM: string(cliCertPEM), ClientKeyPEM: string(cliKeyPEM)}}
		if _, err := Send(context.Background(), req); err != nil {
			t.Fatalf("%s: %v", tls.VersionName(v), err)
		}
		if got != 1 {
			t.Errorf("%s: server received %d client certificates, want 1", tls.VersionName(v), got)
		}
	}
}
