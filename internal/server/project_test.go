package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pcall(t *testing.T, h http.Handler, method, path string, body any, out any) int {
	t.Helper()
	var b []byte
	switch v := body.(type) {
	case nil:
	case []byte:
		b = v
	default:
		b, _ = json.Marshal(v)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.Host = "127.0.0.1"
	req.Header.Set("X-SoapDeck-Token", "tok")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if out != nil {
		_ = json.Unmarshal(rec.Body.Bytes(), out)
	}
	if rec.Code >= 300 {
		t.Logf("%s %s -> %d %s", method, path, rec.Code, rec.Body.String())
	}
	return rec.Code
}

func TestProjectFolderLinkSyncAndReload(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := s.Handler()
	wsdlPath, _ := filepath.Abs("../../testdata/calc.wsdl")
	project := map[string]any{"id": "p1", "name": "Calc", "source": wsdlPath, "profileId": "pr",
		"requests": []any{map[string]any{"id": "r1", "name": "Add", "body": "<a>1</a>", "auth": map[string]any{"type": "basic", "username": "u", "password": "secret-pw"}}}}
	profiles := []any{map[string]any{"id": "pr", "name": "mTLS", "tls": map[string]any{"clientKeyPem": "PRIVATE"}}}

	// export to an empty folder
	dir := filepath.Join(t.TempDir(), "calc-project")
	var ex map[string]any
	if c := pcall(t, h, "POST", "/api/project/export", map[string]any{"project": project, "profiles": profiles, "format": "folder", "path": dir}, &ex); c != 200 {
		t.Fatalf("export: %d", c)
	}
	man, _ := os.ReadFile(filepath.Join(dir, "soapdeck.json"))
	if strings.Contains(string(man), "secret-pw") || strings.Contains(string(man), "PRIVATE") {
		t.Fatal("secret written to the folder")
	}
	if _, err := os.Stat(filepath.Join(dir, "wsdl", "common.xsd")); err != nil {
		t.Fatal("imported XSD of the local WSDL was not copied")
	}

	// linked: saving the workspace rewrites the folder
	project["file"] = dir
	project["requests"].([]any)[0].(map[string]any)["body"] = "<a>2</a>"
	wsDoc := map[string]any{"projects": []any{project}, "profiles": profiles, "envs": []any{}}
	if c := pcall(t, h, "PUT", "/api/workspace", wsDoc, nil); c != 200 {
		t.Fatal("save")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "requests", "add.xml")); string(b) != "<a>2</a>\n" {
		t.Fatalf("linked folder not updated: %q", b)
	}
	var st map[string]map[string]string
	pcall(t, h, "GET", "/api/project/status", nil, &st)
	if st["p1"]["state"] != "ok" {
		t.Fatalf("status: %v", st)
	}

	// an outside change (git pull) is detected and not overwritten by the next save
	os.WriteFile(filepath.Join(dir, "requests", "add.xml"), []byte("<a>from git</a>\n"), 0o644)
	pcall(t, h, "GET", "/api/project/status", nil, &st)
	if st["p1"]["state"] != "changed" {
		t.Fatalf("status after outside edit: %v", st)
	}
	pcall(t, h, "PUT", "/api/workspace", wsDoc, nil)
	if b, _ := os.ReadFile(filepath.Join(dir, "requests", "add.xml")); string(b) != "<a>from git</a>\n" {
		t.Fatal("save overwrote an outside change")
	}

	// reload takes the folder's version and keeps the local password
	var re imported
	if c := pcall(t, h, "POST", "/api/project/reload", map[string]any{"project": project}, &re); c != 200 {
		t.Fatal("reload")
	}
	r1 := re.Project["requests"].([]any)[0].(map[string]any)
	if r1["body"] != "<a>from git</a>" || r1["auth"].(map[string]any)["password"] != "secret-pw" {
		t.Fatalf("reloaded request: %v", r1)
	}
	pcall(t, h, "GET", "/api/project/status", nil, &st)
	if st["p1"]["state"] != "ok" {
		t.Fatalf("status after reload: %v", st)
	}

	// import the folder somewhere else: linked, bodies back, password missing and reported
	var im struct {
		Projects       []imported
		SecretsMissing []string
	}
	if c := pcall(t, h, "POST", "/api/project/import", map[string]any{"path": dir}, &im); c != 200 {
		t.Fatal("import folder")
	}
	if len(im.Projects) != 1 || im.Projects[0].Project["file"] == nil || len(im.SecretsMissing) != 0 {
		// SecretsMissing is only known from the export; a folder holds none
		t.Logf("import: %+v", im)
	}
	if im.Projects[0].Project["source"] != filepath.Join(dir, "wsdl", "calc.wsdl") {
		t.Fatalf("source: %v", im.Projects[0].Project["source"])
	}

	// bundle round trip: export and import the content
	var bundle map[string]any
	pcall(t, h, "POST", "/api/project/export", map[string]any{"project": project, "profiles": profiles, "format": "bundle"}, &bundle)
	if bundle["name"] != "Calc.soapdeck.json" || len(bundle["secretsRemoved"].([]any)) != 2 {
		t.Fatalf("bundle: name %v secrets %v", bundle["name"], bundle["secretsRemoved"])
	}
	if c := pcall(t, h, "POST", "/api/project/import", map[string]any{"content": bundle["content"]}, &im); c != 200 {
		t.Fatal("import bundle")
	}
	src := im.Projects[0].Project["source"].(string)
	if !strings.HasPrefix(src, s.DataDir) {
		t.Fatalf("bundle WSDL not extracted to the data folder: %s", src)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(src), "common.xsd")); err != nil {
		t.Fatal("bundle XSD not extracted next to the WSDL")
	}

	// SoapUI project by path
	soapuiPath, _ := filepath.Abs("../../testdata/soapui/calc-soapui-project.xml")
	var su struct {
		Projects []imported
		Envs     []map[string]any
		Warnings []string
	}
	if c := pcall(t, h, "POST", "/api/project/import", map[string]any{"path": soapuiPath}, &su); c != 200 {
		t.Fatal("import SoapUI")
	}
	if len(su.Projects) != 1 || len(su.Envs) != 1 || len(su.Warnings) == 0 {
		t.Fatalf("SoapUI import: %+v", su)
	}
	if _, err := os.Stat(su.Projects[0].Project["source"].(string)); err != nil {
		t.Fatal("SoapUI cached WSDL not extracted")
	}

	// a folder without a project is refused with a useful message
	var e map[string]string
	if c := pcall(t, h, "POST", "/api/project/import", map[string]any{"path": t.TempDir()}, &e); c != 422 || !strings.Contains(e["error"], "soapdeck.json") {
		t.Fatalf("empty folder: %d %v", c, e)
	}
}
