package projfile

import (
	"os"
	"path/filepath"
	"testing"
)

// Saving removes the files of deleted requests and scripts, but only those: the folder is a git checkout, and
// people keep files of their own next to SoapDeck's.
func TestSavingKeepsFilesOfOthers(t *testing.T) {
	dir := t.TempDir()
	project := func(reqs ...string) *Manifest {
		var l []any
		for _, r := range reqs {
			l = append(l, map[string]any{"id": r, "name": r, "body": "<" + r + "/>"})
		}
		return Build(map[string]any{"id": "p", "name": "P", "requests": l}, nil)
	}
	if err := WriteDir(dir, project("one", "two")); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dir, "scripts"), 0o755)
	mine := []string{"scripts/build.js", "requests/notes.xml", "requests/readme.md"}
	for _, f := range mine {
		os.WriteFile(filepath.Join(dir, f), []byte("mine"), 0o644)
	}
	if err := WriteDir(dir, project("one", "notes")); err != nil {
		t.Fatal(err)
	}
	for _, f := range mine {
		if b, _ := os.ReadFile(filepath.Join(dir, f)); string(b) != "mine" {
			t.Errorf("%s was deleted or changed", f)
		}
	}
	if m, err := Read(dir); err != nil || m.Project["requests"].([]any)[1].(map[string]any)["body"] != "<notes/>" {
		t.Errorf("a request with the name of such a file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "requests", "two.xml")); err == nil {
		t.Error("the file of a deleted request is still there")
	}
}

// The folder can change while SoapDeck writes to it, for example by a git pull. SoapDeck must not take what it finds
// afterwards for its own work, because the next save would then write over it.
func TestSyncNoticesAChangeMadeMeanwhile(t *testing.T) {
	project := func(body string) *Manifest {
		return Build(map[string]any{"id": "p", "name": "P", "requests": []any{map[string]any{"id": "a", "name": "a", "body": body}, map[string]any{"id": "b", "name": "b", "body": "<b/>"}}}, nil)
	}
	for name, pull := range map[string]func(dir string){
		"nothing":            func(string) {},
		"a request":          func(d string) { os.WriteFile(filepath.Join(d, "requests", "a.xml"), []byte("<theirs/>\n"), 0o644) },
		"a new file":         func(d string) { os.WriteFile(filepath.Join(d, "requests", "c.xml"), []byte("<c/>\n"), 0o644) },
		"a deleted file":     func(d string) { os.Remove(filepath.Join(d, "requests", "b.xml")) },
		"the manifest":       func(d string) { os.WriteFile(filepath.Join(d, ManifestName), []byte("{}"), 0o644) },
		"the folder is gone": func(d string) { os.RemoveAll(d) },
	} {
		dir := filepath.Join(t.TempDir(), "p")
		known, err := Sync(dir, project("<v1/>"), "")
		if err != nil || known == "" || known != Hash(dir) {
			t.Fatal(name, err)
		}
		testHookWritten = pull
		known, err = Sync(dir, project("<v2/>"), known)
		testHookWritten = func(string) {}
		if err != nil {
			t.Fatal(name, err)
		}
		if same := known == Hash(dir); same != (name == "nothing") {
			t.Errorf("%s: taken for SoapDeck's own work: %v", name, same)
		}
		if _, err = Sync(dir, project("<v3/>"), known); (err == nil) != (name == "nothing") {
			t.Errorf("%s: next save: %v", name, err)
		}
	}
	dir := t.TempDir()
	if err := WriteDir(dir, project("<x/>")); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(dir, project("<y/>"), ""); err != ErrChanged {
		t.Errorf("a folder without a record: %v", err)
	}
}

// On Windows and macOS, Add.xml and add.xml are one file, so writing one must not delete the other, and the folder must
// not count as changed afterwards.
func TestSavingARequestFileWithCapitals(t *testing.T) {
	for range 20 { // the order of a map once decided it
		dir := t.TempDir()
		write(t, filepath.Join(dir, "requests", "Add.xml"), "<old/>\n")
		write(t, filepath.Join(dir, "wsdl", "Calc.wsdl"), "<old/>")
		write(t, filepath.Join(dir, ManifestName), `{"format":"soapdeck-project","version":1,"project":{"id":"p","name":"P","requests":[{"id":"a","name":"Add","bodyFile":"requests/Add.xml"}]}}`)
		m := Build(map[string]any{"id": "p", "name": "P", "requests": []any{map[string]any{"id": "a", "name": "Add", "body": "<new/>"}}}, nil)
		m.Files = map[string]string{"wsdl/calc.wsdl": "<new/>"}
		known, err := Sync(dir, m, Hash(dir))
		if err != nil || known != Hash(dir) {
			t.Fatalf("%v, counts as changed: %v", err, known != Hash(dir))
		}
		m, err = Read(dir)
		if err != nil || m.Project["requests"].([]any)[0].(map[string]any)["body"] != "<new/>" {
			t.Fatal(err, m)
		}
	}
}

// Someone's own Add.xml must stay as it is when SoapDeck writes a request named Add: add.xml would be the same file on
// Windows and macOS, and a git checkout can move between systems.
func TestSavingKeepsFilesOfOthersInCapitals(t *testing.T) {
	dir := t.TempDir()
	if err := WriteDir(dir, Build(map[string]any{"id": "p", "name": "P", "requests": []any{}}, nil)); err != nil {
		t.Fatal(err)
	}
	mine := []string{"requests/Add.xml", "scripts/P-Setup.JS", "requests/ADD-2.xml"}
	for _, f := range mine {
		write(t, filepath.Join(dir, f), "mine")
	}
	m := func(body string) *Manifest {
		return Build(map[string]any{"id": "p", "name": "P", "requests": []any{map[string]any{"id": "a", "name": "Add", "body": body}, map[string]any{"id": "b", "name": "ADD", "body": "<b/>"}}}, nil)
	}
	for _, body := range []string{"<v1/>", "<v2/>"} {
		if err := WriteDir(dir, m(body)); err != nil {
			t.Fatal(err)
		}
		for _, f := range mine {
			if b, _ := os.ReadFile(filepath.Join(dir, f)); string(b) != "mine" {
				t.Errorf("%s was changed: %s", f, b)
			}
		}
		for _, f := range []string{"add.xml", "add-2.xml"} {
			ents, _ := os.ReadDir(filepath.Join(dir, "requests"))
			for _, e := range ents {
				if e.Name() == f {
					t.Errorf("%s was written next to a file of the same name in capitals", f)
				}
			}
		}
		if got, err := Read(dir); err != nil || got.Project["requests"].([]any)[0].(map[string]any)["body"] != body || got.Project["requests"].([]any)[1].(map[string]any)["body"] != "<b/>" {
			t.Errorf("read back: %v, %v", got, err)
		}
	}
	if ents, _ := os.ReadDir(filepath.Join(dir, "requests")); len(ents) != 4 {
		t.Errorf("files: %v", ents)
	}
}
