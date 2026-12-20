// Package secrets encrypts the secret values in SoapDeck's workspace (passwords, tokens, private keys,
// environment variable values, Authorization-style headers) before they reach the database, with a key the
// operating system protects:
//
//   - Windows: DPAPI, tied to the user account (the key file is useless to anyone else, or on another machine)
//   - macOS: the login Keychain
//   - Linux: the Secret Service (GNOME Keyring, KWallet) through secret-tool, when available
//   - otherwise: a key file next to the database (0600), which protects copies of the database but not
//     against someone who can read this user's files
//
// Values are sealed as "enc:v1:<base64>" with AES-256-GCM. The nonce is derived from the value, so the same
// value always seals the same way: saving an unchanged workspace changes nothing in the database.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const prefix = "enc:v1:"

// Box seals and opens values with one key.
type Box struct {
	aead    cipher.AEAD
	nonceK  []byte
	Backend string // where the key lives: dpapi, keychain, secret-service, file
}

// keystore loads or creates the 32-byte key for a data folder.
type keystore interface {
	name() string
	load() ([]byte, error) // nil, nil when there is none yet
	save(key []byte) error
}

// Open returns the box for a data folder, creating its key on first use. Test binaries always use a key
// file, so tests never touch the real keychain.
func Open(dataDir string) (*Box, error) {
	stores := osStores(dataDir)
	if testing.Testing() || os.Getenv("SOAPDECK_KEYSTORE") == "file" {
		stores = nil
	}
	stores = append(stores, fileStore{filepath.Join(dataDir, "secret.key")})
	// an existing key wins, wherever it is
	for _, s := range stores {
		k, err := s.load()
		if err == nil && len(k) == 32 {
			return newBox(k, s.name())
		}
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	var errs []string
	for _, s := range stores {
		if err := s.save(key); err != nil {
			errs = append(errs, s.name()+": "+err.Error())
			continue
		}
		if k, err := s.load(); err == nil && hmac.Equal(k, key) {
			return newBox(key, s.name())
		}
	}
	return nil, fmt.Errorf("cannot store the secrets key: %s", strings.Join(errs, "; "))
}

func newBox(key []byte, backend string) (*Box, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte("soapdeck nonce key"))
	return &Box{aead: aead, nonceK: m.Sum(nil), Backend: backend}, nil
}

// Sealed reports whether s is a sealed value.
func Sealed(s string) bool { return strings.HasPrefix(s, prefix) }

// Seal encrypts a value. Empty values and already sealed values are returned as they are.
func (b *Box) Seal(plain string) string {
	if plain == "" || Sealed(plain) {
		return plain
	}
	m := hmac.New(sha256.New, b.nonceK)
	m.Write([]byte(plain))
	nonce := m.Sum(nil)[:b.aead.NonceSize()]
	ct := b.aead.Seal(nil, nonce, []byte(plain), []byte(prefix))
	return prefix + base64.RawStdEncoding.EncodeToString(append(nonce, ct...))
}

// ErrWrongKey means a value was sealed with another key (a database copied from another machine or account).
var ErrWrongKey = errors.New("sealed with a different key")

// Unseal decrypts a sealed value; other values are returned as they are.
func (b *Box) Unseal(s string) (string, error) {
	if !Sealed(s) {
		return s, nil
	}
	raw, err := base64.RawStdEncoding.DecodeString(s[len(prefix):])
	n := b.aead.NonceSize()
	if err != nil || len(raw) < n {
		return "", ErrWrongKey
	}
	pt, err := b.aead.Open(nil, raw[:n], raw[n:], []byte(prefix))
	if err != nil {
		return "", ErrWrongKey
	}
	return string(pt), nil
}

// ---- which values are secret ----

var secretKeys = map[string]bool{
	"password": true, "token": true, "p12Password": true, "keyPem": true, "keyPassword": true,
	"clientKeyPem": true, "clientKeyPassword": true, "signP12Password": true, "signKeyPem": true, "signKeyPassword": true,
	"pkcs12Password": true,
}

var secretHeader = regexp.MustCompile(`(?i)^(authorization|proxy-authorization|cookie|x-api-key|api-key|apikey|x-auth-token|x-access-token)$`)

// IsSecretKey reports whether a JSON field of this name holds a secret.
func IsSecretKey(k string) bool { return secretKeys[k] }

// IsSecretHeader reports whether an HTTP header of this name usually carries a credential.
func IsSecretHeader(name string) bool { return secretHeader.MatchString(strings.TrimSpace(name)) }

// walk calls f on every secret string in a decoded JSON document and stores what it returns.
//   - fields named like passwords, tokens and private keys
//   - the values of an environment's "vars" object (variables often hold passwords)
//   - the value of a {k, v} header whose name carries credentials (Authorization, X-API-Key, ...)
func walk(v any, f func(string) string) {
	switch t := v.(type) {
	case map[string]any:
		if k, ok := t["k"].(string); ok && IsSecretHeader(k) {
			if s, ok := t["v"].(string); ok {
				t["v"] = f(s)
			}
		}
		for k, x := range t {
			switch xv := x.(type) {
			case string:
				if secretKeys[k] {
					t[k] = f(xv)
				}
			case map[string]any:
				if k == "vars" {
					for vk, vv := range xv {
						if s, ok := vv.(string); ok {
							xv[vk] = f(s)
						}
					}
					continue
				}
				walk(xv, f)
			default:
				walk(xv, f)
			}
		}
	case []any:
		for _, e := range t {
			walk(e, f)
		}
	}
}

// SealJSON seals every secret value in a JSON document.
func (b *Box) SealJSON(doc []byte) ([]byte, error) {
	var v any
	if err := json.Unmarshal(doc, &v); err != nil {
		return nil, err
	}
	walk(v, b.Seal)
	return json.Marshal(v)
}

// OpenJSON unseals every sealed value in a JSON document. Values sealed with another key become empty, and
// are counted in lost.
func (b *Box) OpenJSON(doc []byte) (out []byte, lost int, err error) {
	if !strings.Contains(string(doc), prefix) {
		return doc, 0, nil
	}
	var v any
	if err := json.Unmarshal(doc, &v); err != nil {
		return nil, 0, err
	}
	var open func(any) any
	open = func(x any) any {
		switch t := x.(type) {
		case string:
			if Sealed(t) {
				p, err := b.Unseal(t)
				if err != nil {
					lost++
				}
				return p
			}
		case map[string]any:
			for k, e := range t {
				t[k] = open(e)
			}
		case []any:
			for i, e := range t {
				t[i] = open(e)
			}
		}
		return x
	}
	v = open(v)
	out, err = json.Marshal(v)
	return out, lost, err
}

// ---- key file (fallback) ----

type fileStore struct{ path string }

func (f fileStore) name() string { return "file" }

func (f fileStore) load() ([]byte, error) {
	b, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return hex.DecodeString(strings.TrimSpace(string(b)))
}

func (f fileStore) save(key []byte) error {
	return os.WriteFile(f.path, []byte(hex.EncodeToString(key)+"\n"), 0o600)
}

// account names the key of one data folder in a shared OS keystore.
func account(dataDir string) string {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		abs = dataDir
	}
	h := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(abs))))
	return "data-" + hex.EncodeToString(h[:8])
}
