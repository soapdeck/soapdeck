package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const secretDoc = `{"projects":[{"id":"p1","name":"P","requests":[
  {"id":"r1","name":"R1","auth":{"type":"basic","username":"u","password":"pw-one"},"headers":[{"k":"X-Env","v":"t"},{"k":"X-API-Key","v":"key-one"},{"k":"X-API-Key","v":"key-two"}]},
  {"id":"r2","name":"R2","auth":{"type":"none"},"headers":[]}],
  "suites":[{"id":"s1","cases":[{"id":"c1","steps":[{"id":"t1","auth":{"password":"pw-step"}}]}]}]}],
  "profiles":[{"id":"f1","name":"mTLS","tls":{"clientKeyPassword":"pw-tls"}}],
  "envs":[{"id":"e1","name":"Prod","vars":{"password":"pw-env","host":"h.example"}}]}`

// A key that cannot be read (a locked keyring, a dismissed prompt) must not cost anyone their passwords: the next
// save sends blanks for them, and those blanks used to replace the encrypted values for good.
func TestSecretsSurviveAnUnreadableKey(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SaveWorkspace([]byte(secretDoc)); err != nil {
		t.Fatal(err)
	}
	d.Close()
	key, away := filepath.Join(dir, "secret.key"), filepath.Join(t.TempDir(), "secret.key")
	if err := os.Rename(key, away); err != nil {
		t.Fatal(err)
	}

	// started while the key is out of reach: the values read as empty, and the interface saves what it was given
	d, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.Workspace()
	if err != nil || strings.Contains(string(b), "pw-") || d.LostSecrets() != 7 {
		t.Fatalf("lost %d, %v\n%s", d.LostSecrets(), err, b)
	}
	edited := strings.Replace(string(b), `"name":"R2"`, `"name":"R2 renamed"`, 1)
	for i := 0; i < 2; i++ {
		if err := d.SaveWorkspace([]byte(edited)); err != nil {
			t.Fatal(err)
		}
	}
	if d.LostSecrets() != 7 {
		t.Errorf("%d values counted as unreadable after saving, want 7", d.LostSecrets())
	}
	// the same for a save of only what changed: here a suite and one of two requests
	if _, _, err := d.SaveChanges(patch(t, `{"workspace":{"profiles":[{"id":"f1","name":"mTLS","tls":{"clientKeyPassword":""}}],"envs":[{"id":"e1","name":"Prod","vars":{"password":"","host":""}}],
		"projects":[{"id":"p1","name":"P","requests":[{"id":"r1","name":"R1 renamed","auth":{"type":"basic","username":"u","password":""},"headers":[{"k":"X-Env","v":"t"},{"k":"X-API-Key","v":""},{"k":"X-API-Key","v":""}]}],
		"suites":[{"id":"s1","cases":[{"id":"c1","steps":[{"id":"t1","auth":{"password":""}}]}]}]}]},"projects":["p1"],"requests":{"p1":["r1","r2"]}}`), nil, ""); err != nil {
		t.Fatal(err)
	}
	if d.LostSecrets() != 7 {
		t.Errorf("%d values counted as unreadable after saving a part, want 7", d.LostSecrets())
	}
	d.Close()

	if err := os.Rename(away, key); err != nil {
		t.Fatal(err)
	}
	d, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	b, _ = d.Workspace()
	for _, s := range []string{"pw-one", "key-one", "key-two", "pw-step", "pw-tls", "pw-env", "h.example", "R1 renamed", "R2 renamed"} {
		if !strings.Contains(string(b), s) {
			t.Errorf("%s is gone after a start without the key", s)
		}
	}
	if d.LostSecrets() != 0 {
		t.Errorf("%d values still unreadable", d.LostSecrets())
	}
}
