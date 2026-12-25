package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// After "Reload WSDL", messages are checked against the new schema, not the one SoapDeck read first.
func TestReloadWSDLAlsoReloadsTheSchemaCheck(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := s.Handler()
	soap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<a/>") }))
	defer soap.Close()
	dir := t.TempDir()
	for _, f := range []string{"calc.wsdl", "common.xsd"} {
		b, _ := os.ReadFile("../../testdata/" + f)
		os.WriteFile(filepath.Join(dir, f), b, 0o600)
	}
	file := filepath.Join(dir, "calc.wsdl")
	send := func() int {
		return pcall(t, h, "POST", "/api/send", map[string]any{"validateBeforeSend": true, "source": file, "opKey": "CalcService/CalcSoap/Add", "request": map[string]any{"endpoint": soap.URL, "soapVersion": "1.1",
			"body": `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:c="http://example.com/calc"><s:Body><c:Add trace="true"><c:a>1.5</c:a><c:b>2</c:b><c:mode>FAST</c:mode><c:tags>x</c:tags><c:who><id>7</id><name>Ann</name><born>1990-01-02</born></c:who></c:Add></s:Body></s:Envelope>`}}, nil)
	}
	if c := send(); c != 422 {
		t.Fatal("1.5 is no xs:int, but it was sent:", c)
	}
	b, _ := os.ReadFile(file)
	os.WriteFile(file, []byte(strings.Replace(string(b), `name="a" type="xs:int"`, `name="a" type="xs:decimal"`, 1)), 0o600)
	if c := pcall(t, h, "POST", "/api/wsdl", map[string]any{"source": file}, nil); c != 200 {
		t.Fatal(c)
	}
	if c := send(); c != 200 {
		t.Fatal("still checked against the old schema:", c)
	}
}
