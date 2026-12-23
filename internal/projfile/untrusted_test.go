package projfile

// Project files and folders come from other people. These tests cover what a hostile one must not be able to do.

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, p, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip("cannot create symbolic links here:", err)
	}
}

func wantFile(t *testing.T, p, text string) {
	t.Helper()
	if b, err := os.ReadFile(p); err != nil || string(b) != text {
		t.Fatalf("%s was touched: %q %v", p, b, err)
	}
}

func TestParseDropsLocalState(t *testing.T) {
	m, err := Parse([]byte(`{"format":"` + Format + `","version":1,"project":{"id":"p","name":"P","file":"/some/folder","sourceReview":false,"loadError":"x"}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range transient {
		if _, ok := m.Project[k]; ok {
			t.Errorf("a project file must not set %q", k)
		}
	}
	if m.Project["name"] != "P" {
		t.Fatal("other fields must stay")
	}
}

func TestWriteDirRefusesLinks(t *testing.T) {
	project := map[string]any{"id": "p", "name": "P",
		"requests": []any{map[string]any{"id": "r", "name": "a", "body": "new text"}}}
	for name, link := range map[string]string{"request file": "requests/a.xml", "manifest": ManifestName} {
		t.Run(name, func(t *testing.T) {
			dir, target := t.TempDir(), filepath.Join(t.TempDir(), "settings")
			write(t, target, "keep me")
			symlink(t, target, filepath.Join(dir, filepath.FromSlash(link)))
			if err := WriteDir(dir, Build(project, nil)); err == nil {
				t.Error("no error for a linked file")
			}
			wantFile(t, target, "keep me")
		})
	}
	t.Run("link to a file in the same folder", func(t *testing.T) { // for example .git/config
		dir := t.TempDir()
		target := filepath.Join(dir, ".git", "config")
		write(t, target, "keep me")
		symlink(t, filepath.Join("..", ".git", "config"), filepath.Join(dir, "requests", "a.xml"))
		if err := WriteDir(dir, Build(project, nil)); err == nil {
			t.Error("no error for a linked file")
		}
		wantFile(t, target, "keep me")
	})
	for _, sub := range []string{"requests", "scripts"} { // stale files are deleted from these two
		t.Run("folder "+sub, func(t *testing.T) {
			dir, other := t.TempDir(), t.TempDir()
			xml, js := filepath.Join(other, "mine.xml"), filepath.Join(other, "mine.js")
			write(t, xml, "keep me")
			write(t, js, "keep me")
			symlink(t, other, filepath.Join(dir, sub))
			if err := WriteDir(dir, Build(map[string]any{"id": "p", "name": "P"}, nil)); err == nil {
				t.Error("no error for a linked folder")
			}
			wantFile(t, xml, "keep me")
			wantFile(t, js, "keep me")
		})
	}
}

func TestReadRefusesLinks(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "private")
	write(t, secret, "private text")
	manifest := `{"format":"` + Format + `","version":1,"project":{"id":"p","name":"P","requests":[{"id":"r","name":"a","bodyFile":"requests/a.xml"}]}}`

	dir := t.TempDir()
	write(t, filepath.Join(dir, ManifestName), manifest)
	write(t, filepath.Join(dir, "requests", "a.xml"), "<a/>\n")
	if _, err := Read(dir); err != nil {
		t.Fatalf("plain folder: %v", err)
	}
	before := Hash(dir)

	if err := os.Remove(filepath.Join(dir, "requests", "a.xml")); err != nil {
		t.Fatal(err)
	}
	symlink(t, secret, filepath.Join(dir, "requests", "a.xml"))
	if m, err := Read(dir); err == nil {
		t.Fatalf("read through a link: %v", m.Project)
	}
	if h := Hash(dir); h == before {
		t.Fatal("a file replaced by a link must count as a change")
	}
}

func TestNeedsSourceReview(t *testing.T) {
	for src, want := range map[string]bool{
		"https://host/svc?wsdl":                   false,
		"/wsdl/calc.wsdl":                         false,
		"https://host/svc?p=${password}":          true,
		"${base}/svc?wsdl":                        true,
		`<x schemaLocation="https://h/${token}">`: true,
	} {
		if got := NeedsSourceReview(map[string]any{"source": src}); got != want {
			t.Errorf("%s: %v", src, got)
		}
	}
	if !NeedsSourceReview(map[string]any{"source": "/copy.wsdl", "remoteSource": "https://h/${token}"}) {
		t.Error("remoteSource is not checked")
	}
}

// Go accepts JSON names in any letter case, so another spelling must not slip past the checks on the exact one.
func TestParseDropsOtherSpellings(t *testing.T) {
	m, err := Parse([]byte(`{"format":"` + Format + `","version":1,"project":{"id":"p","Source":"https://h/${pw}","sourcereview":false,"FILE":"/x","REMOTESOURCE":"y","source":"https://h/svc"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Project) != 2 || m.Project["source"] != "https://h/svc" {
		t.Fatalf("project: %v", m.Project)
	}
}

func TestReadOnlyTakesProjectParts(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".git", "config"), "token")
	write(t, filepath.Join(dir, "requests", "a.xml"), "<a/>\n")
	write(t, filepath.Join(dir, "scripts", "a.js"), "log(1)\n")
	for project, ok := range map[string]bool{
		`"requests":[{"bodyFile":"requests/a.xml"}]`:                                         true,
		`"requests":[{"bodyFile":".git/config"}]`:                                            false,
		`"requests":[{"bodyFile":"requests/../.git/config"}]`:                                false,
		`"requests":[{"bodyFile":"../a.xml"}]`:                                               false,
		`"suites":[{"cases":[{"setupScriptFile":"scripts/a.js"}]}]`:                          true,
		`"suites":[{"cases":[{"setupScriptFile":".git/config"}]}]`:                           false,
		`"suites":[{"cases":[{"steps":[{"type":"script","scriptFile":"requests/a.xml"}]}]}]`: false,
	} {
		write(t, filepath.Join(dir, ManifestName), `{"format":"`+Format+`","version":1,"project":{"id":"p",`+project+`}}`)
		if _, err := Read(dir); (err == nil) != ok {
			t.Errorf("%s: %v", project, err)
		}
	}
}
