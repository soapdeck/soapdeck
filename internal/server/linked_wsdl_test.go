package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/projfile"
)

const importingWSDL = `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="u">` +
	`<types><xs:schema><xs:import namespace="q" schemaLocation="x.xsd"/></xs:schema></types></definitions>`

const plainSchema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="q"/>`

// A WSDL or schema in a project folder may be a link to a private file: it must not be loaded or exported.
func TestLinkedDefinitionsAreNotFollowed(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := s.Handler()
	private := filepath.Join(t.TempDir(), "private.xml")
	schema := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><!-- private text --></xs:schema>`
	put := func(p, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, p string) {
		t.Helper()
		if err := os.Symlink(target, p); err != nil {
			t.Skip("cannot create symbolic links here:", err)
		}
	}
	put(private, schema)
	export := func(src string) (string, []string) {
		t.Helper()
		var ex struct {
			Content  string   `json:"content"`
			Warnings []string `json:"warnings"`
		}
		project := map[string]any{"id": "p", "name": "P", "source": src, "requests": []any{}}
		if c := pcall(t, h, "POST", "/api/project/export", map[string]any{"project": project, "format": "bundle"}, &ex); c != 200 {
			t.Fatalf("export: %d", c)
		}
		return ex.Content, ex.Warnings
	}
	folder := func() string {
		dir := t.TempDir()
		put(filepath.Join(dir, projfile.ManifestName), bundle(t, map[string]any{"id": "p", "name": "P", "source": "wsdl/a.wsdl"}))
		put(filepath.Join(dir, "wsdl", "a.wsdl"), importingWSDL)
		return dir
	}

	t.Run("schema", func(t *testing.T) {
		dir := folder()
		link(private, filepath.Join(dir, "wsdl", "x.xsd"))
		if content, _ := export(filepath.Join(dir, "wsdl", "a.wsdl")); strings.Contains(content, "private text") {
			t.Error("a linked schema was exported")
		}
	})
	t.Run("schema that becomes a link after it was loaded", func(t *testing.T) { // for example by a git pull
		dir := folder()
		xsd := filepath.Join(dir, "wsdl", "x.xsd")
		put(xsd, plainSchema)
		if content, _ := export(filepath.Join(dir, "wsdl", "a.wsdl")); !strings.Contains(content, "wsdl/x.xsd") {
			t.Fatal("a plain schema must be exported")
		}
		if err := os.Remove(xsd); err != nil {
			t.Fatal(err)
		}
		link(private, xsd)
		content, warnings := export(filepath.Join(dir, "wsdl", "a.wsdl"))
		if strings.Contains(content, "private text") || len(warnings) == 0 {
			t.Errorf("a linked schema was exported, warnings %v", warnings)
		}
	})
	t.Run("WSDL", func(t *testing.T) {
		dir := folder()
		wsdl := filepath.Join(dir, "wsdl", "a.wsdl")
		other := filepath.Join(t.TempDir(), "other.wsdl")
		put(other, importingWSDL)
		if err := os.Remove(wsdl); err != nil {
			t.Fatal(err)
		}
		link(other, wsdl)
		if c := pcall(t, h, "POST", "/api/wsdl", map[string]any{"source": wsdl}, nil); c != 422 {
			t.Errorf("a linked WSDL was loaded: %d", c)
		}
	})
	t.Run("folder", func(t *testing.T) {
		dir, other := folder(), t.TempDir()
		put(filepath.Join(other, "a.wsdl"), importingWSDL)
		if err := os.RemoveAll(filepath.Join(dir, "wsdl")); err != nil {
			t.Fatal(err)
		}
		link(other, filepath.Join(dir, "wsdl"))
		if c := pcall(t, h, "POST", "/api/wsdl", map[string]any{"source": filepath.Join(dir, "wsdl", "a.wsdl")}, nil); c != 422 {
			t.Errorf("a WSDL in a linked folder was loaded: %d", c)
		}
	})
	t.Run("the user's own files", func(t *testing.T) { // no project folder: links are the user's choice
		dir := t.TempDir()
		put(filepath.Join(dir, "real.wsdl"), importingWSDL)
		link(filepath.Join(dir, "real.wsdl"), filepath.Join(dir, "a.wsdl"))
		if c := pcall(t, h, "POST", "/api/wsdl", map[string]any{"source": filepath.Join(dir, "a.wsdl")}, nil); c != 200 {
			t.Errorf("a linked WSDL outside a project folder must load: %d", c)
		}
	})
}

// A WSDL can name any XML file next to it as an import. Exporting must not copy one that is not a WSDL or schema.
func TestOnlySchemasAreCopiedWithAWSDL(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	dir := t.TempDir()
	for name, text := range map[string]string{"a.wsdl": importingWSDL, "x.xsd": "<settings>private text</settings>"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var ex struct {
		Content string `json:"content"`
	}
	project := map[string]any{"id": "p", "name": "P", "source": filepath.Join(dir, "a.wsdl"), "requests": []any{}}
	if c := pcall(t, s.Handler(), "POST", "/api/project/export", map[string]any{"project": project, "format": "bundle"}, &ex); c != 200 {
		t.Fatalf("export: %d", c)
	}
	if strings.Contains(ex.Content, "private text") {
		t.Error("a file that is not a schema was exported")
	}
}
