package soapclient

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The Host header names a site on the server of the endpoint. It must not decide which server a proxy sends the message to.
func TestHostHeaderDoesNotChooseTheServer(t *testing.T) {
	var asked []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		asked = append(asked, r.RequestURI)
		switch auth := r.Header.Get("Authorization"); {
		case strings.HasPrefix(r.URL.Path, "/moved"):
			http.Redirect(w, r, "/new?b=2", http.StatusTemporaryRedirect)
		case strings.HasPrefix(r.URL.Path, "/digest") && auth == "":
			w.Header().Set("WWW-Authenticate", `Digest realm="r", nonce="n", qop="auth"`)
			w.WriteHeader(401)
		case strings.HasPrefix(r.URL.Path, "/digest") && !strings.Contains(auth, `uri="/digest?a=1"`):
			w.WriteHeader(403)
		default:
			fmt.Fprint(w, "<a/>")
		}
	}))
	defer proxy.Close()
	for path, want := range map[string]string{"/x%20y?a=1": "/x%20y?a=1", "/moved": "/moved /new?b=2", "/digest?a=1": "/digest?a=1 /digest?a=1", "": "/"} {
		asked = nil
		r := Request{Endpoint: "http://good.example" + path, Body: plainEnvelope, Proxy: proxy.URL, Headers: map[string]string{"host": "evil.example"}, TimeoutSec: 5}
		if strings.HasPrefix(path, "/digest") {
			r.Auth = Auth{Type: "digest", Username: "u", Password: "p"}
		}
		resp, err := Send(context.Background(), r)
		if err != nil || resp.Status != 200 {
			t.Fatalf("%s: %v %v", path, resp, err)
		}
		if got := strings.ReplaceAll(strings.Join(asked, " "), "http://good.example", ""); got != want {
			t.Errorf("%s: the proxy was asked for %q", path, asked)
		}
	}
}

func TestTargetsNameTheHostHeader(t *testing.T) {
	for host, want := range map[string]string{"b.example": "http://b.example", "b.example:81": "http://b.example:81", "a@b": "", "b/x": "", "b.example\\.a": "", "b#a": "", "": ""} {
		got := Request{Endpoint: "http://a.example/x", Headers: map[string]string{"X": "1", " hOST": host}}.Targets()
		if len(got) != 2 || got[0] != "http://a.example/x" || got[1] != want {
			t.Errorf("%q: %q", host, got)
		}
	}
	if got := (Request{Endpoint: "http://a.example/x"}).Targets(); len(got) != 1 {
		t.Errorf("without one: %q", got)
	}
}

func TestEmptyReplyThatNamesACompression(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", r.Header.Get("X-Coding"))
		w.WriteHeader(202)
	}))
	defer srv.Close()
	for _, coding := range []string{"br", "zstd", "gzip", "deflate"} {
		r, err := Send(context.Background(), Request{Endpoint: srv.URL, Body: plainEnvelope, Headers: map[string]string{"Accept-Encoding": "gzip, br", "X-Coding": coding}})
		if err != nil || r.Status != 202 || r.Body != "" {
			t.Errorf("%s: %+v %v", coding, r, err)
		}
	}
}

func TestClientsAreSharedWhereTheyCanBe(t *testing.T) {
	c := &Clients{}
	defer c.Close()
	get := func(a Auth, timeout int) *http.Transport {
		x, err := c.For(Request{Endpoint: "http://a.example", Auth: a, TimeoutSec: timeout})
		if err != nil {
			t.Fatal(err)
		}
		return x.Transport.(*http.Transport)
	}
	if get(Auth{Type: "basic", Username: "a"}, 5) != get(Auth{Type: "basic", Username: "b"}, 5) || get(Auth{}, 5) != get(Auth{Type: "digest", Username: "a"}, 5) {
		t.Error("another user name opened other connections")
	}
	ntlm := get(Auth{Type: "ntlm", Username: "a", Password: "right"}, 5)
	if ntlm != get(Auth{Type: "ntlm", Username: "a", Password: "right"}, 5) || ntlm == get(Auth{Type: "ntlm", Username: "a", Password: "wrong"}, 5) || ntlm == get(Auth{}, 5) {
		t.Error("NTLM: a connection belongs to one login")
	}
	for i := range 500 {
		get(Auth{}, 10+i)
	}
	if n := len(c.made); n > 100 {
		t.Errorf("%d clients kept", n)
	}
}
