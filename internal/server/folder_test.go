package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/projfile"
)

func folderFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(dir, p)
			out[filepath.ToSlash(rel)] = string(b)
		}
		return nil
	})
	return out
}

func sameFiles(t *testing.T, name, dir string, want map[string]string) {
	t.Helper()
	got := folderFiles(t, dir)
	for f, c := range want {
		if g, ok := got[f]; !ok || g != c {
			t.Errorf("%s: %s is gone or changed: %q", name, f, g)
		}
	}
	for f := range got {
		if _, ok := want[f]; !ok {
			t.Errorf("%s: new file %s", name, f)
		}
	}
}

func proj(id, name, req string) map[string]any {
	return map[string]any{"id": id, "name": name, "raw": true, "requests": []any{map[string]any{"id": id + "r", "name": req, "body": "<" + req + "/>"}}}
}

// A folder whose soapdeck.json cannot be read still holds someone's project, for example in the middle of a git merge.
func TestExportLeavesADamagedProjectFolderAlone(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := s.Handler()
	for name, damage := range map[string]func(string) string{
		"conflict markers": func(m string) string { return "<<<<<<< HEAD\n" + m + "=======\n" + m + ">>>>>>> theirs\n" },
		"empty":            func(string) string { return "" },
		"other JSON":       func(string) string { return `{"name":"something else"}` },
		"newer version":    func(m string) string { return strings.Replace(m, `"version": 1`, `"version": 99`, 1) },
	} {
		dir := t.TempDir()
		if err := projfile.WriteDir(dir, projfile.Build(proj("theirs", "Theirs", "orders"), nil)); err != nil {
			t.Fatal(err)
		}
		mf := filepath.Join(dir, projfile.ManifestName)
		b, _ := os.ReadFile(mf)
		os.WriteFile(mf, []byte(damage(string(b))), 0o644)
		want := folderFiles(t, dir)
		var out map[string]any
		c := pcall(t, h, "POST", "/api/project/export", map[string]any{"project": proj("mine", "Mine", "add"), "format": "folder", "path": dir}, &out)
		if c != 409 || !strings.Contains(str(out, "error"), projfile.ManifestName) {
			t.Errorf("%s: %d %v", name, c, out)
		}
		sameFiles(t, name, dir, want)
	}
}

// Exporting into a folder that is no project makes a subfolder with the project's name. That one can be someone's too.
func TestExportLeavesAFolderOfTheSameNameAlone(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := s.Handler()
	code := t.TempDir()
	os.MkdirAll(filepath.Join(code, "shop", "scripts"), 0o755)
	os.WriteFile(filepath.Join(code, "shop", "scripts", "build.js"), []byte("mine"), 0o644)
	want := folderFiles(t, code)
	var out map[string]any
	if c := pcall(t, h, "POST", "/api/project/export", map[string]any{"project": proj("p", "shop", "add"), "format": "folder", "path": code}, &out); c != 409 {
		t.Errorf("%d %v", c, out)
	}
	sameFiles(t, "same name", code, want)

	// an empty one, or one that holds this project already, is fine
	os.Mkdir(filepath.Join(code, "empty"), 0o755)
	for range 2 {
		if c := pcall(t, h, "POST", "/api/project/export", map[string]any{"project": proj("e", "empty", "add"), "format": "folder", "path": code}, &out); c != 200 || str(out, "path") != filepath.Join(code, "empty") {
			t.Fatalf("%d %v", c, out)
		}
	}
	// another project in it is not
	if c := pcall(t, h, "POST", "/api/project/export", map[string]any{"project": proj("x", "empty", "add"), "format": "folder", "path": code}, &out); c != 409 {
		t.Fatalf("%d %v", c, out)
	}
}

// A linked folder that SoapDeck has no record of writing or reading is not written over either.
func TestSaveLeavesAnUnknownFolderAlone(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := s.Handler()
	dir := t.TempDir()
	if err := projfile.WriteDir(dir, projfile.Build(proj("theirs", "Theirs", "orders"), nil)); err != nil {
		t.Fatal(err)
	}
	want := folderFiles(t, dir)
	p := proj("mine", "Mine", "add")
	p["file"] = dir
	if c := pcall(t, h, "PUT", "/api/workspace", map[string]any{"projects": []any{p}}, nil); c != 200 {
		t.Fatal(c)
	}
	sameFiles(t, "unknown", dir, want)
}
