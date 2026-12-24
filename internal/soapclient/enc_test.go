package soapclient

import (
	"crypto/rand"
	"crypto/rsa"
	"strings"
	"testing"
)

const encReq = `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:ns1="http://x"><soapenv:Header/><soapenv:Body><ns1:Pay a="1 &amp; 2"><ns1:card>4111 &lt;secret&gt;</ns1:card></ns1:Pay></soapenv:Body></soapenv:Envelope>`

type rcpt struct{ certPEM, keyPEM string }

func newRcpt(t *testing.T) rcpt {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	c, kp, _ := selfCert(t, k)
	return rcpt{c, kp}
}

func TestEncryptDecryptRoundTrip(t *testing.T) {
	r := newRcpt(t)
	for _, tc := range []struct{ name, block, transport, dig, keyRef string }{
		{"cbc256-oaep256-bst", "aes256-cbc", "rsa-oaep", "sha256", "bst"},
		{"gcm256-oaepsha1-thumb", "aes256-gcm", "rsa-oaep-mgf1p", "", "thumbprint"},
		{"cbc128-rsa15-issuer", "aes128-cbc", "rsa-1_5", "", "issuerSerial"},
		{"gcm128-oaep512-ski", "aes128-gcm", "rsa-oaep", "sha512", "ski"},
		{"cbc192-oaep1-bst", "aes192-cbc", "rsa-oaep", "sha1", "bst"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Security{UsernameToken: true, Username: "bob-must-not-leak", Password: "hunter2", Encrypt: true, EncryptBody: true, EncryptUsernameToken: true,
				EncryptCertPEM: r.certPEM, BlockAlg: tc.block, KeyTransport: tc.transport, OAEPDigest: tc.dig, EncKeyRef: tc.keyRef}
			enc, err := SecureEnvelope(encReq, s, TLSConfig{}, "", "")
			if err != nil {
				t.Fatal(err)
			}
			// a short name like "bob" can turn up in random base64 ciphertext by chance; "-" cannot
			for _, leak := range []string{"secret", "hunter2", "bob-must-not-leak", "ns1:Pay"} {
				if strings.Contains(enc, leak) {
					t.Fatalf("%q leaked into the encrypted message:\n%s", leak, enc)
				}
			}
			if !strings.Contains(enc, "xenc:EncryptedKey") || !strings.Contains(enc, "DataReference") {
				t.Fatalf("missing EncryptedKey/ReferenceList:\n%s", enc)
			}
			plain, res, err := Decrypt([]byte(enc), DecryptConfig{Enabled: true, CertPEM: r.certPEM, KeyPEM: r.keyPEM}, TLSConfig{})
			if err != nil || !res.Success || len(res.Parts) != 2 {
				t.Fatalf("decrypt: %v %+v", err, res)
			}
			for _, want := range []string{"4111 &lt;secret&gt;", `a="1 &amp; 2"`, "<wsse:Username>bob-must-not-leak</wsse:Username>", "hunter2"} {
				if !strings.Contains(string(plain), want) {
					t.Errorf("plaintext missing %q:\n%s", want, plain)
				}
			}
			if strings.Contains(string(plain), "EncryptedKey") || strings.Contains(string(plain), "EncryptedData") {
				t.Error("decrypted message should not keep encryption elements")
			}
		})
	}
}

func TestSignAndEncryptOrders(t *testing.T) {
	r := newRcpt(t)
	sk, _ := rsa.GenerateKey(rand.Reader, 2048)
	scp, skp, _ := selfCert(t, sk)
	for _, encFirst := range []bool{false, true} {
		s := Security{Sign: true, SignBody: true, SignTimestamp: true, SignCertPEM: scp, SignKeyPEM: skp,
			Encrypt: true, EncryptBody: true, EncryptCertPEM: r.certPEM, EncryptFirst: encFirst}
		enc, err := SecureEnvelope(encReq, s, TLSConfig{}, "", "")
		if err != nil {
			t.Fatal(err)
		}
		dc := DecryptConfig{Enabled: true, CertPEM: r.certPEM, KeyPEM: r.keyPEM}
		vc := VerifyConfig{Enabled: true, RequireBody: true, CertPEM: scp}
		if encFirst { // signature covers the ciphertext: verifies before decrypting
			if v := Verify([]byte(enc), vc); !v.Valid {
				t.Errorf("encrypt-then-sign: signature over ciphertext should verify: %+v", v.Checks)
			}
		}
		plain, res, err := Decrypt([]byte(enc), dc, TLSConfig{})
		if err != nil || !res.Success {
			t.Fatalf("decrypt (encFirst=%v): %v %+v", encFirst, err, res)
		}
		if v := Verify(plain, vc); !encFirst && !v.Valid {
			t.Errorf("sign-then-encrypt: signature must verify after decrypting: %+v", v.Checks)
		}
		if !encFirst {
			// and it must not verify while still encrypted
			if v := Verify([]byte(enc), vc); v.Valid {
				t.Error("sign-then-encrypt: ciphertext must not satisfy the plaintext digest")
			}
		}
	}
}

func TestDecryptFailures(t *testing.T) {
	r, other := newRcpt(t), newRcpt(t)
	s := Security{Encrypt: true, EncryptBody: true, EncryptCertPEM: r.certPEM, BlockAlg: "aes256-gcm"}
	enc, err := SecureEnvelope(encReq, s, TLSConfig{}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, res, _ := Decrypt([]byte(enc), DecryptConfig{Enabled: true, CertPEM: other.certPEM, KeyPEM: other.keyPEM}, TLSConfig{}); res.Success {
		t.Error("the wrong private key must not decrypt")
	}
	// flip a ciphertext character inside the Body's CipherValue (GCM authenticates)
	i := strings.LastIndex(enc, "<xenc:CipherValue>") + len("<xenc:CipherValue>") + 30
	flip := map[byte]byte{'A': 'B'}
	c := enc[i]
	rep := flip[c]
	if rep == 0 {
		rep = 'A'
	}
	bad := enc[:i] + string(rep) + enc[i+1:]
	if _, res, _ := Decrypt([]byte(bad), DecryptConfig{Enabled: true, CertPEM: r.certPEM, KeyPEM: r.keyPEM}, TLSConfig{}); res.Success {
		t.Error("tampered ciphertext must be rejected")
	}
	// plaintext message: nothing to do
	if pt, res, err := Decrypt([]byte(encReq), DecryptConfig{Enabled: true}, TLSConfig{}); err != nil || res.Encrypted || string(pt) != encReq {
		t.Errorf("unencrypted message should pass through untouched: %v %+v", err, res)
	}
}
