package mock

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"github.com/soapdeck/soapdeck/internal/soapclient"
	"github.com/soapdeck/soapdeck/internal/wsdl"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"
)

func post(t *testing.T, c *http.Client, url, action, body string) (int, string) {
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	req.Header.Set("SOAPAction", `"`+action+`"`)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestMockRoutingAndMutualTLS(t *testing.T) {
	mg := NewManager()
	defer mg.StopAll()
	cfg := Config{ID: "p1", TLS: TLSOptions{Enabled: true, RequireClientCert: true}, Routes: []Route{{
		OpKey: "S/P/Add", Action: "urn:add", InputNS: "http://x", InputName: "Add",
		Responses: []Response{
			{Name: "big", MatchType: "contains", MatchValue: "<a>100</a>", Body: `<e:Envelope xmlns:e="http://schemas.xmlsoap.org/soap/envelope/"><e:Body><r>big</r></e:Body></e:Envelope>`, Status: 500},
			{Name: "default", Body: `<e:Envelope xmlns:e="http://schemas.xmlsoap.org/soap/envelope/"><e:Body><r>sum=${req.a}</r></e:Body></e:Envelope>`},
		}}}}
	st, err := mg.Start(cfg)
	if err != nil || !st.Running || !st.SelfSigned {
		t.Fatalf("start: %+v %v", st, err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM([]byte(st.ServerCertPEM))
	pair, _, err := selfSigned() // any client cert will do: server has no client CA
	if err != nil {
		t.Fatal(err)
	}
	withCert := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, Certificates: []tls.Certificate{pair}}}}
	noCert := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}

	env := func(a string) string {
		return `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Add xmlns="http://x"><a>` + a + `</a></Add></s:Body></s:Envelope>`
	}
	code, out := post(t, withCert, st.URL, "urn:add", env("7"))
	if code != 200 || !strings.Contains(out, "sum=7") {
		t.Errorf("default: %d %s", code, out)
	}
	code, out = post(t, withCert, st.URL, "urn:add", env("100"))
	if code != 500 || !strings.Contains(out, "big") {
		t.Errorf("match: %d %s", code, out)
	}
	code, out = post(t, withCert, st.URL, "", `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Nope/></s:Body></s:Envelope>`)
	if code != 500 || !strings.Contains(out, "no operation matches") {
		t.Errorf("unmatched: %d %s", code, out)
	}
	if _, err := noCert.Post(st.URL, "text/xml", strings.NewReader("x")); err == nil {
		t.Error("expected handshake failure without client cert")
	}
	if l := mg.Log("p1", false); len(l) != 3 || l[2].Operation != "S/P/Add" && l[0].Operation != "S/P/Add" {
		t.Errorf("log: %+v", l)
	}
	// hot-swap: same TLS settings keeps the port
	cfg.Routes[0].Responses = cfg.Routes[0].Responses[1:]
	st2, _ := mg.Start(cfg)
	if st2.URL != st.URL {
		t.Errorf("port changed on hot swap: %s vs %s", st2.URL, st.URL)
	}
	mg.Stop("p1")
	if mg.Status("p1").Running {
		t.Error("still running")
	}
}

func TestMockSignedResponseVerifies(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(9), Subject: pkix.Name{CommonName: "mock-signer"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &rk.PublicKey, rk)
	cp := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	kp := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: mustPKCS8(rk)}))
	mg := NewManager()
	defer mg.StopAll()
	st, err := mg.Start(Config{ID: "s", Sign: &soapclient.Security{Sign: true, SignBody: true, SignTimestamp: true, SignCertPEM: cp, SignKeyPEM: kp},
		Routes: []Route{{OpKey: "o", InputName: "Ping", Responses: []Response{{Name: "r", Body: `<e:Envelope xmlns:e="http://schemas.xmlsoap.org/soap/envelope/"><e:Header/><e:Body><Pong/></e:Body></e:Envelope>`}}}}})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := soapclient.Send(context.Background(), soapclient.Request{Endpoint: st.URL, SOAPVersion: "1.1", Body: `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Ping/></s:Body></s:Envelope>`,
		Verify: soapclient.VerifyConfig{Enabled: true, CertPEM: cp, RequireSignature: true, RequireBody: true, CheckTimestamp: true}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Signature == nil || !resp.Signature.Valid {
		t.Fatalf("mock response should verify: %+v", resp.Signature)
	}
}

func mustPKCS8(k *rsa.PrivateKey) []byte { b, _ := x509.MarshalPKCS8PrivateKey(k); return b }

func TestEncryptedRoundTripThroughMock(t *testing.T) {
	newKey := func(serial int64, cn string) (cert, key string) {
		k, _ := rsa.GenerateKey(rand.Reader, 2048)
		tpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: cn}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
		der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: mustPKCS8(k)}))
	}
	srvCert, srvKey := newKey(1, "mock-server")
	cliCert, cliKey := newKey(2, "client")
	mg := NewManager()
	defer mg.StopAll()
	st, err := mg.Start(Config{ID: "e",
		Decrypt: &soapclient.DecryptConfig{Enabled: true, CertPEM: srvCert, KeyPEM: srvKey},
		Sign:    &soapclient.Security{Encrypt: true, EncryptBody: true, EncryptCertPEM: cliCert},
		Routes:  []Route{{OpKey: "Pay", InputName: "Pay", Responses: []Response{{Name: "ok", Body: `<e:Envelope xmlns:e="http://schemas.xmlsoap.org/soap/envelope/"><e:Header/><e:Body><Receipt>paid ${req.card}</Receipt></e:Body></e:Envelope>`}}}}})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := soapclient.Send(context.Background(), soapclient.Request{Endpoint: st.URL, SOAPVersion: "1.1",
		Body:     `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Header/><s:Body><Pay xmlns="http://x"><card>4111</card></Pay></s:Body></s:Envelope>`,
		Security: soapclient.Security{Encrypt: true, EncryptBody: true, EncryptCertPEM: srvCert},
		Decrypt:  soapclient.DecryptConfig{Enabled: true, CertPEM: cliCert, KeyPEM: cliKey}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(resp.Body, "paid") {
		t.Error("response on the wire must be encrypted")
	}
	if resp.Status != 200 || !strings.Contains(resp.DecryptedBody, "paid 4111") {
		t.Fatalf("status=%d decrypted=%q res=%+v", resp.Status, resp.DecryptedBody, resp.Decryption)
	}
	if l := mg.Log("e", false); len(l) != 1 || strings.Contains(l[0].Request, "4111") {
		t.Errorf("the mock log must hold the ciphertext only: %+v", l)
	}
}

func TestMTOMThroughMock(t *testing.T) {
	reply := []byte{0, 1, 2, 3, 250, 251, '\r', '\n', 9}
	mg := NewManager()
	defer mg.StopAll()
	st, err := mg.Start(Config{ID: "m", Routes: []Route{{OpKey: "Up", InputName: "Upload", Responses: []Response{{Name: "r", Packaging: "mtom",
		Attachments: []soapclient.Attachment{{Name: "out", Base64: base64.StdEncoding.EncodeToString(reply), ContentType: "application/octet-stream"}},
		Body:        `<e:Envelope xmlns:e="http://schemas.xmlsoap.org/soap/envelope/"><e:Header/><e:Body><UploadResponse xmlns="http://x"><len>${req.name}</len><file>${attachment:out}</file></UploadResponse></e:Body></e:Envelope>`}}}}})
	if err != nil {
		t.Fatal(err)
	}
	up := []byte("PDF-binary\x00\x01\x02")
	resp, err := soapclient.Send(context.Background(), soapclient.Request{Endpoint: st.URL, SOAPVersion: "1.1", Packaging: "mtom",
		Attachments: []soapclient.Attachment{{Name: "f", Base64: base64.StdEncoding.EncodeToString(up)}},
		Body:        `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Header/><s:Body><Upload xmlns="http://x"><name>doc.pdf</name><data>${attachment:f}</data></Upload></s:Body></s:Envelope>`})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 200 || !strings.Contains(resp.Body, "doc.pdf") || !strings.Contains(resp.Body, "xop:Include") {
		t.Fatalf("response: %d %s", resp.Status, resp.Body)
	}
	if len(resp.Attachments) != 1 {
		t.Fatalf("attachments: %+v", resp.Attachments)
	}
	if d, _ := base64.StdEncoding.DecodeString(resp.Attachments[0].Data); !bytes.Equal(d, reply) {
		t.Errorf("reply attachment altered: %v", d)
	}
	l := mg.Log("m", false)
	if len(l) != 1 || len(l[0].Parts) != 1 || l[0].Parts[0].Size != len(up) {
		t.Errorf("mock must have received the request attachment: %+v", l)
	}
}

// A mock built from the operations of a WSDL 2.0 document answers the generated SOAP 1.2 requests.
func TestMockFromWSDL2(t *testing.T) {
	d, err := wsdl.Load("../../testdata/shop2.wsdl", nil)
	if err != nil {
		t.Fatal(err)
	}
	port := d.Services[0].Ports[0]
	var routes []Route
	for _, op := range port.Operations {
		if op.OneWay {
			continue
		}
		routes = append(routes, Route{OpKey: op.Name, Action: op.Action, InputNS: op.InputNS, InputName: op.InputName, Responses: []Response{{Name: "d", Body: op.Response}}})
	}
	mg := NewManager()
	defer mg.StopAll()
	st, err := mg.Start(Config{ID: "w2", Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range port.Operations {
		if op.Name != "getPrice" {
			continue
		}
		resp, err := soapclient.Send(context.Background(), soapclient.Request{Endpoint: st.URL, Action: op.Action, SOAPVersion: port.SOAPVersion, Body: op.Request})
		if err != nil || resp.Status != 200 || !strings.Contains(resp.Body, "<ns1:amount>") {
			t.Fatalf("%v %+v", err, resp)
		}
	}
}

func TestMockServerCertWithEncryptedKey(t *testing.T) {
	o := TLSOptions{Enabled: true, CertFile: "../../testdata/keys/rsa.crt", KeyFile: "../../testdata/keys/rsa.pk8-aes256-sha256.pem"}
	if _, _, _, err := buildTLS(o); err == nil || !strings.Contains(err.Error(), "enter its password") {
		t.Errorf("missing password: %v", err)
	}
	o.KeyPassword = "secret"
	cfg, _, self, err := buildTLS(o)
	if err != nil || self || len(cfg.Certificates) != 1 {
		t.Errorf("buildTLS: %v", err)
	}
}
