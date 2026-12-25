package soapclient

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/beevik/etree"
)

func selfCert(t *testing.T, key crypto.Signer) (certPEM, keyPEM string, cert *x509.Certificate) {
	tpl := &x509.Certificate{SerialNumber: big.NewInt(4242), Subject: pkix.Name{CommonName: "signer"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, SubjectKeyId: []byte{1, 2, 3, 4}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalPKCS8PrivateKey(key)
	cert, _ = x509.ParseCertificate(der)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})), cert
}

// verify re-parses the serialized message and checks every digest and the signature value.
func verify(t *testing.T, msg string, cert *x509.Certificate, wantRefs int) {
	t.Helper()
	doc := etree.NewDocument()
	if err := doc.ReadFromString(msg); err != nil {
		t.Fatal(err)
	}
	byID := map[string]*etree.Element{}
	var walk func(e *etree.Element)
	walk = func(e *etree.Element) {
		if a := e.SelectAttr("wsu:Id"); a != nil {
			byID[a.Value] = e
		}
		for _, c := range e.ChildElements() {
			walk(c)
		}
	}
	walk(doc.Root())
	var sig *etree.Element
	for _, e := range doc.FindElements("//Signature") {
		sig = e
	}
	if sig == nil {
		t.Fatal("no Signature in message")
	}
	si := sig.SelectElement("SignedInfo")
	refs := si.SelectElements("Reference")
	if len(refs) != wantRefs {
		t.Fatalf("refs=%d want %d", len(refs), wantRefs)
	}
	var hash crypto.Hash
	switch si.SelectElement("SignatureMethod").SelectAttrValue("Algorithm", "") {
	case "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256", "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha256":
		hash = crypto.SHA256
	case "http://www.w3.org/2000/09/xmldsig#rsa-sha1":
		hash = crypto.SHA1
	default:
		t.Fatal("unexpected sig alg")
	}
	for _, r := range refs {
		el := byID[strings.TrimPrefix(r.SelectAttrValue("URI", ""), "#")]
		if el == nil {
			t.Fatalf("reference %s has no target", r.SelectAttrValue("URI", ""))
		}
		cb, _ := c14nOf(el)
		got := base64.StdEncoding.EncodeToString(hashBytes(hash, cb))
		if want := r.SelectElement("DigestValue").Text(); got != want {
			t.Errorf("digest mismatch for %s (%s): %s != %s\ncanonical: %s", el.Tag, r.SelectAttrValue("URI", ""), got, want, cb)
		}
	}
	sib, _ := c14nOf(si)
	sv, _ := base64.StdEncoding.DecodeString(sig.SelectElement("SignatureValue").Text())
	d := hashBytes(hash, sib)
	switch pk := cert.PublicKey.(type) {
	case *rsa.PublicKey:
		if err := rsa.VerifyPKCS1v15(pk, hash, d, sv); err != nil {
			t.Errorf("RSA signature invalid: %v", err)
		}
	case *ecdsa.PublicKey:
		n := len(sv) / 2
		if !ecdsa.Verify(pk, d, new(big.Int).SetBytes(sv[:n]), new(big.Int).SetBytes(sv[n:])) {
			t.Error("ECDSA signature invalid")
		}
	}
}

func TestSignRSAAndECDSA(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	env := `<?xml version="1.0"?><soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:ns1="http://x"><soapenv:Header/><soapenv:Body><ns1:Add a="1 &amp; 2"><ns1:n>5 &lt; 6</ns1:n></ns1:Add></soapenv:Body></soapenv:Envelope>`
	for _, tc := range []struct {
		name   string
		key    crypto.Signer
		keyRef string
		dig    string
	}{{"rsa-bst", rk, "bst", "sha256"}, {"rsa-sha1-thumb", rk, "thumbprint", "sha1"}, {"ec-issuerserial", ek, "issuerSerial", "sha256"}, {"rsa-ski", rk, "ski", "sha256"}} {
		t.Run(tc.name, func(t *testing.T) {
			certPEM, keyPEM, cert := selfCert(t, tc.key)
			s := Security{Sign: true, SignBody: true, SignTimestamp: true, Addressing: true, SignAddressing: true, UsernameToken: true, Username: "u", Password: "p",
				SignCertPEM: certPEM, SignKeyPEM: keyPEM, KeyRef: tc.keyRef, DigestAlg: tc.dig}
			hdr, err := s.buildHeaders(` soapenv:mustUnderstand="1"`, time.Now(), "urn:a", "http://h/x")
			if err != nil {
				t.Fatal(err)
			}
			secured, err := InjectHeader(env, hdr)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := SignEnvelope(secured, s, TLSConfig{})
			if err != nil {
				t.Fatal(err)
			}
			verify(t, msg, cert, 6) // Body, Timestamp, wsa Action/To/MessageID/ReplyTo
		})
	}
}

func TestTamperingBreaksDigest(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	certPEM, keyPEM, _ := selfCert(t, rk)
	s := Security{Sign: true, SignBody: true, SignCertPEM: certPEM, SignKeyPEM: keyPEM}
	hdr, _ := s.buildHeaders(` soapenv:mustUnderstand="1"`, time.Now(), "", "")
	env := `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/"><soapenv:Header/><soapenv:Body><n>5</n></soapenv:Body></soapenv:Envelope>`
	secured, err := InjectHeader(env, hdr)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := SignEnvelope(secured, s, TLSConfig{})
	if err != nil {
		t.Fatal(err)
	}
	bodyDigestMatches := func(m string) bool {
		d := etree.NewDocument()
		_ = d.ReadFromString(m)
		cb, _ := c14nOf(d.FindElement("//Body"))
		return base64.StdEncoding.EncodeToString(hashBytes(crypto.SHA256, cb)) == d.FindElement("//DigestValue").Text()
	}
	if !bodyDigestMatches(msg) {
		t.Fatal("untampered digest should match")
	}
	if bodyDigestMatches(strings.Replace(msg, "<n>5</n>", "<n>6</n>", 1)) {
		t.Fatal("tampered body must not match digest")
	}
}
