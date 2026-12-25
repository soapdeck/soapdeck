package wsdl

import (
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
	if seen.Stale(time.Hour) || !seen.Stale(time.Nanosecond) || seen.Stale(0) {
		t.Error("the age of remote documents")
	}
	if See([]string{src}).Stale(time.Nanosecond) {
		t.Error("local files have no age")
	}
}
