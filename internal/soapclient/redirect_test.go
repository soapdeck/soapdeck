package soapclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// After a 301, 302 or 303, HTTP clients ask for the new address with GET and without the message. Its answer says nothing
// about the service, even if it is 200.
func TestRedirectThatDropsTheMessageIsAnError(t *testing.T) {
	var gets atomic.Int32
	mux := http.NewServeMux()
	for path, code := range map[string]int{"/301": 301, "/302": 302, "/303": 303, "/307": 307, "/308": 308} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/new/?session=secret", code)
		})
	}
	mux.HandleFunc("/new/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			gets.Add(1)
		}
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<ok method="` + r.Method + `"/>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, path := range []string{"/301", "/302", "/303"} {
		resp, err := Send(context.Background(), Request{Endpoint: srv.URL + path, Body: "<a/>"})
		if err == nil {
			t.Errorf("%s: shown as an answer: %d %s", path, resp.Status, resp.Body)
			continue
		}
		if !strings.Contains(err.Error(), "HTTP "+path[1:]) || !strings.Contains(err.Error(), srv.URL+"/new/") || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", path, err)
		}
	}
	if gets.Load() > 0 {
		t.Error("the new address was asked without the message")
	}
	for _, path := range []string{"/307", "/308"} {
		if resp, err := Send(context.Background(), Request{Endpoint: srv.URL + path, Body: "<a/>"}); err != nil || resp.Body != `<ok method="POST"/>` {
			t.Errorf("%s: %+v %v", path, resp, err)
		}
	}
	no := false
	if resp, err := Send(context.Background(), Request{Endpoint: srv.URL + "/302", Body: "<a/>", FollowRedirects: &no}); err != nil || resp.Status != 302 {
		t.Errorf("without following: %+v %v", resp, err)
	}
}
