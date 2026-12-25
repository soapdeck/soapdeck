package projfile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

func sample(t *testing.T) (map[string]any, []map[string]any) {
	t.Helper()
	var p map[string]any
	var prof []map[string]any
	if err := json.Unmarshal([]byte(`{"id":"p1","name":"Calc","source":"https://h/svc?wsdl","profileId":"pr1","loadError":"x","file":"C:/somewhere",
	  "requests":[
	    {"id":"r1","name":"Add","opKey":"S/P/Add","body":"<soap:Envelope>\n  <a>1</a>\n</soap:Envelope>","auth":{"type":"basic","username":"u","password":"hunter2"},
	     "headers":[{"k":"Authorization","v":"Bearer abc.def"},{"k":"X-Env","v":"test"},{"k":"X-API-Key","v":"${apiKey}"}]},
	    {"id":"r2","name":"Add","body":"<x/>","security":{"usernameToken":true,"username":"u","password":"pw","signKeyPem":"-----BEGIN-----"}}],
	  "suites":[{"id":"s1","name":"Smoke","cases":[]}],
	  "mock":{"port":8088,"ops":{}}}`), &p); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`[{"id":"pr1","name":"mTLS","tls":{"clientCertFile":"c.pem","clientKeyPem":"KEY","clientKeyPassword":"kp"}},{"id":"other","name":"Unused"}]`), &prof); err != nil {
		t.Fatal(err)
	}
	return p, prof
}

func TestFolderRoundTripLeavesSecretsOut(t *testing.T) {
	p, prof := sample(t)
	m := Build(p, prof)
	if p["requests"].([]any)[0].(map[string]any)["auth"].(map[string]any)["password"] != "hunter2" {
		t.Fatal("Build modified its input")
	}
	dir := t.TempDir()
	if err := WriteDir(dir, m); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, ManifestName))
	for _, secret := range []string{"hunter2", `"pw"`, "BEGIN", "KEY", `"kp"`, "loadError", "somewhere", "Unused", "abc.def"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("manifest contains %s:\n%s", secret, raw)
		}
	}
	if !strings.Contains(string(raw), "${apiKey}") || !strings.Contains(string(raw), `"test"`) {
		t.Error("variables and ordinary headers must stay")
	}
	if len(m.SecretsRemoved) != 6 {
		t.Errorf("secrets removed: %v", m.SecretsRemoved)
	}
	body, err := os.ReadFile(filepath.Join(dir, "requests", "add.xml"))
	if err != nil || !strings.Contains(string(body), "\n  <a>1</a>\n") {
		t.Fatalf("body file: %q %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "requests", "add-2.xml")); err != nil {
		t.Fatal("duplicate names need distinct files")
	}

	back, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	reqs := back.Project["requests"].([]any)
	if reqs[0].(map[string]any)["body"] != "<soap:Envelope>\n  <a>1</a>\n</soap:Envelope>" || reqs[1].(map[string]any)["body"] != "<x/>" {
		t.Fatalf("bodies after read: %v", reqs)
	}
	if back.Project["source"] != "https://h/svc?wsdl" || len(back.Profiles) != 1 {
		t.Fatalf("source/profiles: %v %v", back.Project["source"], back.Profiles)
	}

	// local secrets come back on reload
	RestoreSecrets(back.Project, p)
	if reqs[0].(map[string]any)["auth"].(map[string]any)["password"] != "hunter2" {
		t.Fatal("RestoreSecrets did not restore the request password")
	}
	if h := reqs[0].(map[string]any)["headers"].([]any)[0].(map[string]any); h["v"] != "Bearer abc.def" {
		t.Fatalf("RestoreSecrets did not restore the Authorization header: %v", h)
	}

	// unchanged write keeps the hash; an outside edit changes it; renamed requests drop their old file
	h := Hash(dir)
	_ = WriteDir(dir, m)
	if Hash(dir) != h {
		t.Fatal("rewriting the same project changed the folder")
	}
	reqs0 := m.Project["requests"].([]any)
	reqs0[1].(map[string]any)["name"] = "Subtract"
	_ = WriteDir(dir, m)
	if _, err := os.Stat(filepath.Join(dir, "requests", "add-2.xml")); err == nil {
		t.Fatal("stale request file was not removed")
	}
	if Hash(dir) == h {
		t.Fatal("hash did not change")
	}
}

func TestBundleEmbedsLocalWSDL(t *testing.T) {
	src, _ := filepath.Abs("../../testdata/calc.wsdl")
	p := map[string]any{"id": "p", "name": "Calc", "source": src, "requests": []any{}}
	m := Build(p, nil)
	if w := m.EmbedLocalWSDL(nil); len(w) != 0 {
		t.Fatal(w)
	}
	if m.Project["source"] != "wsdl/calc.wsdl" || !strings.Contains(m.Files["wsdl/calc.wsdl"], "definitions") {
		t.Fatalf("embed: %v", m.Project["source"])
	}
	b, err := Parse(m.Bundle())
	if err != nil || b.Files["wsdl/calc.wsdl"] == "" {
		t.Fatalf("bundle parse: %v", err)
	}
	// a copy is JSON text, so a file in another encoding is converted and says so
	b1252, _ := charmap.Windows1252.NewEncoder().Bytes([]byte(`<?xml version="1.0" encoding="windows-1252"?><definitions name="Größe"/>`))
	old := filepath.Join(t.TempDir(), "old.wsdl")
	os.WriteFile(old, b1252, 0o600)
	mo := Build(map[string]any{"id": "o", "name": "Old", "source": old, "requests": []any{}}, nil)
	if w := mo.EmbedLocalWSDL(nil); len(w) != 0 || mo.Files["wsdl/old.wsdl"] != `<?xml version="1.0" encoding="UTF-8"?><definitions name="Größe"/>` {
		t.Fatalf("embed windows-1252: %v %q", w, mo.Files["wsdl/old.wsdl"])
	}
	// a folder gets real files and resolves the source to them
	dir := t.TempDir()
	if err := WriteDir(dir, m); err != nil {
		t.Fatal(err)
	}
	back, _ := Read(dir)
	if back.Project["source"] != filepath.Join(dir, "wsdl", "calc.wsdl") {
		t.Fatalf("source after read: %v", back.Project["source"])
	}
	if _, err := Parse([]byte(`{"format":"other"}`)); err == nil {
		t.Fatal("foreign JSON accepted")
	}
	ws, err := WorkspaceJSON(dir)
	if err != nil || !strings.Contains(string(ws), `"projects":[{`) {
		t.Fatalf("workspace json: %s %v", ws, err)
	}
}

func TestFolderKeepsScriptsAsFiles(t *testing.T) {
	project := map[string]any{"id": "p", "name": "Billing", "requests": []any{}, "suites": []any{map[string]any{"name": "Smoke", "cases": []any{
		map[string]any{"name": "Create order", "setupScript": "vars.n = 1", "teardownScript": "log('done')", "steps": []any{
			map[string]any{"type": "script", "name": "Check total", "script": "assert.equal(previous.xpath('//Total'), '10')"},
			map[string]any{"type": "script", "name": "Check total", "script": "log(2)"},
			map[string]any{"type": "delay", "delayMs": 5},
		}},
	}}}}
	dir := t.TempDir()
	if err := WriteDir(dir, Build(project, nil)); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]string{
		"scripts/smoke-create-order-setup.js":         "vars.n = 1\n",
		"scripts/smoke-create-order-teardown.js":      "log('done')\n",
		"scripts/smoke-create-order-check-total.js":   "assert.equal(previous.xpath('//Total'), '10')\n",
		"scripts/smoke-create-order-check-total-2.js": "log(2)\n",
	} {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil || string(b) != want {
			t.Errorf("%s: %q %v", f, b, err)
		}
	}
	manifest, _ := os.ReadFile(filepath.Join(dir, ManifestName))
	if strings.Contains(string(manifest), "assert.equal") || !strings.Contains(string(manifest), `"scriptFile"`) {
		t.Errorf("script code should live in scripts/, not in the manifest:\n%s", manifest)
	}
	before := Hash(dir)
	_ = os.WriteFile(filepath.Join(dir, "scripts", "smoke-create-order-setup.js"), []byte("vars.n = 2\n"), 0o644)
	if Hash(dir) == before {
		t.Error("editing a script file should change the folder hash")
	}
	m, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := m.Project["suites"].([]any)[0].(map[string]any)["cases"].([]any)[0].(map[string]any)
	steps := c["steps"].([]any)
	if c["setupScript"] != "vars.n = 2" || c["teardownScript"] != "log('done')" || steps[0].(map[string]any)["script"] != "assert.equal(previous.xpath('//Total'), '10')" || steps[1].(map[string]any)["script"] != "log(2)" {
		t.Fatalf("read back: %v", c)
	}
	if _, ok := c["setupScriptFile"]; ok {
		t.Error("file references should be replaced by the code on read")
	}
	// removing a script step removes its file
	c["steps"] = steps[2:]
	if err := WriteDir(dir, m); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "scripts", "smoke-create-order-check-total.js")); !os.IsNotExist(err) {
		t.Error("stale script file was not removed")
	}
}
