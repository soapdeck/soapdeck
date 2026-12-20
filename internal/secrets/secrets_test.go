package secrets

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSealJSONCoversSecretsOnly(t *testing.T) {
	dir := t.TempDir()
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if b.Backend != "file" {
		t.Fatalf("tests must use the key file, got %s", b.Backend)
	}
	doc := `{"projects":[{"name":"P","requests":[{"name":"R","auth":{"type":"basic","username":"u","password":"pw1"},
	  "headers":[{"k":"Authorization","v":"Bearer t0k"},{"k":"X-Env","v":"test"}],"security":{"signKeyPem":"-----BEGIN KEY-----","passwordType":"text"}}],
	  "suites":[{"vars":[{"k":"a","v":"plain"}]}]}],
	  "profiles":[{"tls":{"clientKeyPassword":"kp","caPem":"CERT"}}],
	  "envs":[{"name":"Prod","vars":{"pass":"env-secret","host":"h"}}]}`
	sealed, err := b.SealJSON([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"pw1", "t0k", "BEGIN KEY", `"kp"`, "env-secret", `"h"`} {
		if strings.Contains(string(sealed), s) {
			t.Errorf("%s left in plain text", s)
		}
	}
	for _, s := range []string{`"u"`, `"test"`, "CERT", `"plain"`, `"text"`, `"Prod"`} {
		if !strings.Contains(string(sealed), s) {
			t.Errorf("%s should stay readable", s)
		}
	}
	again, _ := b.SealJSON(sealed)
	if string(again) != string(sealed) {
		t.Error("sealing twice changed the document")
	}
	if s2, _ := b.SealJSON([]byte(doc)); string(s2) != string(sealed) {
		t.Error("sealing is not deterministic: unchanged saves would rewrite the database")
	}
	open, lost, err := b.OpenJSON(sealed)
	if err != nil || lost != 0 {
		t.Fatal(err, lost)
	}
	for _, s := range []string{"pw1", "t0k", "BEGIN KEY", "env-secret"} {
		if !strings.Contains(string(open), s) {
			t.Errorf("%s not restored", s)
		}
	}

	// the same key comes back from the file; another folder's key cannot open the values
	b2, _ := Open(dir)
	if _, lost, _ := b2.OpenJSON(sealed); lost != 0 {
		t.Fatal("reopened key differs")
	}
	other, _ := Open(t.TempDir())
	out, lost, _ := other.OpenJSON(sealed)
	if lost != 6 || strings.Contains(string(out), "enc:v1:") {
		t.Fatalf("wrong key: lost %d", lost)
	}
}

func TestDPAPIKeyStore(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	dir := t.TempDir()
	stores := osStores(dir)
	key := []byte(strings.Repeat("k", 32))
	if err := stores[0].save(key); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "secret.key.dpapi"))
	if strings.Contains(string(raw), "kkkk") {
		t.Fatal("DPAPI file holds the key in plain text")
	}
	got, err := stores[0].load()
	if err != nil || string(got) != string(key) {
		t.Fatalf("DPAPI round trip: %q %v", got, err)
	}
}
