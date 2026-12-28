package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soapdeck/soapdeck/internal/projfile"
)

func TestMockRunsAllMockServicesOfAProject(t *testing.T) {
	src, err := filepath.Abs("../../testdata/calc.wsdl")
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	dir := t.TempDir()
	if err := projfile.WriteDir(dir, projfile.Build(map[string]any{"id": "p", "name": "Calc", "source": src, "requests": []any{}, "suites": []any{},
		"mock":  map[string]any{"name": "Main", "path": "/a", "port": port},
		"mocks": []any{map[string]any{"id": "m2", "name": "Backup", "path": "/b", "port": port}}}, nil)); err != nil {
		t.Fatal(err)
	}
	listening := func(n int, args ...string) string {
		t.Helper()
		c := command(append([]string{"mock", "-project", dir}, args...)...)
		out, err := c.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		stop := time.AfterFunc(20*time.Second, func() { _ = c.Process.Kill() })
		defer stop.Stop()
		var got []string
		for r := bufio.NewScanner(out); len(got) < n && r.Scan(); {
			if strings.Contains(r.Text(), "listening on") {
				got = append(got, r.Text())
			}
		}
		_ = c.Process.Kill()
		_, _ = io.Copy(io.Discard, out)
		_ = c.Wait()
		return strings.Join(got, "\n")
	}
	if s := listening(2); !strings.Contains(s, fmt.Sprintf(`"Main", listening on http://127.0.0.1:%d/a`, port)) || !strings.Contains(s, fmt.Sprintf(`"Backup", listening on http://127.0.0.1:%d/b`, port)) {
		t.Errorf("both: %s", s)
	}
	if s := listening(1, "-mock", "Backup", "-path", "/c", "-port", "0"); !strings.Contains(s, `"Backup", listening on`) || !strings.Contains(s, "/c ") {
		t.Errorf("one: %s", s)
	}
	for _, args := range [][]string{{"-port", "0"}, {"-path", "/x"}, {"-mock", "None"}} {
		if code := runMock(append([]string{"-project", dir}, args...)); code != 2 {
			t.Errorf("%v: exit code %d", args, code)
		}
	}
}
