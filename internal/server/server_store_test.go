package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
