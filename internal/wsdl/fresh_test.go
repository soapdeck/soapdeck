package wsdl

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func copyCalc(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range []string{"calc.wsdl", "common.xsd"} {
		b, err := os.ReadFile("../../testdata/" + n)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A WSDL or schema file that changed on disk is read again, not checked against what it said before.
func TestSchemaCacheNoticesChangedFiles(t *testing.T) {
	every := schemaCheckEvery
	schemaCheckEvery = 0
	t.Cleanup(func() { schemaCheckEvery = every })
	dir := copyCalc(t)
	src := filepath.Join(dir, "calc.wsdl")
	a, err := LoadSchema(src, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := LoadSchema(src, nil, false); b != a {
		t.Error("an unchanged WSDL was loaded twice")
	}
	x, _ := os.ReadFile(filepath.Join(dir, "common.xsd"))
	if err := os.WriteFile(filepath.Join(dir, "common.xsd"), append(x, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := LoadSchema(src, nil, false); err != nil || c == a {
		t.Errorf("the changed schema was not read: %v", err)
	}
	seen := See([]string{src, "http://x.test/a.xsd"})
	seen.at = seen.at.Add(-time.Minute) // the clock on Windows can stand still between two readings
	if seen.Stale(time.Hour) || !seen.Stale(time.Second) || seen.Stale(0) {
		t.Error("the age of remote documents")
	}
	local := See([]string{src})
	local.at = local.at.Add(-time.Minute)
	if local.Stale(time.Second) {
		t.Error("local files have no age")
	}
}

func TestSchemaStaysWhenItsServerIsAway(t *testing.T) {
	b, err := os.ReadFile("../../testdata/shop2.wsdl")
	if err != nil {
		t.Fatal(err)
	}
	away := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if away {
			w.WriteHeader(503)
			return
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	first, err := LoadSchema(srv.URL, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond) // so it has an age on Windows, where the clock moves in steps
	away = true
	ForgetSchemaAfter(srv.URL, time.Nanosecond)
	if again, err := LoadSchema(srv.URL, nil, false); err != nil || again != first {
		t.Errorf("the schema is gone: %v", err)
	}
	if _, err := LoadSchema(srv.URL, nil, true); err == nil {
		t.Error("a fresh one was asked for")
	}
	away = false
	ForgetSchemaAfter(srv.URL, time.Nanosecond)
	if again, err := LoadSchema(srv.URL, nil, false); err != nil || again == first {
		t.Errorf("not read again: %v", err)
	}
}
