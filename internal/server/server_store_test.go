package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func call(t *testing.T, s *Server, method, url, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("X-SoapDeck-Token", "tok")
	req.Host = "127.0.0.1"
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestWorkspaceAndHistoryLiveInTheDatabase(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, "tok")
	if err != nil {
		t.Fatal(err)
	}
	ws := `{"projects":[{"id":"p","name":"P","requests":[{"id":"r","name":"R","body":"<x/>"}]}]}`
	if c, b := call(t, s, http.MethodPut, "/api/workspace", ws); c != 200 {
		t.Fatalf("PUT: %d %s", c, b)
	}
	// a send to an unreachable port still records an error entry for the request
	send := `{"request":{"endpoint":"http://127.0.0.1:1/x","soapVersion":"1.1","body":"<x/>"},"meta":{"projectId":"p","requestId":"r","name":"R"}}`
	if c, _ := call(t, s, http.MethodPost, "/api/send", send); c != 502 {
		t.Fatalf("send to a closed port: %d", c)
	}
	_, out := call(t, s, http.MethodGet, "/api/history?request=r", "")
	var list []map[string]any
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list) != 1 || list[0]["requestName"] != "R" || list[0]["error"] == "" {
		t.Fatalf("history: %v %s", err, out)
	}
	s.Close()

	// reopen: everything is still there
	s2, err := New(dir, "tok")
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	_, got := call(t, s2, http.MethodGet, "/api/workspace", "")
	if !strings.Contains(got, `"body":"\u003cx/\u003e"`) && !strings.Contains(got, `"body":"<x/>"`) {
		t.Fatalf("saved request lost after reopening: %s", got)
	}
	_, out = call(t, s2, http.MethodGet, "/api/history", "")
	if !strings.Contains(out, `"requestId":"r"`) {
		t.Fatalf("history lost after reopening: %s", out)
	}
	if c, _ := call(t, s2, http.MethodDelete, "/api/history", ""); c != 200 {
		t.Fatal("clear history")
	}
	_, out = call(t, s2, http.MethodGet, "/api/history", "")
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("history not cleared: %s", out)
	}
}

// Secrets that cannot be decrypted are only deleted when the user asks for it.
func TestUnreadableSecretsStayUntilForgotten(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, "tok")
	if err != nil {
		t.Fatal(err)
	}
	if c, b := call(t, s, http.MethodPut, "/api/workspace", `{"projects":[],"envs":[{"id":"e","name":"E","vars":{"password":"hunter2"}}]}`); c != 200 {
		t.Fatalf("PUT: %d %s", c, b)
	}
	s.Close()
	if err := os.Remove(filepath.Join(dir, "secret.key")); err != nil {
		t.Fatal(err)
	}
	if s, err = New(dir, "tok"); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, want := range []int{1, 1, 0} {
		method := http.MethodGet
		if want == 0 {
			method = http.MethodDelete
		}
		var got struct {
			Backend string
			Lost    int
		}
		c, b := call(t, s, method, "/api/secrets", "")
		if err := json.Unmarshal([]byte(b), &got); err != nil || c != 200 || got.Lost != want || got.Backend != "file" {
			t.Fatalf("%s: %d %s, want %d lost", method, c, b, want)
		}
		_, ws := call(t, s, http.MethodGet, "/api/workspace", "")
		if !strings.Contains(ws, `"password":""`) {
			t.Fatalf("workspace: %s", ws)
		}
		if c, b := call(t, s, http.MethodPut, "/api/workspace", ws); c != 200 {
			t.Fatalf("PUT: %d %s", c, b)
		}
	}
	if c, _ := call(t, s, http.MethodPost, "/api/secrets", "{}"); c != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", c)
	}
}
