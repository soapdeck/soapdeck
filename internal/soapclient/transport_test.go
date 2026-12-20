package soapclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTransportOverrides(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), "caf\xe9") || r.Header.Get("SOAPAction") != "" || !strings.Contains(r.Header.Get("Content-Type"), "iso-8859-1") {
			t.Errorf("wire: %q %+v", b, r.Header)
		}
		w.Header().Set("Content-Type", "text/xml; charset=iso-8859-1")
		w.Write(b)
	}))
	defer srv.Close()
	resp, err := Send(context.Background(), Request{Endpoint: srv.URL, Action: "test", Body: "<x>café</x>", Transport: RequestOptions{Encoding: "iso-8859-1", SkipAction: true}})
	if err != nil || !strings.Contains(resp.Body, "café") {
		t.Fatal(resp, err)
	}
}
