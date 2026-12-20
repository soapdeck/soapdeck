package soapclient

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"strings"
	"testing"
)

const upEnv = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Header/><s:Body><Upload xmlns="http://x"><name>a.bin</name><data>${attachment:blob}</data><other>%s</other></Upload></s:Body></s:Envelope>`

func binary(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := 0; i < 20 && i < n; i++ { // make sure there are bytes that must not be mangled by any text handling
		b[i] = byte(i * 13)
	}
	b[0], b[1], b[2] = 0x00, 0x0d, 0x0a
	return b
}

func TestMTOMPackageRoundTrip(t *testing.T) {
	blob := binary(5000)
	auto := binary(3000)
	atts := []Attachment{{Name: "blob", Base64: base64.StdEncoding.EncodeToString(blob), ContentType: "application/pdf"}}
	env := strings.Replace(upEnv, "%s", base64.StdEncoding.EncodeToString(auto), 1)
	exp, err := ExpandAttachments(env, "mtom", atts)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := Package(exp, "mtom", "1.1", "urn:up", atts, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(pk.ContentType, `multipart/related; type="application/xop+xml"`) || !strings.Contains(pk.ContentType, "start-info=") {
		t.Errorf("content type: %s", pk.ContentType)
	}
	if strings.Count(pk.Root, "xop:Include") != 2 || strings.Contains(pk.Root, "AAAA") && len(pk.Root) > 2000 {
		t.Errorf("both the placeholder and the large base64 should be XOP-optimized:\n%s", pk.Root)
	}
	if len(pk.Parts) != 3 {
		t.Fatalf("parts: %+v", pk.Parts)
	}
	root, parts, ok := ParseMultipart(pk.ContentType, pk.Body)
	if !ok || string(root) != pk.Root || len(parts) != 2 {
		t.Fatalf("parse: ok=%v parts=%+v", ok, parts)
	}
	got := map[string][]byte{}
	for _, p := range parts {
		d, _ := base64.StdEncoding.DecodeString(p.Data)
		got[p.ContentID] = d
		if !p.XOP {
			t.Errorf("%s should be flagged as XOP", p.ContentID)
		}
	}
	if !bytes.Equal(got["blob@soapdeck.org"], blob) || !bytes.Equal(got["auto1@soapdeck.org"], auto) {
		t.Error("binary content was altered in transit")
	}
	if parts[0].ContentType != "application/pdf" {
		t.Errorf("content type: %q", parts[0].ContentType)
	}
	infl := string(Inflate(root, parts))
	if !strings.Contains(infl, base64.StdEncoding.EncodeToString(blob)) || strings.Contains(infl, "xop:Include") {
		t.Error("inflate must restore the inline base64 form")
	}
}

func TestSwAAndUnreferenced(t *testing.T) {
	atts := []Attachment{{Name: "doc", Base64: base64.StdEncoding.EncodeToString([]byte("hello attachment")), ContentType: "text/plain"}}
	env := `<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Header/><s:Body><Ref href="${attachment:doc}"/></s:Body></s:Envelope>`
	exp, err := ExpandAttachments(env, "swa", atts)
	if err != nil || !strings.Contains(exp, `href="cid:doc@soapdeck.org"`) {
		t.Fatalf("%v %s", err, exp)
	}
	pk, err := Package(exp, "swa", "1.2", "urn:x", atts, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pk.ContentType, `type="application/soap+xml"`) || strings.Contains(pk.ContentType, "xop") {
		t.Errorf("SwA 1.2 content type: %s", pk.ContentType)
	}
	_, parts, ok := ParseMultipart(pk.ContentType, pk.Body)
	if !ok || len(parts) != 1 || parts[0].XOP {
		t.Fatalf("%+v", parts)
	}
	if d, _ := base64.StdEncoding.DecodeString(parts[0].Data); string(d) != "hello attachment" {
		t.Errorf("data %q", d)
	}
	if _, err := ExpandAttachments(`<a>${attachment:nope}</a>`, "swa", atts); err == nil {
		t.Error("unknown attachment must error")
	}
}

func TestSignedMTOMVerifiesAfterInflate(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	cp, kp, _ := selfCert(t, rk)
	blob := binary(4000)
	atts := []Attachment{{Name: "blob", Base64: base64.StdEncoding.EncodeToString(blob)}}
	exp, _ := ExpandAttachments(strings.Replace(upEnv, "%s", "x", 1), "mtom", atts)
	secured, err := SecureEnvelope(exp, Security{Sign: true, SignBody: true, SignCertPEM: cp, SignKeyPEM: kp}, TLSConfig{}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	pk, err := Package(secured, "mtom", "1.1", "", atts, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pk.Root, "xop:Include") {
		t.Fatal("expected optimization")
	}
	root, parts, _ := ParseMultipart(pk.ContentType, pk.Body)
	if v := Verify(Inflate(root, parts), VerifyConfig{Enabled: true, RequireBody: true, CertPEM: cp}); !v.Valid {
		t.Errorf("signature (made over the inflated form) must verify after inflating: %+v", v.Checks)
	}
	if v := Verify(root, VerifyConfig{Enabled: true, RequireBody: true}); v.Valid {
		t.Error("the optimized (not inflated) form must not verify; that is why inflating matters")
	}
}
