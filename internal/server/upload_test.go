package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/wsdl"
)

func postUpload(t *testing.T, s *Server, files map[string][]byte) (int, map[string]any) {
	t.Helper()
	var fs []uploadFile
	for n, b := range files {
		fs = append(fs, uploadFile{Name: n, Base64: base64.StdEncoding.EncodeToString(b)})
	}
	body, _ := json.Marshal(map[string]any{"files": fs})
	r := httptest.NewRequest("POST", "http://127.0.0.1/api/upload", bytes.NewReader(body))
	r.Header.Set("X-SoapDeck-Token", s.Token)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestUploadKeepsLayoutSoImportsResolve(t *testing.T) {
	s, _ := New(t.TempDir(), "tok")
	t.Cleanup(func() { s.Close() })
	w, _ := os.ReadFile("../../testdata/calc.wsdl")
	x, _ := os.ReadFile("../../testdata/common.xsd")
	code, out := postUpload(t, s, map[string][]byte{"proj/calc.wsdl": w, "proj/common.xsd": x})
	if code != 200 {
		t.Fatalf("status %d %v", code, out)
	}
	p := out["paths"].(map[string]any)["proj/calc.wsdl"].(string)
	if !strings.HasPrefix(p, filepath.Join(s.DataDir, "wsdl")) {
		t.Errorf("stored outside the data dir: %s", p)
	}
	d, err := wsdl.Load(p, nil)
	if err != nil || len(d.Services) == 0 || len(d.Documents) < 2 {
		t.Fatalf("loading the uploaded WSDL (with its XSD import): %v %+v", err, d)
	}
}

func TestUploadRejectsUnsafeNames(t *testing.T) {
	s, _ := New(t.TempDir(), "tok")
	t.Cleanup(func() { s.Close() })
	for _, bad := range []string{"../evil.wsdl", "a/../../evil.wsdl", `..\evil.wsdl`, "C:/x.wsdl", ""} {
		if code, _ := postUpload(t, s, map[string][]byte{bad: []byte("<x/>")}); code != 400 {
			t.Errorf("%q: status %d, want 400", bad, code)
		}
	}
	if _, err := os.Stat(filepath.Join(s.DataDir, "evil.wsdl")); err == nil {
		t.Error("file escaped the upload directory")
	}
	entries, _ := os.ReadDir(filepath.Join(s.DataDir, "wsdl"))
	if len(entries) != 0 {
		t.Errorf("rejected uploads must not leave directories behind: %v", entries)
	}
	if rel, err := cleanRel(`sub\dir//a.xsd`); err != nil || rel != "sub/dir/a.xsd" {
		t.Errorf("cleanRel: %q %v", rel, err)
	}
	// token required
	r := httptest.NewRequest("POST", "http://127.0.0.1/api/upload", strings.NewReader(`{"files":[]}`))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != 401 {
		t.Errorf("no token: %d", w.Code)
	}
}
