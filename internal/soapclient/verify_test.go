package soapclient

import (
	"crypto/rand"
	"crypto/rsa"
	"strings"
	"testing"
	"time"
)

const respEnv = `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/"><soapenv:Header/><soapenv:Body><r xmlns="http://x"><result>42</result></r></soapenv:Body></soapenv:Envelope>`

func signedResponse(t *testing.T, mod func(*Security)) (msg, certPEM string) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	cp, kp, _ := selfCert(t, rk)
	s := Security{Sign: true, SignBody: true, SignTimestamp: true, SignCertPEM: cp, SignKeyPEM: kp}
	if mod != nil {
		mod(&s)
	}
	m, err := SecureEnvelope(respEnv, s, TLSConfig{}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return m, cp
}

func statusOf(r *VerifyResult, namePart string) string {
	for _, c := range r.Checks {
		if c.Name == namePart {
			return c.Status
		}
	}
	for _, c := range r.Checks {
		if strings.Contains(c.Name, namePart) {
			return c.Status
		}
	}
	return "missing"
}

func TestVerifyValidAndTrustModes(t *testing.T) {
	msg, cert := signedResponse(t, nil)
	r := Verify([]byte(msg), VerifyConfig{Enabled: true, RequireBody: true, CheckTimestamp: true})
	if !r.Valid || !r.Signed || r.Signer == "" {
		t.Fatalf("expected valid: %+v", r)
	}
	if statusOf(r, "Certificate trust") != "warn" {
		t.Errorf("unpinned should warn: %+v", r.Checks)
	}
	if r = Verify([]byte(msg), VerifyConfig{Enabled: true, CertPEM: cert}); !r.Valid || statusOf(r, "Certificate trust") != "ok" {
		t.Errorf("pinned should be ok: %+v", r.Checks)
	}
	if r = Verify([]byte(msg), VerifyConfig{Enabled: true, CAPEM: cert}); !r.Valid || statusOf(r, "Certificate trust") != "ok" {
		t.Errorf("CA should be ok: %+v", r.Checks)
	}
	_, other := signedResponse(t, nil)
	if r = Verify([]byte(msg), VerifyConfig{Enabled: true, CertPEM: other}); r.Valid {
		t.Error("a different pinned cert must fail")
	}
	if r = Verify([]byte(msg), VerifyConfig{Enabled: true, CAPEM: other}); r.Valid {
		t.Error("an unrelated CA must fail")
	}
}

func TestVerifyDetectsAttacks(t *testing.T) {
	msg, _ := signedResponse(t, nil)
	cfg := VerifyConfig{Enabled: true, RequireBody: true}

	if r := Verify([]byte(strings.Replace(msg, "<result>42</result>", "<result>43</result>", 1)), cfg); r.Valid || statusOf(r, "Digest of Body") != "fail" {
		t.Errorf("tampered body must fail: %+v", r.Checks)
	}
	// wrapping: a second element reuses the signed Body's Id
	id := `wsu:Id="id-1"`
	wrapped := strings.Replace(msg, "</soapenv:Body>", `<evil `+id+` xmlns:wsu="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd"/></soapenv:Body>`, 1)
	if r := Verify([]byte(wrapped), cfg); r.Valid {
		t.Errorf("duplicate Id must fail: %+v", r.Checks)
	}
	// corrupt the signature value
	i := strings.Index(msg, "<ds:SignatureValue>") + len("<ds:SignatureValue>")
	bad := msg[:i] + "AAAA" + msg[i+4:]
	if r := Verify([]byte(bad), cfg); r.Valid || statusOf(r, "Signature value") != "fail" {
		t.Errorf("bad signature must fail: %+v", r.Checks)
	}
}

func TestVerifyPolicy(t *testing.T) {
	if r := Verify([]byte(respEnv), VerifyConfig{Enabled: true, RequireSignature: true}); r.Valid || r.Signed {
		t.Errorf("unsigned must fail when required: %+v", r)
	}
	if r := Verify([]byte(respEnv), VerifyConfig{Enabled: true}); !r.Valid || r.Signed {
		t.Errorf("unsigned allowed when not required: %+v", r)
	}
	// only the timestamp signed -> Body not covered
	msg, _ := signedResponse(t, func(s *Security) { s.SignBody = false })
	if r := Verify([]byte(msg), VerifyConfig{Enabled: true, RequireBody: true}); r.Valid || statusOf(r, "SOAP Body is signed") != "fail" {
		t.Errorf("uncovered Body must fail: %+v", r.Checks)
	}
	// expired timestamp
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	cp, kp, _ := selfCert(t, rk)
	s := Security{Sign: true, SignBody: true, SignTimestamp: true, TTLSeconds: 1, SignCertPEM: cp, SignKeyPEM: kp}
	m, _ := SecureEnvelope(respEnv, s, TLSConfig{}, "", "")
	time.Sleep(1200 * time.Millisecond)
	if r := Verify([]byte(m), VerifyConfig{Enabled: true, CheckTimestamp: true}); r.Valid || statusOf(r, "Timestamp") != "fail" {
		t.Errorf("expired timestamp must fail: %+v", r.Checks)
	}
}
