package mcp

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soapdeck/soapdeck/internal/projfile"
)

// Ctrl+C cancels the context while the server waits for the next message on its input.
func TestServeStopsWhileWaiting(t *testing.T) {
	s, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	in, w := io.Pipe()
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, in, &bytes.Buffer{}) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("still waiting")
	}
}

// A WSDL that changed is read again without a restart.
func TestAgentSeesAChangedWSDL(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"calc.wsdl", "common.xsd"} {
		b, err := os.ReadFile("../../testdata/" + n)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	src := filepath.Join(dir, "calc.wsdl")
	proj := t.TempDir()
	if err := projfile.WriteDir(proj, projfile.Build(map[string]any{"id": "p", "name": "Calc", "source": src, "requests": []any{}, "suites": []any{}}, nil)); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Projects: []string{proj}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := &session{t: t, s: s}
	for _, call := range []struct {
		tool string
		args map[string]any
	}{{"list_operations", map[string]any{"project": "Calc"}}, {"load_wsdl", map[string]any{"source": src}}} {
		if text, isErr := c.call(call.tool, call.args); isErr || strings.Contains(text, "NewService") {
			t.Fatalf("%s: %s", call.tool, text)
		}
	}
	b, _ := os.ReadFile(src)
	if err := os.WriteFile(src, bytes.ReplaceAll(b, []byte(`service name="CalcService"`), []byte(`service name="NewServiceName"`)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, call := range []struct {
		tool string
		args map[string]any
	}{{"list_operations", map[string]any{"project": "Calc"}}, {"load_wsdl", map[string]any{"source": src}}} {
		if text, isErr := c.call(call.tool, call.args); isErr || !strings.Contains(text, "NewServiceName") {
			t.Errorf("%s still shows the old WSDL: %s", call.tool, text)
		}
	}
}
