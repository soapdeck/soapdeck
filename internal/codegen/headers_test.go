package codegen

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

// SoapDeck sends header values as UTF-8. The generated code does so too, or says that it cannot.
func TestLettersInHeaders(t *testing.T) {
	const city, action = "Zürich – Łódź", "urn:Grüße"
	got := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got <- r.Header.Clone() }))
	defer srv.Close()
	req := func(headers map[string]string, action string) soapclient.Request {
		return soapclient.Request{Endpoint: srv.URL + "/s", Action: action, SOAPVersion: "1.1", Body: env, Headers: headers}
	}
	for lang, c := range map[string]struct {
		file string
		run  []string
	}{
		"curl":            {"r.sh", []string{"bash"}},
		"python-requests": {"r.py", []string{"python3"}},
		"node":            {"r.mjs", []string{"node"}},
		"go":              {"r.go", []string{"go", "run"}},
	} {
		t.Run(lang, func(t *testing.T) {
			if lang == "curl" && runtime.GOOS == "windows" {
				t.Skip("bash on Windows can be WSL, which has another localhost")
			}
			exe, err := exec.LookPath(c.run[0])
			if err != nil || lang == "python-requests" && exec.Command(exe, "-c", "import requests").Run() != nil {
				t.Skip("needs " + c.run[0])
			}
			out, err := Generate(Input{Request: req(map[string]string{"X-City": city}, action), Lang: lang})
			if err != nil {
				t.Fatal(err)
			}
			f := filepath.Join(t.TempDir(), c.file)
			if err := os.WriteFile(f, []byte(out.Code), 0o644); err != nil {
				t.Fatal(err)
			}
			msg, err := exec.Command(exe, append(c.run[1:], f)...).CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s\n%s", err, msg, out.Code)
			}
			if h := <-got; h.Get("X-City") != city || h.Get("SOAPAction") != `"`+action+`"` {
				t.Errorf("sent %q and %q", h.Get("X-City"), h.Get("SOAPAction"))
			}
		})
	}
	for _, lang := range []string{"java", "csharp", "powershell"} {
		for name, r := range map[string]soapclient.Request{"X-City": req(map[string]string{"X-City": city}, "urn:a"), "SOAPAction": req(nil, action), "": req(map[string]string{"X-City": "Bern"}, "urn:a")} {
			out, err := Generate(Input{Request: r, Lang: lang})
			if err != nil {
				t.Fatal(err)
			}
			if notes := strings.Join(out.Notes, "\n"); name == "" && notes != "" || !strings.Contains(notes, name) {
				t.Errorf("%s, %q: notes %q", lang, name, notes)
			}
		}
	}
	out, err := Generate(Input{Request: req(map[string]string{"X-City": city}, action), Lang: "python-zeep", WSDL: "calc.wsdl", Service: "S", Port: "P", Operation: "Add"})
	if err != nil || !strings.Contains(out.Code, `.encode("utf-8")`) {
		t.Errorf("zeep: %v\n%s", err, out.Code)
	}
}
