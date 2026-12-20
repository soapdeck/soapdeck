package soapclient

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"hash"
	"strings"

	"golang.org/x/crypto/scrypt"
)

var (
	oidPBES2      = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 13}
	oidPBKDF2     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 12}
	oidScrypt     = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11591, 4, 11}
	oidHMACSHA1   = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 7}
	oidHMACSHA224 = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 8}
	oidHMACSHA256 = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 9}
	oidHMACSHA384 = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 10}
	oidHMACSHA512 = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 11}
	oidAES128CBC  = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 2}
	oidAES192CBC  = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 22}
	oidAES256CBC  = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42}
	oidDES3CBC    = asn1.ObjectIdentifier{1, 2, 840, 113549, 3, 7}
)

// ErrWrongKeyPassword is returned when an encrypted private key cannot be decrypted with the given password.
var ErrWrongKeyPassword = errors.New("wrong password for the encrypted private key (or the key is corrupt)")

type algID struct {
	Algorithm  asn1.ObjectIdentifier
	Parameters asn1.RawValue `asn1:"optional"`
}

type encryptedPKCS8 struct {
	Algo algID
	Data []byte
}

type pbes2Params struct {
	KDF algID
	Enc algID
}

type pbkdf2Params struct {
	Salt   []byte
	Iter   int
	KeyLen int   `asn1:"optional"`
	PRF    algID `asn1:"optional"`
}

type scryptParams struct {
	Salt    []byte
	N, R, P int
	KeyLen  int `asn1:"optional"`
}

// UnlockPEM returns the PEM bundle with every encrypted private key decrypted (and re-encoded as an
// unencrypted key block), so it can be handed to tls.X509KeyPair. Certificates and keys that are not
// encrypted pass through unchanged. Supported: PKCS#8 "ENCRYPTED PRIVATE KEY" (PBES2 with PBKDF2 or scrypt and
// AES-CBC or 3DES-CBC, as written by `openssl pkcs8` and `openssl genpkey -aes256`) and the traditional
// OpenSSL format ("Proc-Type: 4,ENCRYPTED" with DES/3DES/AES-CBC). An empty password with an encrypted
// key gives a clear error.
func UnlockPEM(data []byte, password string) ([]byte, error) {
	var out []byte
	rest := data
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		switch {
		case b.Type == "ENCRYPTED PRIVATE KEY":
			if password == "" {
				return nil, errNeedPassword
			}
			der, err := decryptPKCS8(b.Bytes, password)
			if err != nil {
				return nil, err
			}
			b = &pem.Block{Type: "PRIVATE KEY", Bytes: der}
		case strings.HasSuffix(b.Type, "PRIVATE KEY") && x509.IsEncryptedPEMBlock(b): //nolint:staticcheck // legacy OpenSSL format is still common
			if password == "" {
				return nil, errNeedPassword
			}
			der, err := x509.DecryptPEMBlock(b, []byte(password)) //nolint:staticcheck
			if err != nil {
				return nil, ErrWrongKeyPassword
			}
			if !validKeyDER(b.Type, der) {
				return nil, ErrWrongKeyPassword
			}
			b = &pem.Block{Type: b.Type, Bytes: der}
		}
		out = append(out, pem.EncodeToMemory(b)...)
	}
	if len(out) == 0 {
		return data, nil
	}
	return out, nil
}

var errNeedPassword = errors.New("the private key is encrypted: enter its password")

func validKeyDER(typ string, der []byte) bool {
	switch typ {
	case "RSA PRIVATE KEY":
		_, err := x509.ParsePKCS1PrivateKey(der)
		return err == nil
	case "EC PRIVATE KEY":
		_, err := x509.ParseECPrivateKey(der)
		return err == nil
	}
	_, err := x509.ParsePKCS8PrivateKey(der)
	return err == nil
}

func decryptPKCS8(der []byte, password string) ([]byte, error) {
	var e encryptedPKCS8
	if rest, err := asn1.Unmarshal(der, &e); err != nil || len(rest) > 0 {
		return nil, fmt.Errorf("malformed encrypted private key")
	}
	if !e.Algo.Algorithm.Equal(oidPBES2) {
		return nil, fmt.Errorf("unsupported key encryption scheme %v: re-encrypt the key with `openssl pkcs8 -topk8 -v2 aes-256-cbc` or convert it to PKCS#12", e.Algo.Algorithm)
	}
	var p pbes2Params
	if _, err := asn1.Unmarshal(e.Algo.Parameters.FullBytes, &p); err != nil {
		return nil, fmt.Errorf("malformed PBES2 parameters")
	}
	keyLen, newCipher, err := cipherFor(p.Enc.Algorithm)
	if err != nil {
		return nil, err
	}
	var iv []byte
	if _, err := asn1.Unmarshal(p.Enc.Parameters.FullBytes, &iv); err != nil {
		return nil, fmt.Errorf("malformed cipher parameters")
	}
	var key []byte
	switch {
	case p.KDF.Algorithm.Equal(oidPBKDF2):
		var kp pbkdf2Params
		if _, err := asn1.Unmarshal(p.KDF.Parameters.FullBytes, &kp); err != nil {
			return nil, fmt.Errorf("malformed PBKDF2 parameters")
		}
		if kp.Iter <= 0 || kp.Iter > 50_000_000 {
			return nil, fmt.Errorf("unreasonable PBKDF2 iteration count %d", kp.Iter)
		}
		h, err := prfFor(kp.PRF.Algorithm)
		if err != nil {
			return nil, err
		}
		if key, err = pbkdf2.Key(h, password, kp.Salt, kp.Iter, keyLen); err != nil {
			return nil, err
		}
	case p.KDF.Algorithm.Equal(oidScrypt):
		var sp scryptParams
		if _, err := asn1.Unmarshal(p.KDF.Parameters.FullBytes, &sp); err != nil {
			return nil, fmt.Errorf("malformed scrypt parameters")
		}
		if sp.N <= 1 || sp.N > 1<<22 || sp.R <= 0 || sp.R > 64 || sp.P <= 0 || sp.P > 64 {
			return nil, fmt.Errorf("unreasonable scrypt parameters")
		}
		if key, err = scrypt.Key([]byte(password), sp.Salt, sp.N, sp.R, sp.P, keyLen); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported key derivation function %v", p.KDF.Algorithm)
	}
	blk, err := newCipher(key)
	if err != nil {
		return nil, err
	}
	if len(iv) != blk.BlockSize() || len(e.Data) == 0 || len(e.Data)%blk.BlockSize() != 0 {
		return nil, ErrWrongKeyPassword
	}
	plain := make([]byte, len(e.Data))
	cipher.NewCBCDecrypter(blk, iv).CryptBlocks(plain, e.Data)
	pad := int(plain[len(plain)-1])
	if pad == 0 || pad > blk.BlockSize() || pad > len(plain) {
		return nil, ErrWrongKeyPassword
	}
	for _, c := range plain[len(plain)-pad:] {
		if int(c) != pad {
			return nil, ErrWrongKeyPassword
		}
	}
	plain = plain[:len(plain)-pad]
	if _, err := x509.ParsePKCS8PrivateKey(plain); err != nil {
		return nil, ErrWrongKeyPassword
	}
	return plain, nil
}

func cipherFor(oid asn1.ObjectIdentifier) (int, func([]byte) (cipher.Block, error), error) {
	switch {
	case oid.Equal(oidAES128CBC):
		return 16, aes.NewCipher, nil
	case oid.Equal(oidAES192CBC):
		return 24, aes.NewCipher, nil
	case oid.Equal(oidAES256CBC):
		return 32, aes.NewCipher, nil
	case oid.Equal(oidDES3CBC):
		return 24, des.NewTripleDESCipher, nil
	}
	return 0, nil, fmt.Errorf("unsupported key cipher %v (supported: AES-CBC, 3DES-CBC)", oid)
}

func prfFor(oid asn1.ObjectIdentifier) (func() hash.Hash, error) {
	switch {
	case len(oid) == 0, oid.Equal(oidHMACSHA1):
		return sha1.New, nil
	case oid.Equal(oidHMACSHA224):
		return sha256.New224, nil
	case oid.Equal(oidHMACSHA256):
		return sha256.New, nil
	case oid.Equal(oidHMACSHA384):
		return sha512.New384, nil
	case oid.Equal(oidHMACSHA512):
		return sha512.New, nil
	}
	return nil, fmt.Errorf("unsupported PBKDF2 hash %v", oid)
}
