package server

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestMockAnswersWithTheProjectsWSDL(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	defer s.Mocks.StopAll()
	src := filepath.ToSlash(filepath.Join(copyCalc(t), "${name}.wsdl"))
	for _, review := range []bool{false, true} {
		b, _ := json.Marshal(map[string]any{"activeEnv": "e", "envs": []any{map[string]any{"id": "e", "vars": map[string]any{"name": "calc"}}},
			"projects": []any{map[string]any{"id": "p", "name": "P", "source": src, "sourceReview": review, "requests": []any{}}}})
		if err := s.DB.SaveWorkspace(b); err != nil {
			t.Fatal(err)
		}
		s.Mocks.StopAll()
		_, raw := call(t, s, "POST", "/api/mock/start", `{"id":"p","path":"/calc","routes":[]}`)
		var st struct{ URL string }
		if err := json.Unmarshal([]byte(raw), &st); err != nil || st.URL == "" {
			t.Fatal(raw)
		}
		r, err := http.Get(st.URL + "?wsdl")
		if err != nil {
			t.Fatal(err)
		}
		text, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if ok := r.StatusCode == 200 && strings.Contains(string(text), `location="`+st.URL+`"`); ok == review {
			t.Errorf("review %v: %d %.200s", review, r.StatusCode, text)
		}
	}
}
