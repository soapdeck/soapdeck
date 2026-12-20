package server

// End-to-end UI test: runs the real web UI in a headless Chromium-family browser (Chrome, Edge, Chromium)
// against a fake SOAP service. A test-only script (testdata/e2e.js) is injected into the page; it drives the
// UI the way a user would and posts its results back. Skipped when no browser is installed, with -short,
// or with SOAPDECK_E2E=0. SOAPDECK_BROWSER picks a specific browser binary.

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
	"testing"
	"time"

	"github.com/soapdeck/soapdeck/internal/desktop"
)

const okEnv = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><AddResponse xmlns="http://example.com/calc"><result>42</result><ua>%s</ua><env>%s</env></AddResponse></s:Body></s:Envelope>`

const wsaFault = `<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:a="http://www.w3.org/2005/08/addressing"><s:Body><s:Fault><s:Code><s:Value>s:Sender</s:Value><s:Subcode><s:Value>a:ActionMismatch</s:Value></s:Subcode></s:Code><s:Reason><s:Text xml:lang="en-US">The SOAP action specified on the message, '', does not match the HTTP SOAP Action, 'urn:x'.</s:Text></s:Reason></s:Fault></s:Body></s:Envelope>`

// fakeSOAP answers by path: /ok echoes the User-Agent and X-Env headers, /slow waits, /wsa faults unless a
// WS-Addressing Action header is present, /html returns an IIS-style 403 page, /long and /big return large bodies.
func fakeSOAP() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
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

type e2eResult struct {
	Pass    []string                     `json:"pass"`
	Fail    []struct{ Name, Err string } `json:"fail"`
	Console []string                     `json:"console"`
}

func TestE2EUserInterface(t *testing.T) {
	if testing.Short() || os.Getenv("SOAPDECK_E2E") == "0" {
		t.Skip("end-to-end UI test disabled")
	}
	br, ok := desktop.Find()
	if !ok {
		t.Skip("no Chromium-family browser installed")
	}
	script, err := os.ReadFile("testdata/e2e.js")
	if err != nil {
		t.Fatal(err)
	}
	wsdl, _ := filepath.Abs("../../testdata/calc.wsdl")
	soapuiProject, _ := filepath.Abs("../../testdata/soapui/calc-soapui-project.xml")

	soap := fakeSOAP()
	defer soap.Close()
	s, err := New(t.TempDir(), "e2e-token")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	results := make(chan e2eResult, 1)
	app := s.Handler()
	cfg, _ := json.Marshal(map[string]string{"soap": soap.URL, "wsdl": filepath.ToSlash(wsdl), "soapui": filepath.ToSlash(soapuiProject)})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/e2e.js":
			w.Header().Set("Content-Type", "text/javascript")
			w.Write(script)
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
			page := strings.Replace(rec.Body.String(), "</body>", "<script>window.E2E = "+string(cfg)+"</script><script src=\"/e2e.js\"></script></body>", 1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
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
		"--user-data-dir=" + profile, "--window-size=1366,900", "http://" + ln.Addr().String() + "/"}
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
