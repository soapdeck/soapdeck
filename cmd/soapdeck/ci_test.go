package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/soapdeck/soapdeck/internal/projfile"
)

// TestMain lets a test run the real command in a process of its own, to send it signals and read what it prints.
func TestMain(m *testing.M) {
	if os.Getenv("SOAPDECK_TEST_AS_COMMAND") != "" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func command(args ...string) *exec.Cmd {
	c := exec.Command(os.Args[0], args...)
	c.Env = append(os.Environ(), "SOAPDECK_TEST_AS_COMMAND=1")
	return c
}

const emptyEnvelope = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Header/><s:Body/></s:Envelope>`

// A CI system stops a job with SIGTERM: the teardown script and the reports matter then too, and it is not a pass.
func TestStoppedJobStillReports(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no SIGTERM")
	}
	asked := make(chan struct{}, 10)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	dir := t.TempDir()
	project := map[string]any{"id": "p", "name": "P",
		"requests": []any{map[string]any{"id": "r", "name": "Call", "endpoint": srv.URL, "soapVersion": "1.1", "body": emptyEnvelope}},
		"suites": []any{map[string]any{"id": "s", "name": "Smoke", "cases": []any{map[string]any{"id": "c", "name": "C", "teardownScript": "log('cleaned up')",
			"steps": []any{map[string]any{"id": "st", "name": "Call", "type": "request", "requestId": "r"}}}}}}}
	if err := projfile.WriteDir(dir, projfile.Build(project, nil)); err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(t.TempDir(), "report.xml")
	c := command("test", "-project", dir, "-junit", report)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-asked:
	case <-time.After(20 * time.Second):
		_ = c.Process.Kill()
		t.Fatal("the request was not sent")
	}
	_ = c.Process.Signal(syscall.SIGTERM)
	_ = c.Wait()
	if code := c.ProcessState.ExitCode(); code != 1 {
		t.Errorf("exit code %d", code)
	}
	if !strings.Contains(out.String(), "cleaned up") {
		t.Errorf("the teardown script did not run:\n%s", out.String())
	}
	if b, err := os.ReadFile(report); err != nil || !strings.Contains(string(b), "<testsuite") {
		t.Errorf("no report: %s %v", b, err)
	}
}

// Stopped between two cases, all steps so far passed, but the suite did not.
func TestStoppedBetweenCasesIsNotAPass(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no SIGTERM")
	}
	project := map[string]any{"id": "p", "name": "P", "requests": []any{},
		"suites": []any{map[string]any{"id": "s", "name": "Smoke", "cases": []any{
			map[string]any{"id": "a", "name": "A", "steps": []any{map[string]any{"id": "x", "type": "delay", "delayMs": 1}}, "teardownScript": "log('ready'); const end = Date.now() + 1500; while (Date.now() < end) {}"},
			map[string]any{"id": "b", "name": "B", "steps": []any{map[string]any{"id": "y", "type": "delay", "delayMs": 1}}}}}}}
	dir := t.TempDir()
	if err := projfile.WriteDir(dir, projfile.Build(project, nil)); err != nil {
		t.Fatal(err)
	}
	c := command("test", "-project", dir)
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	var all bytes.Buffer
	b := make([]byte, 4096)
	for !strings.Contains(all.String(), "Delay 1 ms") {
		n, err := out.Read(b)
		all.Write(b[:n])
		if err != nil {
			break
		}
	}
	time.Sleep(200 * time.Millisecond) // the teardown script of the first case is running
	_ = c.Process.Signal(syscall.SIGTERM)
	rest, _ := io.ReadAll(out)
	all.Write(rest)
	_ = c.Wait()
	if code := c.ProcessState.ExitCode(); code != 1 || strings.Contains(all.String(), "▸ B") {
		t.Errorf("exit code %d:\n%s", code, all.String())
	}
}

// Names in a project come from someone else. Printed as they are, they could move the cursor and rewrite the results,
// or set the window title and the clipboard of the terminal.
func TestNamesCannotControlTheTerminal(t *testing.T) {
	evil := "\x1b[2J\x1b]52;c;aGk=\x07" + "Ca\u009b1Alc\u202E\r"
	project := map[string]any{"id": "p", "name": evil, "requests": []any{},
		"suites": []any{map[string]any{"id": "s", "name": evil, "cases": []any{map[string]any{"id": "c", "name": evil,
			"steps": []any{map[string]any{"id": "x", "name": evil, "type": "script", "script": "log(" + string(mustJSON(evil)) + ")"}}}}}}}
	dir := t.TempDir()
	if err := projfile.WriteDir(dir, projfile.Build(project, nil)); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"test", "-project", dir}, {"test", "-project", dir, "-suite", "none"}, {"load", "-project", dir, "-suite", "s", "-case", "c", "-requests", "1"}, {"load", "-project", dir}, {"mock", "-project", dir}} {
		b, _ := command(args...).CombinedOutput()
		if len(b) == 0 || strings.ContainsAny(string(b), "\x1b\x07\r\u009b\u202E") {
			t.Errorf("%v printed %q", args, b)
		}
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// A .soapdeck.json file holds the WSDL too. The commands must find it there.
func TestCommandsReadTheWSDLOfASingleFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><wrong/></s:Body></s:Envelope>`))
	}))
	defer srv.Close()
	src, err := filepath.Abs("../../testdata/calc.wsdl")
	if err != nil {
		t.Fatal(err)
	}
	m := projfile.Build(map[string]any{"id": "p", "name": "Calc", "source": src,
		"requests": []any{map[string]any{"id": "r", "name": "Add", "endpoint": srv.URL, "soapVersion": "1.1", "body": emptyEnvelope, "opKey": "CalcService/CalcSoap/Add",
			"assertions": []any{map[string]any{"type": "schema"}}}},
		"suites": []any{map[string]any{"id": "s", "name": "Smoke", "cases": []any{map[string]any{"id": "c", "name": "C",
			"steps": []any{map[string]any{"id": "st", "name": "Call", "type": "request", "requestId": "r"}}}}}}}, nil)
	if w := m.EmbedLocalWSDL([]string{src, filepath.Join(filepath.Dir(src), "common.xsd")}); len(w) != 0 || len(m.Files) != 2 {
		t.Fatalf("%v %v", w, m.Files)
	}
	file := filepath.Join(t.TempDir(), "calc.soapdeck.json")
	if err := os.WriteFile(file, m.Bundle(), 0o600); err != nil {
		t.Fatal(err)
	}
	b, _ := command("test", "-project", file).CombinedOutput()
	if strings.Contains(string(b), "could not load") || !strings.Contains(string(b), "wrong") {
		t.Errorf("the schema check: %s", b)
	}
	c := command("mock", "-project", file, "-port", "0")
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	c.Stderr = &stderr
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	line := make([]byte, 400)
	n, _ := out.Read(line)
	_ = c.Process.Kill()
	_ = c.Wait()
	if !strings.Contains(string(line[:n]), "listening on") {
		t.Errorf("mock: %s %s", line[:n], stderr.String())
	}
}
