//go:build !windows

package secrets

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// macOS: the login Keychain through /usr/bin/security. Linux and BSDs: the Secret Service (GNOME Keyring,
// KWallet) through secret-tool, when it is installed and a keyring answers.

const service = "SoapDeck"

// unlockTime is how long a keyring may take to answer: enough to type a password into its unlock prompt, while a
// keyring that never answers does not hang SoapDeck.
var unlockTime = 30 * time.Second

type runError struct {
	code   int // -1 when the program did not run or was stopped
	stderr string
	err    error
}

func (e *runError) Error() string {
	if e.stderr != "" {
		return e.stderr
	}
	return e.err.Error()
}

func run(stdin string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), unlockTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		re := &runError{code: -1, stderr: strings.TrimSpace(errb.String()), err: err}
		if ctx.Err() != nil {
			re.stderr = name + " did not answer in time"
		} else if ee := (*exec.ExitError)(nil); errors.As(err, &ee) {
			re.code = ee.ExitCode()
		}
		return "", re
	}
	return strings.TrimSpace(out.String()), nil
}

func keychain(account string) *keyring {
	const security = "/usr/bin/security"
	return &keyring{backend: "keychain", account: account,
		get: func(a string) (string, error) {
			out, err := run("", security, "find-generic-password", "-s", service, "-a", a, "-w")
			if re := (*runError)(nil); errors.As(err, &re) && re.code == 44 { // errSecItemNotFound
				return "", nil
			}
			return out, err
		},
		set: func(a, v string) error {
			// Without -U, so an item that exists is never overwritten. The key is passed as an argument:
			// security(1) has no stdin option for it.
			_, err := run("", security, "add-generic-password", "-s", service, "-a", a, "-l", "SoapDeck secrets key", "-w", v)
			return err
		}}
}

func secretService(account string) *keyring {
	return &keyring{backend: "secret-service", account: account,
		get: func(a string) (string, error) {
			out, err := run("", "secret-tool", "lookup", "service", service, "account", a)
			// secret-tool exits with 1 and prints nothing when there is no such item, but also when the user
			// closed the unlock prompt
			if re := (*runError)(nil); errors.As(err, &re) && re.code == 1 && re.stderr == "" {
				return "", nil
			}
			return out, err
		},
		set: func(a, v string) error {
			_, err := run(v, "secret-tool", "store", "--label=SoapDeck secrets key", "service", service, "account", a)
			return err
		}}
}

func osStores(dataDir string) []keystore {
	acct := account(dataDir)
	if runtime.GOOS == "darwin" {
		return []keystore{keychain(acct)}
	}
	if _, err := exec.LookPath("secret-tool"); err == nil {
		return []keystore{secretService(acct)}
	}
	return nil
}
