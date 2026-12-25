package projfile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A git pull can change only a WSDL or XSD. SoapDeck keeps copies of the ones it loaded from elsewhere, and must not put
// them back over the new ones.
func TestSyncNoticesChangedWSDLFiles(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "a.wsdl"), "<a/>")
	write(t, filepath.Join(src, "types", "t.xsd"), "<t/>")
	project := func() *Manifest {
		m := Build(map[string]any{"id": "p", "name": "P", "source": filepath.Join(src, "a.wsdl"), "requests": []any{}}, nil)
		if w := m.EmbedLocalWSDL([]string{filepath.Join(src, "a.wsdl"), filepath.Join(src, "types", "t.xsd")}); len(w) > 0 {
			t.Fatal(w)
		}
		return m
	}
	for name, pull := range map[string]func(dir string){
		"the WSDL":         func(d string) { write(t, filepath.Join(d, "wsdl", "a.wsdl"), "<theirs/>") },
		"an XSD below":     func(d string) { write(t, filepath.Join(d, "wsdl", "types", "t.xsd"), "<theirs/>") },
		"a new XSD":        func(d string) { write(t, filepath.Join(d, "wsdl", "types", "new.xsd"), "<theirs/>") },
		"a deleted XSD":    func(d string) { os.Remove(filepath.Join(d, "wsdl", "types", "t.xsd")) },
		"no WSDLs anymore": func(d string) { os.RemoveAll(filepath.Join(d, "wsdl")) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "p")
			known, err := Sync(dir, project(), "")
			if err != nil || Hash(dir) != known {
				t.Fatalf("saving: %v", err)
			}
			if again, err := Sync(dir, project(), known); err != nil || again != known {
				t.Fatalf("saving the same again: %v", err)
			}
			pull(dir)
			want := tree(t, dir)
			if _, err := Sync(dir, project(), known); !errors.Is(err, ErrChanged) {
				t.Errorf("not noticed: %v", err)
			}
			if Same(known, Hash(dir)) {
				t.Error("the folder does not count as changed")
			}
			if got := tree(t, dir); got != want {
				t.Errorf("files were written:\n%s\nwant\n%s", got, want)
			}

			// the same while SoapDeck writes
			dir = filepath.Join(t.TempDir(), "p")
			testHookWritten = func(d string) { pull(d) }
			known, err = Sync(dir, project(), "")
			testHookWritten = func(string) {}
			if err != nil || Same(known, Hash(dir)) {
				t.Errorf("not noticed during a save: %v", err)
			}
		})
	}
}

func tree(t *testing.T, dir string) string {
	var b strings.Builder
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			text, _ := os.ReadFile(p)
			b.WriteString(p + ": " + string(text) + "\n")
		}
		return nil
	})
	return b.String()
}

// Fingerprints stored by SoapDeck 1.0.8 and earlier do not cover the WSDL files. After an update, the folders are not
// shown as changed.
func TestOldFingerprint(t *testing.T) {
	dir := t.TempDir()
	m := Build(map[string]any{"id": "p", "name": "P", "requests": []any{map[string]any{"id": "a", "name": "a", "body": "<a/>"}}}, nil)
	m.Files = map[string]string{"wsdl/a.wsdl": "<a/>"}
	now, err := Sync(dir, m, "")
	if err != nil {
		t.Fatal(err)
	}
	old, _, ok := strings.Cut(now, "-")
	if !ok || len(old) != 64 {
		t.Fatalf("fingerprint %q", now)
	}
	if !Same(old, Hash(dir)) {
		t.Error("an unchanged folder counts as changed after the update")
	}
	if got, err := Sync(dir, m, old); err != nil || got != now {
		t.Errorf("saving after the update: %q, %v", got, err)
	}
	write(t, filepath.Join(dir, "requests", "a.xml"), "<theirs/>")
	if _, err := Sync(dir, m, old); !errors.Is(err, ErrChanged) || Same(old, Hash(dir)) {
		t.Errorf("a changed request is not noticed after the update: %v", err)
	}
	if Same("", Hash(dir)) || Same(old, "") || !Same("", "") {
		t.Error("a missing folder is the same only as a missing folder")
	}
}

// The files in wsdl/ are read to notice changes. A link there must not lead SoapDeck out of the folder.
func TestFingerprintDoesNotFollowLinksInWSDL(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	write(t, filepath.Join(other, "secret.txt"), "one")
	write(t, filepath.Join(dir, ManifestName), "{}")
	write(t, filepath.Join(dir, "wsdl", "a.wsdl"), "<a/>")
	for _, l := range []string{"file.xsd", "folder"} {
		target := other
		if l == "file.xsd" {
			target = filepath.Join(other, "secret.txt")
		}
		if err := os.Symlink(target, filepath.Join(dir, "wsdl", l)); err != nil {
			t.Skip(err)
		}
	}
	before := Hash(dir)
	write(t, filepath.Join(other, "secret.txt"), "two")
	if before == "" || Hash(dir) != before {
		t.Error("the fingerprint depends on a file outside the folder")
	}
}
