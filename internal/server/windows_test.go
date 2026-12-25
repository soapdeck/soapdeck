package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// Two windows show the same workspace. A window that saves without having seen the other one's changes must not
// replace them.
func TestSaveOfAnOutdatedWindowIsRefused(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := s.Handler()
	call := func(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1"
		req.Header.Set("X-SoapDeck-Token", "tok")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	const revH = "X-SoapDeck-Rev"
	ws := func(name string) string {
		return `{"projects":[{"id":"p","name":"` + name + `","requests":[{"id":"r","name":"` + name + `","body":"x"}]}]}`
	}
	stored := func() string { return call("GET", "/api/workspace", "", nil).Body.String() }

	first := call("GET", "/api/workspace", "", nil).Header()
	if _, ok := first[http.CanonicalHeaderKey(revH)]; !ok {
		t.Fatal("the answer does not say which version it is")
	}
	start := first.Get(revH) // both windows
	if r := call("PUT", "/api/workspace", ws("A"), map[string]string{"If-Match": `"` + start + `"`, revH: "a1"}); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if r := call("PUT", "/api/workspace", ws("B"), map[string]string{"If-Match": `"` + start + `"`, revH: "b1"}); r.Code != 409 || !strings.Contains(stored(), `"A"`) {
		t.Fatalf("%d %s\nstored: %s", r.Code, r.Body, stored())
	}
	if rev := call("GET", "/api/hello?id=w", "", nil).Header().Get(revH); rev != "a1" {
		t.Errorf("the heartbeat says %q", rev)
	}
	// a page that closes while its last save is on the way names both versions
	if r := call("PUT", "/api/workspace", ws("A2"), map[string]string{"If-Match": `"` + start + `", "a1"`, revH: "a2"}); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if r := call("PUT", "/api/workspace", ws("B"), map[string]string{"If-Match": `"a2"`}); r.Code != 200 { // no name for the new version: SoapDeck picks one
		t.Fatal(r.Code, r.Body)
	}
	if r := call("PUT", "/api/workspace", ws("C"), map[string]string{"If-Match": `"a2"`}); r.Code != 409 {
		t.Fatal("the version did not change", r.Code)
	}
	if r := call("PUT", "/api/workspace", ws("C"), nil); r.Code != 200 { // a program that uses the API without versions
		t.Fatal(r.Code, r.Body)
	}

	// of many saves based on the same version, one wins
	rev := call("GET", "/api/workspace", "", nil).Header().Get(revH)
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if r := call("PUT", "/api/workspace", ws("D"), map[string]string{"If-Match": `"` + rev + `"`}); r.Code == 200 {
				won.Add(1)
			} else if r.Code != 409 {
				t.Error(r.Code, r.Body)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Errorf("%d saves of the same version were accepted", won.Load())
	}
}
