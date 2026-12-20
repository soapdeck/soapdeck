//go:build !windows

package secrets

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// macOS: the login Keychain through /usr/bin/security. Linux and BSDs: the Secret Service (GNOME Keyring,
// KWallet) through secret-tool, when it is installed and a keyring answers.

const service = "SoapDeck"

func run(stdin string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second) // a locked keyring must not hang SoapDeck
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(errb.String()); msg != "" {
			return "", errors.New(msg)
		}
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

type keychainStore struct{ account string }

func (k keychainStore) name() string { return "keychain" }

func (k keychainStore) load() ([]byte, error) {
	out, err := run("", "/usr/bin/security", "find-generic-password", "-s", service, "-a", k.account, "-w")
	if err != nil {
		return nil, nil // not there yet (or no access): treated as missing
	}
	return hex.DecodeString(out)
}

func (k keychainStore) save(key []byte) error {
	// -U updates an existing item. The key is passed as an argument: security(1) has no stdin option for it.
	_, err := run("", "/usr/bin/security", "add-generic-password", "-U", "-s", service, "-a", k.account, "-l", "SoapDeck secrets key", "-w", hex.EncodeToString(key))
	return err
}

type secretServiceStore struct{ account string }

func (s secretServiceStore) name() string { return "secret-service" }

func (s secretServiceStore) load() ([]byte, error) {
	out, err := run("", "secret-tool", "lookup", "service", service, "account", s.account)
	if err != nil || out == "" {
		return nil, nil
	}
	return hex.DecodeString(out)
}

func (s secretServiceStore) save(key []byte) error {
	_, err := run(hex.EncodeToString(key), "secret-tool", "store", "--label=SoapDeck secrets key", "service", service, "account", s.account)
	return err
}

func osStores(dataDir string) []keystore {
	acct := account(dataDir)
	switch runtime.GOOS {
	case "darwin":
		return []keystore{keychainStore{acct}}
	default:
		if _, err := exec.LookPath("secret-tool"); err == nil {
			return []keystore{secretServiceStore{acct}}
		}
		return nil
	}
}
