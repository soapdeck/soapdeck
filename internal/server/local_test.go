package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/store"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func copyCalc(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []string{"calc.wsdl", "common.xsd"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A project reloaded from its folder stays in the workspace it is in here.
func TestReloadedProjectStaysInItsWorkspace(t *testing.T) {
	h := testServer(t).Handler()
	dir := filepath.Join(t.TempDir(), "p")
	p := proj("p", "P", "add")
	p["workspace"] = "mine"
	if c := pcall(t, h, "POST", "/api/project/export", map[string]any{"project": p, "format": "folder", "path": dir}, nil); c != 200 {
		t.Fatal(c)
	}
	manifest := filepath.Join(dir, "soapdeck.json")
	b, _ := os.ReadFile(manifest)
	if strings.Contains(string(b), "mine") {
		t.Errorf("the workspace is in the shared file: %s", b)
	}
	if err := os.WriteFile(manifest, []byte(strings.Replace(string(b), `"name": "P"`, `"name": "P", "workspace": "theirs"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	p["file"] = dir
	var re struct {
		Project map[string]any `json:"project"`
	}
	if c := pcall(t, h, "POST", "/api/project/reload", map[string]any{"project": p}, &re); c != 200 || re.Project["workspace"] != "mine" {
		t.Errorf("%d %v", c, re.Project)
	}
	delete(p, "workspace")
	re.Project = nil
	if c := pcall(t, h, "POST", "/api/project/reload", map[string]any{"project": p}, &re); c != 200 || re.Project["workspace"] != nil {
		t.Errorf("%d %v", c, re.Project)
	}
}

// Your own folders are nobody's business: a WSDL that was moved away must not put its path into the shared file.
func TestMovedWSDLDoesNotShareItsPath(t *testing.T) {
	h := testServer(t).Handler()
	src, dir := copyCalc(t), filepath.Join(t.TempDir(), "p")
	p := proj("p", "P", "add")
	p["source"] = filepath.Join(src, "calc.wsdl")
	if c := pcall(t, h, "POST", "/api/project/export", map[string]any{"project": p, "format": "folder", "path": dir}, nil); c != 200 {
		t.Fatal(c)
	}
	p["file"] = dir
	if c := pcall(t, h, "PUT", "/api/workspace", map[string]any{"projects": []any{p}}, nil); c != 200 {
		t.Fatal(c)
	}
	var file struct{ Content string }
	asURL := map[string]any{"id": "p", "name": "P", "requests": []any{}, "source": "file:///" + strings.TrimPrefix(filepath.ToSlash(filepath.Join(src, "calc.wsdl")), "/")}
	if c := pcall(t, h, "POST", "/api/project/export", map[string]any{"project": asURL, "format": "bundle"}, &file); c != 200 || !strings.Contains(file.Content, `"source": "wsdl/calc.wsdl"`) || !strings.Contains(file.Content, `"wsdl/common.xsd"`) {
		t.Errorf("a file:/// address: %d %s", c, file.Content)
	}
	if err := os.Remove(filepath.Join(src, "calc.wsdl")); err != nil {
		t.Fatal(err)
	}
	p["name"] = "Renamed"
	if c := pcall(t, h, "PUT", "/api/workspace", map[string]any{"projects": []any{p}}, nil); c != 200 {
		t.Fatal(c)
	}
	files := folderFiles(t, dir)
	m := files["soapdeck.json"]
	if !strings.Contains(m, "Renamed") || !strings.Contains(m, `"source": "wsdl/calc.wsdl"`) || strings.Contains(m, filepath.Base(filepath.Dir(src))) {
		t.Errorf("%s", m)
	}
	if files["wsdl/calc.wsdl"] == "" || files["wsdl/common.xsd"] == "" {
		t.Error("the copy of the WSDL is gone")
	}
	var out struct {
		Content  string   `json:"content"`
		Warnings []string `json:"warnings"`
	}
	if c := pcall(t, h, "POST", "/api/project/export", map[string]any{"project": p, "format": "bundle"}, &out); c != 200 || strings.Contains(out.Content, filepath.Base(filepath.Dir(src))) || len(out.Warnings) == 0 {
		t.Errorf("%d %+v", c, out)
	}
}

// A schema that the WSDL starts to import later is copied to the folder too.
func TestNewImportsAreCopiedToTheFolder(t *testing.T) {
	h := testServer(t).Handler()
	src, dir := copyCalc(t), filepath.Join(t.TempDir(), "p")
	p := proj("p", "P", "add")
	p["source"], p["file"] = filepath.Join(src, "calc.wsdl"), dir
	if c := pcall(t, h, "PUT", "/api/workspace", map[string]any{"projects": []any{p}}, nil); c != 200 {
		t.Fatal(c)
	}
	xsd := filepath.Join(src, "common.xsd")
	b, _ := os.ReadFile(xsd)
	i := strings.Index(string(b), ">\n") // the end of the schema's start tag
	if j := strings.Index(string(b), "schema"); i < j {
		i = j + strings.Index(string(b)[j:], ">")
	}
	if err := os.WriteFile(xsd, []byte(string(b[:i+1])+`<xs:include xmlns:xs="http://www.w3.org/2001/XMLSchema" schemaLocation="extra.xsd"/>`+string(b[i+1:])), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "extra.xsd"), []byte(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"/>`), 0o644); err != nil {
		t.Fatal(err)
	}
	p["name"] = "P2"
	if c := pcall(t, h, "PUT", "/api/workspace", map[string]any{"projects": []any{p}}, nil); c != 200 {
		t.Fatal(c)
	}
	if files := folderFiles(t, dir); files["wsdl/extra.xsd"] == "" || !strings.Contains(files["wsdl/common.xsd"], "extra.xsd") {
		t.Errorf("%v", files)
	}
}

func TestBadHistoryIDDeletesNothing(t *testing.T) {
	s := testServer(t)
	for i := range 3 {
		if err := s.DB.AddHistory(store.Entry{RequestID: fmt.Sprint("r", i), RequestName: "R"}); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int { l, _ := s.DB.ListHistory(store.Query{Limit: 10}); return len(l) }
	for _, q := range []string{"id=abc", "id=0", "id=-1", "id=", "id=1x", "id=99999999999999999999", "request="} {
		if c, _ := call(t, s, http.MethodDelete, "/api/history?"+q, ""); c != 400 || count() != 3 {
			t.Fatalf("%s: %d, %d entries left", q, c, count())
		}
	}
	if c, _ := call(t, s, http.MethodGet, "/api/history?id=abc", ""); c != 400 {
		t.Errorf("GET: %d", c)
	}
	for _, step := range []struct {
		q    string
		left int
	}{{"?id=1", 2}, {"?request=r1", 1}, {"", 0}} {
		if c, _ := call(t, s, http.MethodDelete, "/api/history"+step.q, ""); c != 200 || count() != step.left {
			t.Fatalf("%q: %d, %d entries left", step.q, c, count())
		}
	}
}

// Monitors and the MCP server record requests too. They keep to what the settings say about the history.
func TestHistorySettingsApplyToEveryone(t *testing.T) {
	s := testServer(t)
	keep := func(settings string) {
		if c, b := call(t, s, http.MethodPut, "/api/workspace", `{"projects":[],"settings":`+settings+`}`); c != 200 {
			t.Fatal(b)
		}
	}
	count := func() int { l, _ := s.DB.ListHistory(store.Query{Limit: 200}); return len(l) }
	add := func(n int) {
		for range n {
			if err := s.DB.AddHistory(store.Entry{RequestID: "r"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	keep(`{"historyKeep":10}`)
	add(15)
	if n := count(); n != 10 {
		t.Errorf("%d entries, the setting says 10", n)
	}
	keep(`{"historyKeep":"30"}`)
	add(25)
	if n := count(); n != 30 {
		t.Errorf("%d entries, the setting says 30", n)
	}
	keep(`{"historyKeep":30,"history":false}`)
	if on, n := s.DB.HistorySettings(); on || n != 30 {
		t.Errorf("the history is off: %v %d", on, n)
	}
}

const emptyEnvelope = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Header/><s:Body/></s:Envelope>`
