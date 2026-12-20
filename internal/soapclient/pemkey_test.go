package soapclient

import (
	"bytes"
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"golang.org/x/crypto/scrypt"
)

func readKey(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/keys/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func parseAny(t *testing.T, b []byte) crypto.PrivateKey {
	t.Helper()
	blk, _ := pem.Decode(b)
	if blk == nil {
		t.Fatalf("no PEM block in %q", b)
	}
	switch blk.Type {
	case "RSA PRIVATE KEY":
		k, err := x509.ParsePKCS1PrivateKey(blk.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		return k
	case "EC PRIVATE KEY":
		k, err := x509.ParseECPrivateKey(blk.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// Keys encrypted by OpenSSL in every common format decrypt to the original key.
func TestUnlockPEMOpenSSLInterop(t *testing.T) {
	cases := map[string]string{ // encrypted fixture -> plain fixture
		"rsa.legacy-aes256.pem":     "rsa.pk8.pem",
		"rsa.legacy-3des.pem":       "rsa.pk8.pem",
		"ec.legacy-aes128.pem":      "ec.pk8.pem",
		"rsa.pk8-aes256-sha256.pem": "rsa.pk8.pem",
		"rsa.pk8-aes128-sha1.pem":   "rsa.pk8.pem",
		"rsa.pk8-3des.pem":          "rsa.pk8.pem",
		"ec.pk8-aes256-sha512.pem":  "ec.pk8.pem",
	}
	for enc, plain := range cases {
		out, err := UnlockPEM(readKey(t, enc), "secret")
		if err != nil {
			t.Errorf("%s: %v", enc, err)
			continue
		}
		got, want := parseAny(t, out), parseAny(t, readKey(t, plain))
		type eq interface{ Equal(crypto.PrivateKey) bool }
		if !got.(eq).Equal(want) {
			t.Errorf("%s: decrypted key differs from the original", enc)
		}
		if bytes.Contains(out, []byte("ENCRYPTED")) || bytes.Contains(out, []byte("Proc-Type")) {
			t.Errorf("%s: output still looks encrypted", enc)
		}
		// wrong and missing passwords
		if _, err := UnlockPEM(readKey(t, enc), "nope"); !errors.Is(err, ErrWrongKeyPassword) {
			t.Errorf("%s with a wrong password: %v", enc, err)
		}
		if _, err := UnlockPEM(readKey(t, enc), ""); err == nil || !strings.Contains(err.Error(), "enter its password") {
			t.Errorf("%s with no password: %v", enc, err)
		}
	}
}

func TestUnlockPEMPassthroughAndBundles(t *testing.T) {
	plain := readKey(t, "rsa.pk8.pem")
	out, err := UnlockPEM(plain, "")
	if err != nil || !bytes.Equal(out, plain) {
		t.Errorf("unencrypted key must pass through unchanged: %v", err)
	}
	// certificate + encrypted key in one bundle: the certificate is kept, the key is decrypted
	bundle := append(append([]byte{}, readKey(t, "rsa.crt")...), readKey(t, "rsa.pk8-aes256-sha256.pem")...)
	out, err = UnlockPEM(bundle, "secret")
	if err != nil || !bytes.Contains(out, []byte("BEGIN CERTIFICATE")) || !bytes.Contains(out, []byte("BEGIN PRIVATE KEY")) {
		t.Errorf("bundle: %v\n%s", err, out)
	}
}

func TestUnlockPEMUnsupportedScheme(t *testing.T) {
	_, err := UnlockPEM(readKey(t, "rsa.pk8-pbes1.pem"), "secret")
	if err == nil || !strings.Contains(err.Error(), "openssl pkcs8 -topk8 -v2") {
		t.Errorf("PBES1 should give actionable advice: %v", err)
	}
}

// scrypt-protected PKCS#8 (OpenSSL 3 `-scrypt`) is built here since the bundled OpenSSL predates it.
func TestUnlockPEMScrypt(t *testing.T) {
	plain := parseAny(t, readKey(t, "rsa.pk8.pem"))
	der, _ := x509.MarshalPKCS8PrivateKey(plain)
	salt, iv := make([]byte, 16), make([]byte, 16)
	rand.Read(salt)
	rand.Read(iv)
	key, _ := scrypt.Key([]byte("pw"), salt, 1<<10, 8, 1, 32)
	blk, _ := aes.NewCipher(key)
	pad := 16 - len(der)%16
	padded := append(append([]byte{}, der...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(ct, padded)
	mar := func(v any) asn1.RawValue {
		b, err := asn1.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return asn1.RawValue{FullBytes: b}
	}
	p := pbes2Params{
		KDF: algID{oidScrypt, mar(scryptParams{Salt: salt, N: 1 << 10, R: 8, P: 1})},
		Enc: algID{oidAES256CBC, mar(iv)},
	}
	full, err := asn1.Marshal(encryptedPKCS8{Algo: algID{oidPBES2, mar(p)}, Data: ct})
	if err != nil {
		t.Fatal(err)
	}
	enc := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: full})
	out, err := UnlockPEM(enc, "pw")
	if err != nil {
		t.Fatal(err)
	}
	type eq interface{ Equal(crypto.PrivateKey) bool }
	if !parseAny(t, out).(eq).Equal(plain) {
		t.Error("scrypt-decrypted key differs")
	}
	if _, err := UnlockPEM(enc, "bad"); !errors.Is(err, ErrWrongKeyPassword) {
		t.Errorf("wrong scrypt password: %v", err)
	}
	_ = sha256.New
}

// An encrypted PEM key works for the TLS client identity and for WS-Security signing.
func TestEncryptedKeyInTLSAndSigning(t *testing.T) {
	crt := "../../testdata/keys/rsa.crt"
	tc := TLSConfig{ClientCertFile: crt, ClientKeyFile: "../../testdata/keys/rsa.pk8-aes256-sha256.pem"}
	if _, err := tc.Build(); err == nil || !strings.Contains(err.Error(), "enter its password") {
		t.Errorf("missing password must be explained: %v", err)
	}
	tc.ClientKeyPassword = "wrong"
	if _, err := tc.Build(); err == nil || !strings.Contains(err.Error(), "wrong password") {
		t.Errorf("wrong password: %v", err)
	}
	tc.ClientKeyPassword = "secret"
	cfg, err := tc.Build()
	if err != nil || len(cfg.Certificates) != 1 {
		t.Fatalf("tls: %v", err)
	}
	s, cert, err := LoadIdentity("", "", crt, "../../testdata/keys/rsa.legacy-aes256.pem", "", "", "secret")
	if err != nil || s == nil || cert.Subject.CommonName != "pemtest" {
		t.Fatalf("identity: %v", err)
	}
	if _, _, err := LoadIdentity("", "", crt, "../../testdata/keys/rsa.legacy-aes256.pem", "", "", ""); err == nil {
		t.Error("encrypted signing key without a password must fail")
	}
	// full signing round trip with the decrypted key
	sec := Security{Sign: true, SignBody: true, SignCertFile: crt, SignKeyFile: "../../testdata/keys/ec.pk8-aes256-sha512.pem"}
	if _, err := SecureEnvelope(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><a/></s:Body></s:Envelope>`, sec, TLSConfig{}, "", ""); err == nil {
		t.Error("RSA cert with an EC key must not load")
	}
	sec = Security{Sign: true, SignBody: true, SignCertFile: "../../testdata/keys/rsa.crt", SignKeyFile: "../../testdata/keys/rsa.pk8-3des.pem", SignKeyPassword: "secret"}
	out, err := SecureEnvelope(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><a/></s:Body></s:Envelope>`, sec, TLSConfig{}, "", "")
	if err != nil || !strings.Contains(out, "SignatureValue") {
		t.Fatalf("signing with an encrypted key: %v", err)
	}
}

// mTLS handshake where the client certificate's private key is an encrypted PEM file.
func TestMutualTLSWithEncryptedClientKey(t *testing.T) {
	crt, _ := os.ReadFile("../../testdata/keys/rsa.crt")
	blk, _ := pem.Decode(crt)
	leaf, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cn := ""
		if len(r.TLS.PeerCertificates) > 0 {
			cn = r.TLS.PeerCertificates[0].Subject.CommonName
		}
		w.Header().Set("Content-Type", "text/xml")
		w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><who>` + cn + `</who></s:Body></s:Envelope>`))
	}))
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	srv.StartTLS()
	defer srv.Close()
	base := Request{Endpoint: srv.URL, SOAPVersion: "1.1", Body: `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`,
		TLS: TLSConfig{InsecureSkipVerify: true, ClientCertFile: "../../testdata/keys/rsa.crt", ClientKeyFile: "../../testdata/keys/rsa.legacy-3des.pem"}}
	bad := base
	if _, err := Send(context.Background(), bad); err == nil || !strings.Contains(err.Error(), "enter its password") {
		t.Errorf("no password: %v", err)
	}
	base.TLS.ClientKeyPassword = "secret"
	resp, err := Send(context.Background(), base)
	if err != nil || !strings.Contains(resp.Body, "<who>pemtest</who>") {
		t.Fatalf("mTLS with encrypted key: %v %+v", err, resp)
	}
}
