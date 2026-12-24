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
//
// A key that is missing may only be out of reach (a locked keyring, a dismissed prompt), so no key is ever
// replaced, and a sealed value that cannot be opened stays in the database until the user replaces or drops it.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
)

const prefix = "enc:v1:"

// Box seals values with its first key and opens them with any of its keys.
type Box struct {
	mu     sync.Mutex
	keys   []sealKey
	stores []keystore
	holds  bool            // the database has sealed values, and the stores were asked for their key
	lost   map[string]bool // sealed values that none of the keys opened, see KeepLost
}

type sealKey struct {
	aead    cipher.AEAD
	nonceK  []byte
	backend string // where the key lives: dpapi, keychain, secret-service, file
}

// keystore is one place that can hold keys for a data folder.
type keystore interface {
	name() string
	// load returns the keys the store holds. An error means there may be one that cannot be read right now.
	load() ([][]byte, error)
	// add stores a key without replacing one that is already there, and returns the key to use: the new one, or one
	// that the store has by now. spare says that the database has values sealed with a key nobody could read.
	add(key []byte, spare bool) ([]byte, error)
}

// Open returns the box for a data folder. holdsSecrets says whether its database has sealed values. When no key is
// found, one is made the first time there is something to seal. Test binaries always use a key file, so tests never
// touch the real keychain.
func Open(dataDir string, holdsSecrets bool) (*Box, error) {
	var stores []keystore
	if !testing.Testing() && os.Getenv("SOAPDECK_KEYSTORE") != "file" {
		stores = osStores(dataDir)
	}
	return open(append(stores, plainKeyFile(dataDir)), holdsSecrets)
}

func open(stores []keystore, holdsSecrets bool) (*Box, error) {
	b := &Box{stores: stores, holds: holdsSecrets, lost: map[string]bool{}}
	return b, b.loadKeys()
}

func (b *Box) loadKeys() error {
	b.keys = nil
	for _, s := range b.stores {
		found, _ := s.load() // a store that cannot be read is no reason not to start: its values are kept, see KeepLost
		for _, raw := range found {
			k, err := newKey(raw, s.name())
			if err != nil {
				return err
			}
			b.keys = append(b.keys, k)
		}
	}
	return nil
}

// sealingKey returns the key for new values, and makes one when there is none.
func (b *Box) sealingKey() (sealKey, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.keys) > 0 {
		return b.keys[0], nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return sealKey{}, err
	}
	var errs []string
	for _, s := range b.stores {
		used, err := s.add(raw, b.holds)
		if err != nil {
			errs = append(errs, s.name()+": "+err.Error())
			continue
		}
		k, err := newKey(used, s.name())
		if err != nil {
			return sealKey{}, err
		}
		b.keys = []sealKey{k}
		return k, nil
	}
	return sealKey{}, fmt.Errorf("cannot store the secrets key: %s", strings.Join(errs, "; "))
}

func newKey(raw []byte, backend string) (sealKey, error) {
	block, err := aes.NewCipher(raw)
	if err != nil {
		return sealKey{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return sealKey{}, err
	}
	m := hmac.New(sha256.New, raw)
	m.Write([]byte("soapdeck nonce key"))
	return sealKey{aead: aead, nonceK: m.Sum(nil), backend: backend}, nil
}

// Backend says where the key for new values lives, or would be stored: dpapi, keychain, secret-service or file.
func (b *Box) Backend() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.keys) > 0 {
		return b.keys[0].backend
	}
	for _, s := range b.stores {
		if k, ok := s.(*keyring); !ok || k.broken == nil {
			return s.name()
		}
	}
	return ""
}

// Sealed reports whether s is a sealed value.
func Sealed(s string) bool { return strings.HasPrefix(s, prefix) }

// Seal encrypts a value. Empty values and already sealed values are returned as they are.
func (b *Box) Seal(plain string) (string, error) {
	if plain == "" || Sealed(plain) {
		return plain, nil
	}
	k, err := b.sealingKey()
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, k.nonceK)
	m.Write([]byte(plain))
	nonce := m.Sum(nil)[:k.aead.NonceSize()]
	ct := k.aead.Seal(nil, nonce, []byte(plain), []byte(prefix))
	return prefix + base64.RawStdEncoding.EncodeToString(append(nonce, ct...)), nil
}

// ErrWrongKey means a value was sealed with a key that is not here: the keyring is locked, or the database came
// from another machine or account.
var ErrWrongKey = errors.New("sealed with a different key")

// Unseal decrypts a sealed value; other values are returned as they are. A value that could not be opened once stays
// unreadable until SoapDeck restarts, so everyone who asks for it gets the same answer.
func (b *Box) Unseal(s string) (string, error) {
	if !Sealed(s) {
		return s, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.keys) == 0 && !b.holds { // the first secret, saved by another SoapDeck on the same data folder
		b.holds = true
		if err := b.loadKeys(); err != nil {
			return "", err
		}
	}
	if raw, err := base64.RawStdEncoding.DecodeString(s[len(prefix):]); err == nil && !b.lost[s] {
		for _, k := range b.keys {
			n := k.aead.NonceSize()
			if len(raw) < n {
				break
			}
			if pt, err := k.aead.Open(nil, raw[:n], raw[n:], []byte(prefix)); err == nil {
				return string(pt), nil
			}
		}
	}
	b.lost[s] = true
	return "", ErrWrongKey
}

// HasLost reports whether the box met sealed values that none of its keys opens.
func (b *Box) HasLost() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.lost) > 0
}

func (b *Box) isLost(s string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lost[s]
}

// KeepLost puts the sealed values that could not be opened back into doc, a sealed document about to replace the
// stored one, and returns how many it kept. The interface was given an empty string for each of them, so an empty
// string there does not mean that the user cleared the value. A value the user typed since, and a field that no
// longer exists, are left alone.
func (b *Box) KeepLost(doc, stored []byte) (out []byte, kept int, err error) {
	var dst, old any
	if err := json.Unmarshal(doc, &dst); err != nil {
		return nil, 0, err
	}
	if err := json.Unmarshal(stored, &old); err != nil {
		return nil, 0, err
	}
	kept = b.keepLost(dst, old)
	out, err = json.Marshal(dst)
	return out, kept, err
}

func (b *Box) keepLost(dst, old any) (kept int) {
	switch d := dst.(type) {
	case map[string]any:
		o, _ := old.(map[string]any)
		for k, v := range d {
			ov, ok := o[k]
			if !ok {
				continue
			}
			if s, isStr := ov.(string); isStr {
				if v == "" && b.isLost(s) {
					d[k] = s
					kept++
				}
				continue
			}
			kept += b.keepLost(v, ov)
		}
	case []any:
		o, _ := old.([]any)
		byKey := map[string]any{}
		for key, e := range itemKeys(o) {
			byKey[key] = o[e]
		}
		for key, i := range itemKeys(d) {
			if oe, ok := byKey[key]; ok {
				kept += b.keepLost(d[i], oe)
			}
		}
	}
	return kept
}

// itemKeys names the items of a list, so the same item is found again after others were added, removed or moved:
// by "id", by "k" for headers and variables (the second X-Key is not the first), else by position.
func itemKeys(l []any) map[string]int {
	out, seen := map[string]int{}, map[string]int{}
	for i, e := range l {
		key := fmt.Sprint("#", i)
		if m, ok := e.(map[string]any); ok {
			if id, _ := m["id"].(string); id != "" {
				key = "id " + id
			} else if k, _ := m["k"].(string); k != "" {
				k = strings.ToLower(k)
				key = fmt.Sprint("k ", seen[k], " ", k)
				seen[k]++
			}
		}
		out[key] = i
	}
	return out
}

// DropLost empties the sealed values in a stored document that none of the keys opens.
func (b *Box) DropLost(stored []byte) ([]byte, error) {
	out, err := b.mapSealed(stored, func(s string) string {
		if _, err := b.Unseal(s); err != nil {
			return ""
		}
		return s
	})
	if err == nil {
		b.mu.Lock()
		b.lost = map[string]bool{}
		b.mu.Unlock()
	}
	return out, err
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
	var failed error
	walk(v, func(s string) string {
		out, err := b.Seal(s)
		if err != nil {
			failed = err
		}
		return out
	})
	if failed != nil {
		return nil, failed
	}
	return json.Marshal(v)
}

// OpenJSON unseals every sealed value in a JSON document. Values that none of the keys opens become empty, and are
// counted in lost.
func (b *Box) OpenJSON(doc []byte) (out []byte, lost int, err error) {
	out, err = b.mapSealed(doc, func(s string) string {
		p, err := b.Unseal(s)
		if err != nil {
			lost++
		}
		return p
	})
	return out, lost, err
}

// mapSealed replaces every sealed value in a JSON document with what f returns for it.
func (b *Box) mapSealed(doc []byte, f func(string) string) ([]byte, error) {
	if !strings.Contains(string(doc), prefix) {
		return doc, nil
	}
	var v any
	if err := json.Unmarshal(doc, &v); err != nil {
		return nil, err
	}
	var each func(any) any
	each = func(x any) any {
		switch t := x.(type) {
		case string:
			if Sealed(t) {
				return f(t)
			}
		case map[string]any:
			for k, e := range t {
				t[k] = each(e)
			}
		case []any:
			for i, e := range t {
				t[i] = each(e)
			}
		}
		return x
	}
	return json.Marshal(each(v))
}
