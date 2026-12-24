package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// The WSDL address of an imported project may use ${variables}: the mock command must not load it, and so send
// their values there, before the user has agreed in the app.
func TestMockDoesNotLoadUnreviewedSource(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.NotFound(w, r) // not a WSDL, so the command stops instead of serving a mock
	}))
	defer srv.Close()
	run := func(review bool) int {
		t.Helper()
		b, err := json.Marshal(map[string]any{"activeEnv": "e1",
			"envs": []any{map[string]any{"id": "e1", "name": "Local", "vars": map[string]any{"apiKey": "hidden-value"}}},
			"projects": []any{map[string]any{"id": "p1", "name": "Imported", "source": srv.URL + "/wsdl?p=${apiKey}",
				"sourceReview": review, "requests": []any{}, "suites": []any{}}}})
		if err != nil {
			t.Fatal(err)
		}
		ws := filepath.Join(t.TempDir(), "workspace.json")
		if err := os.WriteFile(ws, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return runMock([]string{"-workspace", ws, "-port", "0"})
	}
	if code := run(true); code != 2 || hits.Load() != 0 {
		t.Fatalf("not approved: exit code %d, address requested %d times", code, hits.Load())
	}
	if code := run(false); code != 1 || hits.Load() == 0 { // approved: the address is requested
		t.Fatalf("approved: exit code %d, address requested %d times", code, hits.Load())
	}
}
