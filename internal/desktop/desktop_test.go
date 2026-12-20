package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArgs(t *testing.T) {
	a := strings.Join(Args("http://127.0.0.1:1234/", "/p"), " ")
	for _, want := range []string{"--app=http://127.0.0.1:1234/", "--user-data-dir=/p", "--no-first-run"} {
		if !strings.Contains(a, want) {
			t.Errorf("missing %q in %s", want, a)
		}
	}
}

func TestFindOverride(t *testing.T) {
	f := filepath.Join(t.TempDir(), "mybrowser")
	if err := os.WriteFile(f, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SOAPDECK_BROWSER", f)
	b, ok := Find()
	if !ok || b.Path != f {
		t.Errorf("override ignored: %+v %v", b, ok)
	}
	t.Setenv("SOAPDECK_BROWSER", filepath.Join(t.TempDir(), "missing"))
	if b, ok := Find(); ok && b.Path == "" {
		t.Errorf("bad override must fall back to discovery: %+v", b)
	}
}
