//go:build !windows

package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeSecretTool puts a stand-in for secret-tool on the PATH. Its keyring is a folder of files; the "state" file next
// to it says how the keyring behaves.
type fakeSecretTool struct {
	t   *testing.T
	dir string
}

func newFakeSecretTool(t *testing.T) *fakeSecretTool {
	f := &fakeSecretTool{t, t.TempDir()}
	script := `#!/bin/sh
dir='` + f.dir + `'
state=$(cat "$dir/state" 2>/dev/null)
for account; do :; done
echo "$1 $state" >> "$dir/calls"
case "$state" in
locked) echo "secret-tool: Cannot create an item in a locked collection" >&2; exit 1 ;;
dismissed) [ "$1" = lookup ] && exit 1 ;;
dismissed-once) rm "$dir/state"; exit 1 ;;
hangs) exec sleep 20 ;;
esac
case "$1" in
lookup) [ -f "$dir/item-$account" ] || exit 1; cat "$dir/item-$account" ;;
store) cat > "$dir/item-$account" ;;
esac
`
	if err := os.WriteFile(filepath.Join(f.dir, "secret-tool"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", f.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return f
}

func (f *fakeSecretTool) state(s string) {
	if err := os.WriteFile(filepath.Join(f.dir, "state"), []byte(s), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeSecretTool) items() string {
	var out []string
	paths, _ := filepath.Glob(filepath.Join(f.dir, "item-*"))
	for _, p := range paths {
		b, _ := os.ReadFile(p)
		out = append(out, filepath.Base(p)+"="+string(b))
	}
	return strings.Join(out, "\n")
}

func openKeyring(t *testing.T, dir string, holds bool) *Box {
	t.Helper()
	b, err := open([]keystore{secretService(account(dir)), plainKeyFile(dir)}, holds)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func seal(t *testing.T, b *Box, plain string) string {
	t.Helper()
	s, err := b.Seal(plain)
	if err != nil || !Sealed(s) {
		t.Fatalf("seal %q: %q %v", plain, s, err)
	}
	return s
}

func opens(t *testing.T, b *Box, sealed, want string) {
	t.Helper()
	if got, err := b.Unseal(sealed); err != nil || got != want {
		t.Errorf("want %q, got %q %v", want, got, err)
	}
}

// Whatever state the keyring is in when SoapDeck starts, the key it holds is never replaced, new secrets can still be
// saved, and once the keyring can be read again everything opens.
func TestKeyInAnUnreadableKeyringIsNeverReplaced(t *testing.T) {
	for state, backend := range map[string]string{"locked": "file", "dismissed": "file", "dismissed-once": "secret-service", "hangs": "file"} {
		t.Run(state, func(t *testing.T) {
			f, dir := newFakeSecretTool(t), t.TempDir()
			first := openKeyring(t, dir, false)
			before := seal(t, first, "typed before")
			if b := first.Backend(); b != "secret-service" {
				t.Fatalf("the key went to %s", b)
			}
			key := f.items()

			f.state(state)
			if state == "hangs" {
				old := unlockTime
				unlockTime = 300 * time.Millisecond
				defer func() { unlockTime = old }()
			}
			b := openKeyring(t, dir, true)
			if got, err := b.Unseal(before); err == nil {
				t.Fatalf("opened without the key: %q", got)
			}
			during := seal(t, b, "typed meanwhile")
			opens(t, b, during, "typed meanwhile")
			if b.Backend() != backend {
				t.Errorf("the new key went to %s, want %s", b.Backend(), backend)
			}
			if !strings.Contains(f.items(), key) {
				t.Errorf("the key in the keyring was replaced:\n%s\nwas\n%s", f.items(), key)
			}

			f.state("")
			again := openKeyring(t, dir, true)
			opens(t, again, before, "typed before")
			opens(t, again, during, "typed meanwhile")
			opens(t, again, seal(t, again, "typed after"), "typed after")
		})
	}
}

func TestNoKeyIsMadeUntilThereIsASecret(t *testing.T) {
	f, dir := newFakeSecretTool(t), t.TempDir()
	b := openKeyring(t, dir, false)
	if _, err := b.SealJSON([]byte(`{"projects":[{"requests":[{"auth":{"password":""}}]}]}`)); err != nil {
		t.Fatal(err)
	}
	if got := f.items(); got != "" {
		t.Errorf("made a key for nothing: %s", got)
	}
	if b.Backend() != "secret-service" {
		t.Errorf("backend %s", b.Backend())
	}
	// two SoapDecks on a new data folder end up with one key
	other := openKeyring(t, dir, false)
	opens(t, other, seal(t, b, "x"), "x")
}
