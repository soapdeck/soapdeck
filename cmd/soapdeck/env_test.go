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

// An environment that does not exist must stop the command. Ignoring it ran the tests against whatever server
// the project's own variables name. Project folders carry no environments, so there -env never exists.
func TestUnknownEnvironmentStopsCommands(t *testing.T) {
	var hits atomic.Int32
	var body atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		b := new(strings.Builder)
		_ = r.Write(b)
		body.Store(b.String())
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`))
	}))
	defer srv.Close()
	project := map[string]any{"id": "p", "name": "P", "source": srv.URL + "/wsdl",
		"requests": []any{map[string]any{"id": "r", "name": "Call", "endpoint": srv.URL, "soapVersion": "1.1",
			"body":     `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Header/><s:Body/></s:Envelope>`,
			"security": map[string]any{"usernameToken": true, "username": "ci", "password": "${password}", "passwordType": "text"}}},
		"suites": []any{map[string]any{"id": "s", "name": "Smoke", "cases": []any{map[string]any{"id": "c", "name": "C",
			"steps": []any{map[string]any{"id": "st", "name": "Call", "type": "request", "requestId": "r"}}}}}}}
	dir := t.TempDir()
	if err := projfile.WriteDir(dir, projfile.Build(project, nil)); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(t.TempDir(), "workspace.json")
	if err := os.WriteFile(ws, []byte(`{"activeEnv":"e1","envs":[{"id":"e1","name":"Local","vars":{}}],"profiles":[],"projects":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func(...string) int{
		"test": func(a ...string) int { return runTests(append([]string{"-project", dir}, a...)) },
		"load": func(a ...string) int {
			return runLoad(append([]string{"-project", dir, "-request", "Call", "-users", "1", "-requests", "1"}, a...))
		},
		"mock": func(a ...string) int { return runMock(append([]string{"-project", dir, "-port", "0"}, a...)) },
	} {
		hits.Store(0)
		if code := run("-env", "Staging"); code != 2 || hits.Load() != 0 {
			t.Errorf("%s -env Staging: exit code %d, %d calls sent", name, code, hits.Load())
		}
	}
	// without -env the project still runs, and -var fills in the password placeholder kept in the folder
	if code := runTests([]string{"-project", dir, "-var", "password=from-ci"}); code != 0 {
		t.Errorf("test without -env: exit code %d", code)
	}
	if s, _ := body.Load().(string); !strings.Contains(s, ">from-ci<") {
		t.Errorf("the password was not filled in:\n%s", s)
	}
}
