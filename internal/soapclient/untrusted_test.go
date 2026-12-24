package soapclient

import (
	"crypto/rand"
	"crypto/rsa"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/beevik/etree"
)

// A server decides what its response looks like. A damaged one must not crash SoapDeck, and a forged one must not pass.

// variants returns msg once without each element and each attribute, and once with each attribute and text emptied.
func variants(t *testing.T, msg string) map[string]string {
	t.Helper()
	out := map[string]string{}
	count := 0
	edit := func(name string, change func(e *etree.Element) bool) {
		for i := 0; ; i++ {
			doc := etree.NewDocument()
			if err := doc.ReadFromString(msg); err != nil {
				t.Fatal(err)
			}
			all := doc.FindElements("//*")
			if i >= len(all) {
				return
			}
			tag := all[i].Tag
			if change(all[i]) {
				s, _ := doc.WriteToString()
				count++
				out[fmt.Sprintf("%d: %s %s", count, tag, name)] = s
			}
		}
	}
	edit("removed", func(e *etree.Element) bool { return e.Parent().RemoveChild(e) != nil })
	edit("emptied", func(e *etree.Element) bool {
		had := len(e.Child) > 0
		e.Child = nil
		return had
	})
	edit("without attributes", func(e *etree.Element) bool {
		var keep []etree.Attr
		for _, a := range e.Attr {
			if a.Space == "xmlns" || a.Key == "xmlns" {
				keep = append(keep, a)
			}
		}
		changed := len(keep) != len(e.Attr)
		e.Attr = keep
		return changed
	})
	edit("with empty attributes", func(e *etree.Element) bool {
		changed := false
		for i, a := range e.Attr {
			if a.Space != "xmlns" && a.Key != "xmlns" {
				e.Attr[i].Value, changed = "", true
			}
		}
		return changed
	})
	return out
}

// aboutKey are elements that only help to find the signer's certificate, which this test pins.
var aboutKey = regexp.MustCompile(`KeyInfo|KeyIdentifier|X509|BinarySecurityToken|SecurityTokenReference`)

func TestDamagedSignatureDoesNotCrash(t *testing.T) {
	for _, ref := range []string{"bst", "issuerSerial", "ski", "thumbprint"} {
		msg, cert := signedResponse(t, func(s *Security) { s.KeyRef = ref })
		cfg := VerifyConfig{Enabled: true, CertPEM: cert, RequireSignature: true, RequireBody: true, CheckTimestamp: true}
		if r := Verify([]byte(msg), cfg); !r.Valid {
			t.Fatalf("%s: the undamaged message is not valid: %+v", ref, r.Checks)
		}
		for name, m := range variants(t, msg) {
			func() {
				defer func() {
					if p := recover(); p != nil {
						t.Errorf("%s, %s: crashed: %v", ref, name, p)
					}
				}()
				if r := Verify([]byte(m), cfg); r.Valid && !aboutKey.MatchString(name) {
					t.Errorf("%s, %s: still valid: %+v", ref, name, r.Checks)
				}
			}()
		}
	}
}

func TestForgedBodyDoesNotPass(t *testing.T) {
	msg, cert := signedResponse(t, nil)
	i, j := strings.Index(msg, "<soapenv:Body"), strings.LastIndex(msg, "</soapenv:Envelope>")
	if i < 0 || j < 0 {
		t.Fatal(msg)
	}
	for name, m := range map[string]string{
		"extra Body first":            msg[:i] + "<soapenv:Body><forged/></soapenv:Body>" + msg[i:],
		"extra Body last":             msg[:j] + "<soapenv:Body><forged/></soapenv:Body>" + msg[j:],
		"Body of another namespace":   msg[:i] + `<x:Body xmlns:x="urn:x"><forged/></x:Body>` + msg[i:],
		"no namespace":                msg[:i] + `<Body xmlns=""><forged/></Body>` + msg[i:],
		"extra Header":                msg[:i] + "<soapenv:Header/>" + msg[i:],
		"signed Body moved elsewhere": msg[:i] + "<x>" + msg[i:j] + "</x><soapenv:Body><forged/></soapenv:Body>" + msg[j:],
		"no Body":                     msg[:i] + "<x>" + msg[i:j] + "</x>" + msg[j:],
	} {
		if r := Verify([]byte(m), VerifyConfig{Enabled: true, CertPEM: cert, RequireBody: true}); r.Valid {
			t.Errorf("%s: valid: %+v", name, r.Checks)
		}
	}
	for _, m := range []string{"<soapenv:Body><forged/></soapenv:Body>", "<soapenv:Body/>"} { // also when an unsigned Body would be fine
		if r := Verify([]byte(msg[:i]+m+msg[i:]), VerifyConfig{Enabled: true, CertPEM: cert}); r.Valid {
			t.Errorf("two bodies: valid: %+v", r.Checks)
		}
	}
}

func TestOldTimestampIsNotFresh(t *testing.T) {
	at := func(d time.Duration, layout string) string { return time.Now().UTC().Add(d).Format(layout) }
	const z, local = "2006-01-02T15:04:05Z", "2006-01-02T15:04:05.000"
	for _, c := range []struct {
		name, ts string
		ok       bool
	}{
		{"fresh", "<Created>" + at(0, z) + "</Created><Expires>" + at(time.Minute, z) + "</Expires>", true},
		{"no Expires, new", "<Created>" + at(-time.Minute, z) + "</Created>", true},
		{"without a time zone", "<Created>" + at(0, local) + "</Created><Expires>" + at(time.Minute, local) + "</Expires>", true},
		{"only Expires", "<Expires>" + at(time.Minute, z) + "</Expires>", true},
		{"no Expires, old", "<Created>2001-01-01T00:00:00Z</Created>", false},
		{"expired without a time zone", "<Created>" + at(-time.Hour, local) + "</Created><Expires>" + at(-time.Minute, local) + "</Expires>", false},
		{"unreadable Expires", "<Created>" + at(0, z) + "</Created><Expires>soon</Expires>", false},
		{"unreadable Created", "<Created>now</Created><Expires>" + at(time.Minute, z) + "</Expires>", false},
		{"empty", "", false},
		{"a new one next to the old", "<Created>" + at(0, z) + "</Created></Timestamp><Timestamp><Created>2001-01-01T00:00:00Z</Created>", false},
		{"the old one first", "<Created>2001-01-01T00:00:00Z</Created></Timestamp><Timestamp><Created>" + at(0, z) + "</Created>", false},
	} {
		doc := etree.NewDocument()
		if err := doc.ReadFromString("<Security><Timestamp>" + c.ts + "</Timestamp></Security>"); err != nil {
			t.Fatal(err)
		}
		r := &VerifyResult{}
		checkTimestamps(r, doc.Root().ChildElements(), nil)
		if got := statusOf(r, "Timestamp") != "fail"; got != c.ok {
			t.Errorf("%s: accepted %v: %+v", c.name, got, r.Checks)
		}
	}
}

func TestDamagedEncryptionDoesNotCrash(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	cert, key, _ := selfCert(t, rk)
	for _, ref := range []string{"bst", "issuerSerial", "ski", "thumbprint"} {
		for _, alg := range []string{"aes256-cbc", "aes256-gcm"} {
			msg, err := SecureEnvelope(respEnv, Security{Encrypt: true, EncryptBody: true, EncryptCertPEM: cert, EncKeyRef: ref, BlockAlg: alg}, TLSConfig{}, "", "")
			if err != nil {
				t.Fatal(err)
			}
			cfg := DecryptConfig{Enabled: true, CertPEM: cert, KeyPEM: key}
			if out, _, err := Decrypt([]byte(msg), cfg, TLSConfig{}); err != nil || !strings.Contains(string(out), "<result>42</result>") {
				t.Fatalf("%s, %s: the undamaged message does not decrypt: %v", ref, alg, err)
			}
			for name, m := range variants(t, msg) {
				func() {
					defer func() {
						if p := recover(); p != nil {
							t.Errorf("%s, %s, %s: crashed: %v", ref, alg, name, p)
						}
					}()
					_, _, _ = Decrypt([]byte(m), cfg, TLSConfig{})
				}()
			}
		}
	}
}
