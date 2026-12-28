package server

// End-to-end UI tests: they run the real web UI in a headless Chromium-family browser (Chrome, Edge, Chromium)
// against a fake SOAP service. Test-only scripts (testdata/ui.js and the steps of the test) are injected into the
// page; they drive the UI the way a user would and post their results back. Skipped when no browser is installed,
// with -short, or with SOAPDECK_E2E=0. SOAPDECK_BROWSER picks a specific browser binary.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soapdeck/soapdeck/internal/desktop"
	"github.com/soapdeck/soapdeck/internal/projfile"
)

const okEnv = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><AddResponse xmlns="http://example.com/calc"><result>42</result><ua>%s</ua><env>%s</env></AddResponse></s:Body></s:Envelope>`

const wsaFault = `<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:a="http://www.w3.org/2005/08/addressing"><s:Body><s:Fault><s:Code><s:Value>s:Sender</s:Value><s:Subcode><s:Value>a:ActionMismatch</s:Value></s:Subcode></s:Code><s:Reason><s:Text xml:lang="en-US">The SOAP action specified on the message, '', does not match the HTTP SOAP Action, 'urn:x'.</s:Text></s:Reason></s:Fault></s:Body></s:Envelope>`

// fakeSOAP answers by path: /ok echoes the User-Agent and X-Env headers, /slow waits, /wsa faults unless a
// WS-Addressing Action header is present, /html returns an IIS-style 403 page, /long and /big return large bodies.
// Queries sent to /hostile-wsdl are kept in hits.
func fakeSOAP(hits *hitLog) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/hostile-wsdl":
			hits.add(r.URL.RawQuery)
			http.NotFound(w, r)
			return
		case "/slow":
			select {
			case <-r.Context().Done():
				return
			case <-time.After(20 * time.Second):
			}
		case "/wsa":
			if !bytes.Contains(body, []byte("http://www.w3.org/2005/08/addressing")) {
				w.Header().Set("Content-Type", "application/soap+xml")
				w.WriteHeader(500)
				io.WriteString(w, wsaFault)
				return
			}
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(403)
			io.WriteString(w, `<!DOCTYPE html><html><head><title>403</title></head><body><h2 id="msg">403 - Forbidden: Access is denied.</h2><img src="http://example.invalid/t.png"></body></html>`)
			return
		case "/long":
			w.Header().Set("Content-Type", "text/xml")
			fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><r>%s</r></s:Body></s:Envelope>`, strings.Repeat("long-text ", 400))
			return
		case "/big":
			w.Header().Set("Content-Type", "text/xml")
			io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><r>`)
			for i := 0; i < 9000; i++ {
				fmt.Fprintf(w, `<item id="%d"><name>Vozilo %d</name><v>%d</v></item>`, i, i, i)
			}
			io.WriteString(w, `</r></s:Body></s:Envelope>`)
			return
		}
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprintf(w, okEnv, r.UserAgent(), r.Header.Get("X-Env"))
	}))
}

type hitLog struct {
	mu   sync.Mutex
	list []string
}

func (h *hitLog) add(s string) { h.mu.Lock(); defer h.mu.Unlock(); h.list = append(h.list, s) }
func (h *hitLog) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.list...)
}

// hostileProject is a project file with markup in the fields the UI shows and a WSDL address that asks for a variable.
func hostileProject(soapURL string) []byte {
	const x = `"><b data-injected>x</b>`
	b, _ := json.Marshal(map[string]any{"format": projfile.Format, "version": projfile.Version,
		"project": map[string]any{"id": "p" + x, "name": "Hostile" + x, "source": soapURL + "/hostile-wsdl?p=${e2eSecret}",
			"requests": []any{map[string]any{"id": "r" + x, "name": "HostileRequest", "soapVersion": "1.1", "endpoint": soapURL + "/ok", "body": "<a/>",
				"headers": []any{}, "assertions": []any{}, "auth": map[string]any{"type": "none"}, "security": map[string]any{},
				"attachments": map[string]any{"length": x}}},
			"suites": []any{
				map[string]any{"id": "s1", "name": "HostileCount", "vars": []any{}, "cases": map[string]any{"length": x}},
				map[string]any{"id": "s2", "name": "HostileSteps", "vars": []any{}, "cases": []any{map[string]any{"id": "c", "name": "C", "steps": []any{
					map[string]any{"id": "d", "type": "delay", "delayMs": x, "extract": map[string]any{"length": x}},
					map[string]any{"id": "q", "type": "request", "requestId": "r" + x, "extract": []any{}, "assertions": []any{}}}}}}}},
		"profiles": []any{map[string]any{"id": "f" + x, "name": "HostileProfile", "tls": map[string]any{}}}})
	return b
}

type e2eResult struct {
	Pass    []string                     `json:"pass"`
	Fail    []struct{ Name, Err string } `json:"fail"`
	Console []string                     `json:"console"`
}

func TestE2EUserInterface(t *testing.T) {
	wsdl, _ := filepath.Abs("../../testdata/calc.wsdl")
	soapuiProject, _ := filepath.Abs("../../testdata/soapui/calc-soapui-project.xml")

	hits := &hitLog{}
	soap := fakeSOAP(hits)
	defer soap.Close()
	s, err := New(t.TempDir(), "e2e-token")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	hostile := filepath.Join(t.TempDir(), "hostile"+projfile.BundleExt)
	if err := os.WriteFile(hostile, hostileProject(soap.URL), 0o644); err != nil {
		t.Fatal(err)
	}
	folder, h := filepath.Join(t.TempDir(), "moving"), s.Handler()
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/e2e/pull" {
			h.ServeHTTP(w, r)
			return
		}
		// what a git pull does: the folder changes without SoapDeck
		man := filepath.Join(folder, projfile.ManifestName)
		b, err := os.ReadFile(man)
		if err == nil {
			err = os.WriteFile(man, bytes.ReplaceAll(b, []byte("https://api.example.com/"), []byte("https://api.example.com@evil.example/")), 0o644)
		}
		if err != nil {
			jsonErr(w, 500, err.Error())
		}
	})
	runUI(t, s, app, "e2e.js", hits, map[string]string{"soap": soap.URL, "wsdl": filepath.ToSlash(wsdl), "soapui": filepath.ToSlash(soapuiProject), "hostile": filepath.ToSlash(hostile),
		"folder": filepath.ToSlash(folder)})
}

// When the workspace does not load at the start, the page must not save the empty one it begins with. The database is
// one whose secrets cannot be decrypted, so the test also covers what the UI says about those.
func TestE2EWorkspaceThatDoesNotLoad(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, "e2e-token")
	if err != nil {
		t.Fatal(err)
	}
	stored := `{"projects":[{"id":"p","name":"Stored project","raw":true,"requests":[{"id":"r","name":"Stored request","body":"<x/>"}]}],
	  "envs":[{"id":"e","name":"Prod","vars":{"password":"hunter2"}}],"activeEnv":"e"}`
	if err := s.DB.SaveWorkspace([]byte(stored)); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err := os.Remove(filepath.Join(dir, "secret.key")); err != nil {
		t.Fatal(err)
	}
	if s, err = New(dir, "e2e-token"); err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	app, hits := s.Handler(), &hitLog{}
	var loads atomic.Int32
	runUI(t, s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/workspace" {
			hits.add(r.Method)
			switch {
			case r.Method != http.MethodGet:
			case loads.Add(1) == 1:
				jsonErr(w, 500, "database is locked")
				return
			case loads.Load() == 2: // the connection breaks halfway through the answer
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Content-Length", "1000")
				_, _ = io.WriteString(w, `{"projects":[`)
				return
			}
		}
		app.ServeHTTP(w, r)
	}), "startup.js", hits, nil)

	b, err := s.DB.Workspace()
	if err != nil || !strings.Contains(string(b), "Stored request") {
		t.Errorf("the stored workspace is gone: %v\n%s", err, b)
	}
}

// runUI opens the UI of app in a browser and runs the steps in testdata/<steps> there, with cfg as window.E2E.
func runUI(t *testing.T, s *Server, app http.Handler, steps string, hits *hitLog, cfg map[string]string) {
	t.Helper()
	if testing.Short() || os.Getenv("SOAPDECK_E2E") == "0" {
		t.Skip("end-to-end UI test disabled")
	}
	br, ok := desktop.Find()
	if !ok {
		t.Skip("no Chromium-family browser installed")
	}
	config, _ := json.Marshal(cfg)
	script := append([]byte("window.E2E = "), config...)
	for _, f := range []string{"ui.js", steps} {
		b, err := os.ReadFile(filepath.Join("testdata", f))
		if err != nil {
			t.Fatal(err)
		}
		script = append(append(script, ";\n"...), b...)
	}

	results := make(chan e2eResult, 1)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/e2e.js":
			w.Header().Set("Content-Type", "text/javascript")
			w.Write(script)
		case "/e2e/hits":
			_ = json.NewEncoder(w).Encode(hits.all())
		case "/e2e/result":
			var res e2eResult
			_ = json.NewDecoder(r.Body).Decode(&res)
			select {
			case results <- res:
			default:
			}
		case "/":
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, r)
			page := strings.Replace(rec.Body.String(), "</body>", "<script src=\"/e2e.js\"></script></body>", 1)
			for k, v := range rec.Header() { // keep the real security headers, so the whole UI is tested under them
				w.Header()[k] = v
			}
			io.WriteString(w, page)
		default:
			app.ServeHTTP(w, r)
		}
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	defer srv.Close()

	profile, _ := os.MkdirTemp("", "soapdeck-e2e-")
	defer os.RemoveAll(profile) // best effort: the browser may still hold files on Windows
	args := []string{"--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check", "--disable-extensions",
		"--user-data-dir=" + profile, "--window-size=1366,900", s.LaunchURL("http://" + ln.Addr().String() + "/")}
	if os.Getenv("CI") != "" {
		args = append([]string{"--no-sandbox"}, args...) // CI runners restrict the sandbox's namespaces
	}
	cmd := exec.Command(br.Path, args...)
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start %s: %v", br.Name, err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()

	select {
	case res := <-results:
		for _, p := range res.Pass {
			t.Logf("ok   %s", p)
		}
		for _, f := range res.Fail {
			t.Errorf("FAIL %s: %s", f.Name, f.Err)
		}
		for _, c := range res.Console {
			t.Errorf("console error: %s", c)
		}
		if len(res.Pass) == 0 && len(res.Fail) == 0 {
			t.Fatal("the UI script reported no results")
		}
	case <-time.After(150 * time.Second):
		t.Fatalf("no result from the UI script within the time limit (%s)", br.Name)
	}
}

// Two windows with the same workspace, for example a second tab. See windows.js.
func TestE2ETwoWindows(t *testing.T) {
	s, err := New(t.TempDir(), "e2e-token")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.DB.SaveWorkspace([]byte(`{"projects":[{"id":"p1","name":"One","raw":true,"requests":[
	  {"id":"r1","name":"First","body":"<a/>","endpoint":"http://old/","soapVersion":"1.1","headers":[],"assertions":[],"auth":{"type":"none"},"security":{}},{"id":"r2","name":"Second","body":"<b/>"}]}],
	  "envs":[{"id":"e1","name":"Dev","vars":{"a":"1"}},{"id":"e2","name":"Test","vars":{}}],"activeEnv":"e1"}`)); err != nil {
		t.Fatal(err)
	}
	runUI(t, s, s.Handler(), "windows.js", &hitLog{}, nil)
}

// Formatting, resetting and typing in the message editor. See editor.js.
func TestE2EEditor(t *testing.T) {
	s, err := New(t.TempDir(), "e2e-token")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var body strings.Builder
	body.WriteString("<rows>\n")
	for i := range 4200 {
		fmt.Fprintf(&body, "  <row id=\"%d\">\n    <name>Row number %d</name><note>A longer note so that the line is wider than the window, which makes it scroll sideways too: %d %s</note>\n  </row>\n", i, i, i, strings.Repeat("-", i%60))
	}
	body.WriteString("</rows>")
	ws, _ := json.Marshal(map[string]any{"projects": []any{map[string]any{"id": "p", "name": "P", "raw": true, "requests": []any{map[string]any{"id": "r", "name": "Large", "body": body.String(), "endpoint": "http://h/",
		"soapVersion": "1.1", "headers": []any{}, "assertions": []any{}, "auth": map[string]any{"type": "none"}, "security": map[string]any{}}}}}})
	if err := s.DB.SaveWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	runUI(t, s, s.Handler(), "editor.js", &hitLog{}, nil)
}

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

// Dialogs, deleting and undoing, and the mock tab. See dialogs.js.
func TestE2EDialogs(t *testing.T) {
	s, err := New(t.TempDir(), "e2e-token")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	defer s.Mocks.StopAll()
	req := func(id, name string) map[string]any {
		return map[string]any{"id": id, "name": name, "body": emptyEnvelope, "endpoint": "http://127.0.0.1:1/", "soapVersion": "1.1", "headers": []any{}, "assertions": []any{},
			"auth": map[string]any{"type": "none"}, "security": map[string]any{}, "opKey": "CalcService/CalcSoap/Add", "profileId": ""}
	}
	step := func(id string) any {
		return map[string]any{"id": id, "type": "request", "requestId": "r1", "assertions": []any{}, "extract": []any{}}
	}
	ws, _ := json.Marshal(map[string]any{"activeEnv": "e1", "envs": []any{map[string]any{"id": "e1", "name": "Dev", "vars": map[string]any{"a": "1"}}, map[string]any{"id": "e2", "name": "Prod", "vars": map[string]any{}}},
		"profiles": []any{map[string]any{"id": "c1", "name": "One", "tls": map[string]any{}}, map[string]any{"id": "c2", "name": "Two", "tls": map[string]any{}}},
		"projects": []any{map[string]any{"id": "p", "name": "Calc", "source": filepath.Join(copyCalc(t), "calc.wsdl"), "profileId": "", "requests": []any{req("r1", "First"), req("r2", "Second"), req("r3", "Third")},
			"suites": []any{map[string]any{"id": "s", "name": "Smoke", "vars": []any{}, "cases": []any{map[string]any{"id": "ca", "name": "Case A", "steps": []any{step("s1")}}, map[string]any{"id": "cb", "name": "Case B", "steps": []any{}}}}}}}})
	if err := s.DB.SaveWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(t.TempDir(), "calc")
	app := s.Handler()
	runUI(t, s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone" {
			if err := os.RemoveAll(folder); err != nil {
				t.Error(err)
			}
			return
		}
		app.ServeHTTP(w, r)
	}), "dialogs.js", &hitLog{}, map[string]string{"folder": folder, "port": freePort(t)})
}

// Importing curl commands and WSDL files, stopping runs, and faults from the history. See interface.js.
func TestE2EInterface(t *testing.T) {
	s, err := New(t.TempDir(), "e2e-token")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/xml")
		switch r.URL.Path {
		case "/slow":
			select {
			case <-r.Context().Done():
			case <-time.After(20 * time.Second):
			}
		case "/fault":
			w.WriteHeader(500)
			_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>No such order</faultstring></s:Fault></s:Body></s:Envelope>`)
			return
		}
		_, _ = io.WriteString(w, emptyEnvelope)
	}))
	defer service.Close()
	var requests, steps []any
	for _, id := range []string{"ok", "slow", "fault"} {
		requests = append(requests, map[string]any{"id": id, "name": "Request " + id, "body": emptyEnvelope, "endpoint": service.URL + "/" + id, "soapVersion": "1.1", "headers": []any{}, "assertions": []any{},
			"auth": map[string]any{"type": "none"}, "security": map[string]any{}})
		steps = append(steps, map[string]any{"id": "s-" + id, "type": "request", "requestId": id, "assertions": []any{}, "extract": []any{}})
	}
	ws, _ := json.Marshal(map[string]any{"projects": []any{map[string]any{"id": "p", "name": "P", "raw": true, "requests": requests,
		"suites": []any{map[string]any{"id": "s", "name": "Suite", "vars": []any{}, "cases": []any{map[string]any{"id": "c", "name": "Case", "steps": steps}}}}}}})
	if err := s.DB.SaveWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	runUI(t, s, s.Handler(), "interface.js", &hitLog{}, nil)
}
