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
	b, err := Open(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if b.Backend() != "file" {
		t.Fatalf("tests must use the key file, got %s", b.Backend())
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
	// with quotes or a space, which the sealed text cannot have by chance
	for _, s := range []string{`"pw1"`, "Bearer t0k", "BEGIN KEY", `"kp"`, "env-secret", `"h"`} {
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
	b2, _ := Open(dir, true)
	if _, lost, _ := b2.OpenJSON(sealed); lost != 0 {
		t.Fatal("reopened key differs")
	}
	other, _ := Open(t.TempDir(), true)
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
	store := osStores(dir)[0]
	key := []byte(strings.Repeat("k", 32))
	if _, err := store.add(key, false); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "secret.key.dpapi"))
	if strings.Contains(string(raw), "kkkk") {
		t.Fatal("DPAPI file holds the key in plain text")
	}
	got, err := store.load()
	if err != nil || len(got) != 1 || string(got[0]) != string(key) {
		t.Fatalf("DPAPI round trip: %q %v", got, err)
	}
}

// A key file that cannot be read is moved aside, never overwritten: it may be the only way to the stored secrets.
func TestDamagedKeyFileIsKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.key")
	first, _ := Open(dir, false)
	one, err := first.Seal("one")
	if err != nil {
		t.Fatal(err)
	}
	good, _ := os.ReadFile(path)
	sealed := []string{one}
	for i, aside := range []string{".old", ".old2"} {
		damaged := []string{"", "not a key"}[i]
		if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
			t.Fatal(err)
		}
		if i > 0 { // the key made in the first round is gone too
			_ = os.WriteFile(path+".old", []byte("damaged as well"), 0o600)
		}
		b, _ := Open(dir, true)
		if _, err := b.Unseal(one); err == nil {
			t.Fatal("opened without the key")
		}
		s, err := b.Seal("two")
		if err != nil {
			t.Fatal(err)
		}
		sealed = append(sealed, s)
		if kept, err := os.ReadFile(path + aside); err != nil || string(kept) != damaged {
			t.Fatalf("the damaged file was not kept as %s: %q %v", aside, kept, err)
		}
	}
	// the user finds a backup of the first key and puts it back
	if err := os.WriteFile(path+".old", good, 0o600); err != nil {
		t.Fatal(err)
	}
	b, _ := Open(dir, true)
	for i, want := range []string{"one", "", "two"} {
		if got, _ := b.Unseal(sealed[i]); got != want {
			t.Errorf("value %d: got %q, want %q", i, got, want)
		}
	}
}

func TestKeepLostPutsValuesBackWhereTheyWere(t *testing.T) {
	mine, _ := Open(t.TempDir(), false)
	theirs, _ := Open(t.TempDir(), false)
	stored, err := theirs.SealJSON([]byte(`{"envs":[{"id":"e1","vars":{"password":"dev"}},{"id":"e2","vars":{"password":"prod","user":"u"}}],
	  "projects":[{"id":"p1","requests":[
	    {"id":"r1","auth":{"password":"r1"},"headers":[{"k":"X-API-Key","v":"k1"},{"k":"Accept","v":"text/xml"},{"k":"x-api-key","v":"k2"}]},
	    {"id":"r2","auth":{"password":"r2","username":"u2"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, lost, _ := mine.OpenJSON(stored); lost != 7 {
		t.Fatalf("lost %d, want 7", lost)
	}
	// what the interface sends after the user removed e1, moved r2 up, entered a new password for r2 and put a header
	// in front of the two keys in r1
	doc, err := mine.SealJSON([]byte(`{"envs":[{"id":"e2","vars":{"password":"","user":"","new":""}}],
	  "projects":[{"id":"p1","requests":[
	    {"id":"r2","auth":{"password":"typed","username":"u2"}},
	    {"id":"r1","auth":{"password":""},"headers":[{"k":"X-New","v":""},{"k":"X-API-Key","v":""},{"k":"x-api-key","v":""}]},
	    {"id":"r3","auth":{"password":""}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	out, kept, err := mine.KeepLost(doc, stored)
	if err != nil || kept != 5 {
		t.Fatalf("kept %d, want 5: %v", kept, err)
	}
	got, lost, err := theirs.OpenJSON(out)
	if err != nil || lost != 1 { // the password typed since is sealed with the new key
		t.Fatalf("%d values do not open with the first key, want 1: %v\n%s", lost, err, got)
	}
	want := `{"envs":[{"id":"e2","vars":{"new":"","password":"prod","user":"u"}}],"projects":[{"id":"p1","requests":[` +
		`{"auth":{"password":"","username":"u2"},"id":"r2"},` +
		`{"auth":{"password":"r1"},"headers":[{"k":"X-New","v":""},{"k":"X-API-Key","v":"k1"},{"k":"x-api-key","v":"k2"}],"id":"r1"},` +
		`{"auth":{"password":""},"id":"r3"}]}]}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if again, _, _ := mine.OpenJSON(out); !strings.Contains(string(again), `"typed"`) {
		t.Error("the password typed since is gone")
	}

	dropped, err := mine.DropLost(out)
	if err != nil || mine.HasLost() {
		t.Fatal("still unreadable after dropping them", err)
	}
	if again, lost, _ := mine.OpenJSON(dropped); lost != 0 || !strings.Contains(string(again), `"typed"`) {
		t.Errorf("after dropping: %d lost\n%s", lost, again)
	}
}
