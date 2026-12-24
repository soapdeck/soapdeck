package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/soapdeck/soapdeck/internal/projfile"
)

// Go stops reading options at the first word that is not one, so in "-assertions true -env Staging" the environment was
// dropped without a message and the load test ran against the active one (production, for one user).
func TestStrayWordsStopCommands(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	project := map[string]any{"id": "p", "name": "P", "source": srv.URL + "/wsdl",
		"requests": []any{map[string]any{"id": "r", "name": "Call", "endpoint": srv.URL, "soapVersion": "1.1",
			"body": `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`}},
		"suites": []any{map[string]any{"id": "s", "name": "Smoke", "cases": []any{map[string]any{"id": "c", "name": "C",
			"steps": []any{map[string]any{"id": "st", "name": "Call", "type": "request", "requestId": "r"}}}}}}}
	if err := projfile.WriteDir(dir, projfile.Build(project, nil)); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(t.TempDir(), "data")
	for name, c := range map[string]struct {
		run  func([]string) int
		args []string
		hint string
	}{
		"test, a word after an on/off option": {runTests, []string{"-project", dir, "-v", "true", "-suite", "Other"}, "-v=true"},
		"test, a value without its option":    {runTests, []string{"-project", dir, "Staging"}, `"Staging"`},
		"load": {runLoad, []string{"-project", dir, "-request", "Call", "-users", "1", "-requests", "1", "-assertions", "true", "-env", "Staging"},
			"-assertions=true"},
		"mock": {runMock, []string{"-project", dir, "-port", "0", "-q", "true", "-env", "Staging"}, "-q=true"},
		"mcp":  {runMCP, []string{"-data", data, "-allow-send", "true", "-allow-host", "*.staging.example.com"}, "-allow-send=true"},
	} {
		t.Run(name, func(t *testing.T) {
			hits.Store(0)
			code, msg := captureStderr(t, func() int { return c.run(c.args) })
			if code != 2 || hits.Load() != 0 {
				t.Errorf("exit code %d, %d calls sent", code, hits.Load())
			}
			if !strings.Contains(msg, c.hint) {
				t.Errorf("the message does not mention %s: %s", c.hint, msg)
			}
		})
	}
	if code := runTests([]string{"-project", dir, "-v=true"}); code != 0 {
		t.Errorf("-v=true: exit code %d", code)
	}
}

func captureStderr(t *testing.T, f func() int) (int, string) {
	t.Helper()
	real := os.Stderr
	defer func() { os.Stderr = real }()
	w, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	os.Stderr = w
	code := f()
	b, err := os.ReadFile(w.Name())
	if err != nil {
		t.Fatal(err)
	}
	return code, string(b)
}
