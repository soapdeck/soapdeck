package wsdl

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"golang.org/x/text/encoding/unicode"
)

func TestOfflineImports(t *testing.T) {
	root, err := os.ReadFile("../../testdata/calc.wsdl")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/calc" {
			w.Write([]byte(strings.Replace(string(root), "common.xsd", "schemas/person?xsd=1", 1)))
			return
		}
		xsd, _ := os.ReadFile("../../testdata/common.xsd") // in another encoding
		xsd, _ = unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes(xsd)
		w.Write(xsd)
	}))
	path, err := Snapshot(context.Background(), srv.URL+"/calc", t.TempDir(), srv.Client())
	srv.Close()
	if err != nil {
		t.Fatal(err)
	}
	d, err := Load(path, nil)
	if err != nil || len(d.Documents) != 2 || len(d.Warnings) > 0 {
		t.Fatalf("offline: %v %+v", err, d)
	}
}
