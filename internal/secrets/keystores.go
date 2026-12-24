package secrets

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ---- key files ----

// keyFile keeps keys in files next to the database. A new key never overwrites a file: the one that was there moves
// aside (.old, .old2, ...) and is still tried on every start.
type keyFile struct {
	backend string
	path    string
	encode  func(key []byte) ([]byte, error)
	decode  func(file []byte) ([]byte, error)
}

// plainKeyFile is the fallback when the operating system offers nothing better.
func plainKeyFile(dataDir string) keyFile {
	return keyFile{"file", filepath.Join(dataDir, "secret.key"),
		func(key []byte) ([]byte, error) { return []byte(hex.EncodeToString(key) + "\n"), nil },
		func(b []byte) ([]byte, error) { return hex.DecodeString(strings.TrimSpace(string(b))) }}
}

func (f keyFile) name() string { return f.backend }

func (f keyFile) load() (keys [][]byte, failed error) {
	paths := []string{f.path}
	if ents, err := os.ReadDir(filepath.Dir(f.path)); err == nil {
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), filepath.Base(f.path)+".old") {
				paths = append(paths, filepath.Join(filepath.Dir(f.path), e.Name()))
			}
		}
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var key []byte
		if err == nil {
			key, err = f.decode(b)
		}
		if err == nil && len(key) != 32 {
			err = errors.New(filepath.Base(p) + " does not hold a key")
		}
		if err != nil {
			failed = err
			continue
		}
		keys = append(keys, key)
	}
	return keys, failed
}

func (f keyFile) add(key []byte, _ bool) ([]byte, error) {
	if keys, _ := f.load(); len(keys) > 0 {
		return keys[0], nil // another SoapDeck on the same data folder made one since
	}
	b, err := f.encode(key)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(f.path); err == nil {
		aside := f.path + ".old"
		for i := 2; ; i++ {
			if _, err := os.Lstat(aside); errors.Is(err, os.ErrNotExist) {
				break
			}
			aside = f.path + ".old" + strconv.Itoa(i)
		}
		if err := os.Rename(f.path, aside); err != nil {
			return nil, err
		}
	}
	w, err := os.OpenFile(f.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = w.Write(b)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	if got, err := os.ReadFile(f.path); err != nil {
		return nil, err
	} else if k, err := f.decode(got); err != nil || !hmac.Equal(k, key) {
		return nil, errors.New("the key could not be read back")
	}
	return key, nil
}

// ---- keyrings of the operating system ----

// keyring keeps keys in the macOS login keychain or in the Secret Service.
type keyring struct {
	backend string
	account string
	get     func(account string) (string, error) // "" when it holds nothing under that name
	set     func(account, value string) error

	broken error // why load could not read it
}

func (k *keyring) name() string { return k.backend }

// spareAccount names a second key. It is used when the first one is missing although the database has values sealed
// with it: a dismissed unlock prompt looks the same as a missing key, so the first name must not be written to.
func (k *keyring) spareAccount() string { return k.account + "-2" }

func (k *keyring) read(account string) ([]byte, error) {
	v, err := k.get(account)
	if err != nil || v == "" {
		return nil, err
	}
	key, err := hex.DecodeString(v)
	if err == nil && len(key) != 32 {
		err = errors.New("the keyring entry does not hold a key")
	}
	if err != nil {
		return nil, err
	}
	return key, nil
}

func (k *keyring) load() (keys [][]byte, err error) {
	k.broken = nil
	for _, a := range []string{k.account, k.spareAccount()} {
		key, err := k.read(a)
		if err != nil {
			k.broken = err
			return keys, err // locked or not running: asking for the second key would only prompt again
		}
		if key != nil {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

func (k *keyring) add(key []byte, spare bool) ([]byte, error) {
	if k.broken != nil {
		return nil, k.broken
	}
	account := k.account
	if spare {
		account = k.spareAccount()
	}
	if old, err := k.read(account); err != nil || old != nil {
		return old, err // another SoapDeck on the same data folder made one since
	}
	if err := k.set(account, hex.EncodeToString(key)); err != nil {
		return nil, err
	}
	if got, err := k.read(account); err != nil || !hmac.Equal(got, key) {
		return nil, errors.New("the key could not be read back")
	}
	return key, nil
}

// account names the key of one data folder in a shared OS keyring.
func account(dataDir string) string {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		abs = dataDir
	}
	h := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(abs))))
	return "data-" + hex.EncodeToString(h[:8])
}
