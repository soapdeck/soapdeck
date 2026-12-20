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
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type probePKI struct {
	caCert *x509.Certificate
	caKey  *ecdsa.PrivateKey
	caPEM  string
}

func newProbeCA(t *testing.T, cn string) probePKI {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	c, _ := x509.ParseCertificate(der)
	return probePKI{c, k, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
}

func (p probePKI) issue(t *testing.T, cn string, server bool) (tls.Certificate, string, string) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	if server {
		tpl.DNSNames = []string{"localhost"}
		tpl.IPAddresses = nil
		tpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	} else {
		tpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, p.caCert, &k.PublicKey, p.caKey)
	kd, _ := x509.MarshalECPrivateKey(k)
	cp := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	kp := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}))
	c, err := tls.X509KeyPair([]byte(cp), []byte(kp))
	if err != nil {
		t.Fatal(err)
	}
	return c, cp, kp
}

func mtlsServer(t *testing.T, serverCA probePKI, clientCA probePKI) *httptest.Server {
	t.Helper()
	sc, _, _ := serverCA.issue(t, "localhost", true)
	pool := x509.NewCertPool()
	pool.AddCert(clientCA.caCert)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{sc}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestProbeDiagnosesEachStage(t *testing.T) {
	serverCA, clientCA := newProbeCA(t, "Server Root"), newProbeCA(t, "Client Root")
	srv := mtlsServer(t, serverCA, clientCA)
	url := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	_, ccert, ckey := clientCA.issue(t, "me", false)
	has := func(r *ProbeResult, sub string) bool {
		for _, h := range r.Hints {
			if strings.Contains(h, sub) {
				return true
			}
		}
		return false
	}
	ctx := context.Background()

	// 1. nothing configured: untrusted server AND a client cert is demanded
	r, err := Probe(ctx, Request{Endpoint: url, Proxy: "none"})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Reached || r.Verified || !strings.Contains(r.VerifyError, "unknown authority") || !r.ClientCertRequested || len(r.Chain) == 0 {
		t.Fatalf("stage1: %+v", r)
	}
	if !has(r, "not signed by a CA") || !has(r, "asks for a client certificate") {
		t.Fatalf("stage1 hints: %v", r.Hints)
	}
	if len(r.AcceptableCAs) == 0 || !strings.Contains(r.AcceptableCAs[0], "Client Root") {
		t.Fatalf("acceptable CAs: %v", r.AcceptableCAs)
	}
	if !strings.Contains(r.Chain[0].PEM, "BEGIN CERTIFICATE") || len(r.Chain[0].SHA256) != 64 {
		t.Fatal("chain details missing")
	}

	// 2. trust the server CA but present no client cert
	r, _ = Probe(ctx, Request{Endpoint: url, Proxy: "none", TLS: TLSConfig{CAPEM: serverCA.caPEM}})
	if !r.Verified || !r.ClientCertRequested || r.ClientCertConfigured || !has(r, "asks for a client certificate") {
		t.Fatalf("stage2: %+v hints=%v", r, r.Hints)
	}

	// 3. trusted + client cert from the right CA: success
	r, _ = Probe(ctx, Request{Endpoint: url, Proxy: "none", TLS: TLSConfig{CAPEM: serverCA.caPEM, ClientCertPEM: ccert, ClientKeyPEM: ckey}})
	if !r.Verified || r.HTTPStatus != 200 || !has(r, "TLS looks good") {
		t.Fatalf("stage3: %+v hints=%v", r, r.Hints)
	}

	// 4. client cert from the wrong CA is rejected with a clear hint
	rogue := newProbeCA(t, "Rogue")
	_, bc, bk := rogue.issue(t, "me", false)
	r, _ = Probe(ctx, Request{Endpoint: url, Proxy: "none", TLS: TLSConfig{CAPEM: serverCA.caPEM, ClientCertPEM: bc, ClientKeyPEM: bk}})
	if r.HTTPStatus == 200 || !has(r, "rejected the client certificate") {
		t.Fatalf("stage4: %+v hints=%v", r, r.Hints)
	}

	// 5. hostname mismatch
	r, _ = Probe(ctx, Request{Endpoint: srv.URL, Proxy: "none", TLS: TLSConfig{CAPEM: serverCA.caPEM}}) // 127.0.0.1 is not in the SAN
	if r.Verified || !has(r, "host name") {
		t.Fatalf("stage5: %+v hints=%v", r, r.Hints)
	}

	// bad input
	if _, err := Probe(ctx, Request{Endpoint: "http://x/"}); err == nil {
		t.Fatal("http URL should be refused")
	}
	if _, err := Probe(ctx, Request{Endpoint: url, TLS: TLSConfig{PKCS12File: "nope.p12"}}); err == nil {
		t.Fatal("missing file should be an error")
	}
}

// Legacy certificates carry only a CN (no SANs). Go rejects those for host-name matching, so trusting the CA
// is not enough: the profile needs "ignore host name mismatch".
func TestCNOnlyCertificateNeedsHostnameOptOut(t *testing.T) {
	ca := newProbeCA(t, "Legacy Root")
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "ws.example.org"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, ca.caCert, &k.PublicKey, ca.caKey)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<ok/>")) }))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: k}}}
	srv.StartTLS()
	defer srv.Close()
	ctx := context.Background()
	base := TLSConfig{CAPEM: ca.caPEM}

	// not yet trusted: both problems are reported separately
	r0, _ := Probe(ctx, Request{Endpoint: srv.URL, Proxy: "none"})
	if r0.ChainTrusted || !r0.NameMismatch || !r0.NoSAN || !strings.Contains(r0.ChainError, "unknown authority") {
		t.Fatalf("untrusted CN-only: %+v", r0)
	}

	r, err := Probe(ctx, Request{Endpoint: srv.URL, Proxy: "none", TLS: base})
	if err != nil {
		t.Fatal(err)
	}
	if r.Verified || !r.NameMismatch || !r.NoSAN {
		t.Fatalf("want name mismatch + no SAN, got %+v", r)
	}
	found := false
	for _, h := range r.Hints {
		found = found || strings.Contains(h, "Ignore host name mismatch")
	}
	if !found {
		t.Fatalf("hints: %v", r.Hints)
	}
	if _, err := Send(ctx, Request{Endpoint: srv.URL, Body: "<x/>", Proxy: "none", TLS: base}); err == nil {
		t.Fatal("send should fail on the host name")
	}

	base.SkipHostnameCheck = true
	r, _ = Probe(ctx, Request{Endpoint: srv.URL, Proxy: "none", TLS: base})
	if !r.Verified || r.HTTPStatus != 200 {
		t.Fatalf("with opt-out: %+v", r)
	}
	if _, err := Send(ctx, Request{Endpoint: srv.URL, Body: "<x/>", Proxy: "none", TLS: base}); err != nil {
		t.Fatalf("send with opt-out: %v", err)
	}
	// the opt-out must NOT turn off chain validation: an untrusted issuer still fails
	other := newProbeCA(t, "Other Root")
	if _, err := Send(ctx, Request{Endpoint: srv.URL, Body: "<x/>", Proxy: "none", TLS: TLSConfig{CAPEM: other.caPEM, SkipHostnameCheck: true}}); err == nil ||
		!strings.Contains(err.Error(), "unknown authority") {
		t.Fatalf("untrusted chain must still be rejected, got %v", err)
	}
}

func TestBuildAllowsRenegotiation(t *testing.T) {
	cfg, err := TLSConfig{}.Build()
	if err != nil || cfg.Renegotiation != tls.RenegotiateOnceAsClient {
		t.Fatalf("renegotiation not enabled: %v %v", cfg.Renegotiation, err)
	}
}

// Servers that advertise h2 via ALPN but answer with HTTP_1_1_REQUIRED must work: we speak HTTP/1.1 by default.
func TestDefaultsToHTTP11(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(r.Proto)) }))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	pemTxt := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	resp, err := Send(context.Background(), Request{Endpoint: srv.URL, Body: "<x/>", Proxy: "none", TLS: TLSConfig{CAPEM: pemTxt, SkipHostnameCheck: true}})
	if err != nil || !strings.Contains(string(resp.Body), "HTTP/1.1") {
		t.Fatalf("want HTTP/1.1, got %v %v", resp, err)
	}
	resp, err = Send(context.Background(), Request{Endpoint: srv.URL, Body: "<x/>", Proxy: "none", TLS: TLSConfig{CAPEM: pemTxt, SkipHostnameCheck: true, AllowHTTP2: true}})
	if err != nil || !strings.Contains(string(resp.Body), "HTTP/2") {
		t.Fatalf("want HTTP/2 when allowed, got %v %v", resp, err)
	}
}
