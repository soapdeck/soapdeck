package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/codegen"
)

func TestTemplateLifecycle(t *testing.T) {
	dir := t.TempDir()
	open := func() *Server {
		s, err := New(dir, "tok")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	defer func() { s.Close() }()
	check := func(method, path, body string, status int) string {
		t.Helper()
		c, b := call(t, s, method, "/api/codegen"+path, body)
		if c != status {
			t.Fatalf("%s %s: %d %s", method, path, c, b)
		}
		return b
	}
	const req = `"request":{"endpoint":"https://${host}/calc"},"vars":{"host":"example.org"},"variables":{"region":"eu"}`
	const draft = `{"name":"Test","template":"{{upper .Variables.region}} {{.Endpoint}}","extension":"txt","enabled":true}`
	check("POST", "/templates", `{"name":"invalid","template":"{{","extension":"txt"}`, 400)
	check("POST", "/preview", `{`+req+`,"draft":`+draft+`}`, 200)
	if got := check("GET", "/templates", "", 200); strings.TrimSpace(got) != "[]" {
		t.Fatalf("preview persisted: %s", got)
	}
	var saved codegen.Template
	if err := json.Unmarshal([]byte(check("POST", "/templates", draft, 200)), &saved); err != nil {
		t.Fatal(err)
	}
	check("POST", "/templates", draft, 400)
	s.Close()
	s = open()
	if saved.ID == "" || !strings.Contains(check("GET", "/languages", "", 200), saved.ID) {
		t.Fatal("custom language missing after restart")
	}
	body := `{` + req + `,"lang":"` + saved.ID + `"}`
	if out := check("POST", "", body, 200); !strings.Contains(out, "EU https://example.org/calc") {
		t.Fatal(out)
	}
	saved.Enabled = false
	b, _ := json.Marshal(saved)
	check("POST", "/templates", string(b), 200)
	check("POST", "", body, 400)
	check("DELETE", "/templates?id="+saved.ID, "", 200)
	if got := check("GET", "/templates", "", 200); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
}
