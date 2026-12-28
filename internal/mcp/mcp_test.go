package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/projfile"
	"github.com/soapdeck/soapdeck/internal/store"
)

// session drives the server like a client: one JSON-RPC message per line in, one per line out.
type session struct {
	t   *testing.T
	s   *Server
	ids int
}

func (c *session) rpc(method string, params any) map[string]any {
	c.t.Helper()
	c.ids++
	msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.ids, "method": method, "params": params})
	var out bytes.Buffer
	in := io.MultiReader(bytes.NewReader(msg), strings.NewReader("\n"))
	if err := c.s.Serve(context.Background(), in, &out); err != nil {
		c.t.Fatal(err)
	}
	var resp map[string]any
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		c.t.Fatalf("bad response %q: %v", out.String(), err)
	}
	if resp["id"].(float64) != float64(c.ids) {
		c.t.Fatalf("id mismatch: %v", resp)
	}
	return resp
}

// call runs a tool and returns its text and whether it reported an error.
func (c *session) call(name string, args map[string]any) (string, bool) {
	c.t.Helper()
	r := c.rpc("tools/call", map[string]any{"name": name, "arguments": args})
	if r["error"] != nil {
		c.t.Fatalf("%s: protocol error %v", name, r["error"])
	}
	res := r["result"].(map[string]any)
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	isErr, _ := res["isError"].(bool)
	return text, isErr
}

func fixture(t *testing.T) (dir string, soap *httptest.Server, got *[]string) {
	t.Helper()
	var seen []string
	soap = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Header.Get("Authorization")+" | "+string(b))
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprint(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><AddResponse xmlns="http://example.com/calc"><result>42</result></AddResponse></s:Body></s:Envelope>`)
	}))
	t.Cleanup(soap.Close)
	dir = t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	wsdlPath, _ := filepath.Abs("../../testdata/calc.wsdl")
	ws := map[string]any{
		"projects": []any{map[string]any{"id": "p1", "name": "Calc", "description": "Adds numbers. User demo, password: typed-by-hand", "source": wsdlPath, "profileId": "",
			"requests": []any{map[string]any{"id": "r1", "name": "Add", "description": "Uses hidden-value and top-secret for ${a}", "opKey": "CalcService/CalcSoap/Add", "endpoint": "${base}/calc", "soapVersion": "1.1",
				"action": "http://example.com/calc/Add", "body": "<s:Envelope xmlns:s=\"http://schemas.xmlsoap.org/soap/envelope/\"><s:Body><Add><a>${a}</a></Add></s:Body></s:Envelope>",
				"auth":       map[string]any{"type": "basic", "username": "u", "password": "top-secret"},
				"assertions": []any{map[string]any{"type": "xpath", "value": "//result = 42"}}}},
			"suites": []any{map[string]any{"id": "s1", "name": "Smoke", "cases": []any{map[string]any{"id": "c1", "name": "adds",
				"steps": []any{map[string]any{"id": "st1", "name": "Add", "type": "request", "requestId": "r1"}}}}}}}},
		"profiles":  []any{},
		"envs":      []any{map[string]any{"id": "e1", "name": "Local", "vars": map[string]any{"base": soap.URL, "a": "40", "apiKey": "hidden-value"}}},
		"activeEnv": "e1",
	}
	b, _ := json.Marshal(ws)
	if err := db.SaveWorkspace(b); err != nil {
		t.Fatal(err)
	}
	db.Close()
	return dir, soap, &seen
}

func TestReadOnlyServer(t *testing.T) {
	dir, _, seen := fixture(t)
	s, err := New(Config{DataDir: dir, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := &session{t: t, s: s}

	init := c.rpc("initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "1"}})
	res := init["result"].(map[string]any)
	if res["protocolVersion"] != "2025-03-26" || !strings.Contains(res["instructions"].(string), "turned off") {
		t.Fatalf("initialize: %v", res)
	}
	// notifications get no answer
	var out bytes.Buffer
	_ = s.Serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n"), &out)
	if out.Len() != 0 {
		t.Fatalf("answered a notification: %s", out.String())
	}

	tools := c.rpc("tools/list", nil)["result"].(map[string]any)["tools"].([]any)
	var names []string
	for _, x := range tools {
		names = append(names, x.(map[string]any)["name"].(string))
	}
	if strings.Contains(strings.Join(names, ","), "send") || len(names) != 10 {
		t.Fatalf("read-only tools: %v", names)
	}

	text, isErr := c.call("generate_code", map[string]any{"project": "Calc", "request": "Add", "lang": "python-requests"})
	if isErr || strings.Contains(text, "top-secret") || strings.Contains(text, "hidden-value") || !strings.Contains(text, "${a}") || !strings.Contains(text, "SOAP_PASSWORD") {
		t.Fatalf("generated code: %s", text)
	}
	text, isErr = c.call("list_projects", nil)
	if isErr || !strings.Contains(text, `"Calc"`) || !strings.Contains(text, `"apiKey"`) || strings.Contains(text, "hidden-value") {
		t.Fatalf("list_projects (variable names, never values): %s", text)
	}
	text, _ = c.call("list_operations", map[string]any{"project": "calc"})
	if !strings.Contains(text, `"CalcSoap12"`) || !strings.Contains(text, `"Add"`) {
		t.Fatalf("list_operations: %s", text)
	}
	text, _ = c.call("describe_operation", map[string]any{"project": "Calc", "operation": "Add", "port": "CalcSoap"})
	if !strings.Contains(text, "sampleRequest") || !strings.Contains(text, `"savedRequests": [`) || !strings.Contains(text, "http://example.com/calc/Add") {
		t.Fatalf("describe_operation: %s", text)
	}
	text, _ = c.call("get_request", map[string]any{"project": "Calc", "request": "Add"})
	if strings.Contains(text, "top-secret") || !strings.Contains(text, "HTTP basic auth") || !strings.Contains(text, "${a}") {
		t.Fatalf("get_request must hide secrets and keep variables: %s", text)
	}
	if r := c.rpc("tools/call", map[string]any{"name": "send_request", "arguments": map[string]any{"project": "Calc", "request": "Add"}}); r["error"] == nil {
		t.Fatal("a send tool is callable on a read-only server")
	}
	if len(*seen) != 0 {
		t.Fatal("read-only server sent a request")
	}
	if r := c.rpc("nope", nil); r["error"] == nil {
		t.Fatal("unknown method accepted")
	}
	if text, isErr = c.call("list_requests", map[string]any{"project": "Missing"}); !isErr || !strings.Contains(text, `"Calc"`) {
		t.Fatalf("unknown project should list the real ones: %s", text)
	}
}

func TestSendingServer(t *testing.T) {
	dir, soap, seen := fixture(t)
	s, err := New(Config{DataDir: dir, AllowSend: true, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := &session{t: t, s: s}

	text, isErr := c.call("send_request", map[string]any{"project": "Calc", "request": "Add", "vars": map[string]any{"a": "41"}})
	if isErr || !strings.Contains(text, `"status": 200`) || !strings.Contains(text, `"pass": true`) {
		t.Fatalf("send_request: %s", text)
	}
	if strings.Contains(text, "top-secret") {
		t.Fatal("secret in tool output")
	}
	if len(*seen) != 1 || !strings.Contains((*seen)[0], "<a>41</a>") || !strings.HasPrefix((*seen)[0], "Basic ") {
		t.Fatalf("server got: %v", *seen)
	}

	text, isErr = c.call("send_raw", map[string]any{"endpoint": soap.URL + "/x", "body": "<x/>", "soapAction": "urn:x"})
	if isErr || !strings.Contains(text, "42") {
		t.Fatalf("send_raw: %s", text)
	}

	text, isErr = c.call("run_suite", map[string]any{"project": "Calc", "suite": "Smoke"})
	if isErr || !strings.Contains(text, `"ok": true`) || !strings.Contains(text, `"passed": 1`) {
		t.Fatalf("run_suite: %s", text)
	}
	// a misspelled environment is an error, not a run against whatever the other variables name
	calls := len(*seen)
	if text, isErr = c.call("run_suite", map[string]any{"project": "Calc", "suite": "Smoke", "env": "Staging"}); !isErr || !strings.Contains(text, "Staging") || len(*seen) != calls {
		t.Fatalf("run_suite with an unknown environment: %s", text)
	}

	text, _ = c.call("search_history", map[string]any{"project": "Calc"})
	if !strings.Contains(text, "Add (via MCP)") {
		t.Fatalf("history: %s", text)
	}
	var hist []map[string]any
	_ = json.Unmarshal([]byte(text), &hist)
	text, _ = c.call("get_history_entry", map[string]any{"id": hist[0]["id"]})
	if !strings.Contains(text, "<a>41</a>") || strings.Contains(text, "top-secret") {
		t.Fatalf("history entry: %s", text)
	}

	// host allow-list
	s2, _ := New(Config{DataDir: dir, AllowSend: true, AllowHosts: []string{"*.example.com"}})
	defer s2.Close()
	c2 := &session{t: t, s: s2}
	if text, isErr = c2.call("send_raw", map[string]any{"endpoint": soap.URL, "body": "<x/>"}); !isErr || !strings.Contains(text, "not allowed") {
		t.Fatalf("allow-host: %s", text)
	}
	if text, isErr = c2.call("run_suite", map[string]any{"project": "Calc", "suite": "Smoke"}); !isErr {
		t.Fatalf("suite to a host outside the allow-list ran: %s", text)
	}
}

func TestScrubXML(t *testing.T) {
	in := `<wsse:Password Type="x">hunter2</wsse:Password><Password>${pass}</Password>`
	if got := scrubXML(in); got != `<wsse:Password Type="x">(hidden)</wsse:Password><Password>${pass}</Password>` {
		t.Fatal(got)
	}
}

// An imported project's WSDL address may ask for variables: no tool may load it before the user agrees in the app.
func TestUnreviewedSourceIsNotLoaded(t *testing.T) {
	const envelope = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`
	wsdlHits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/wsdl" {
			wsdlHits++
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprint(w, envelope)
	}))
	defer srv.Close()
	schema := []any{map[string]any{"type": "schema"}}
	project := func(review bool) map[string]any {
		p := map[string]any{"id": "p1", "name": "Imported", "source": srv.URL + "/wsdl?p=${apiKey}",
			"requests": []any{
				map[string]any{"id": "r1", "name": "Checked", "opKey": "a/b/c", "endpoint": srv.URL + "/ok", "soapVersion": "1.1", "body": envelope, "assertions": schema},
				map[string]any{"id": "r2", "name": "Validated", "opKey": "a/b/c", "endpoint": srv.URL + "/ok", "soapVersion": "1.1", "body": envelope, "validateBeforeSend": true}},
			"suites": []any{map[string]any{"id": "s1", "name": "Smoke", "cases": []any{map[string]any{"id": "c1", "name": "c", "steps": []any{
				map[string]any{"id": "a", "type": "request", "requestId": "r1"}, map[string]any{"id": "b", "type": "request", "requestId": "r2"}}}}}}}
		if review {
			p["sourceReview"] = true
		}
		return p
	}
	folder := t.TempDir()
	if err := projfile.WriteDir(folder, projfile.Build(project(false), nil)); err != nil {
		t.Fatal(err)
	}
	start := func(projects []any, folders ...string) *session {
		t.Helper()
		dir := t.TempDir()
		db, err := store.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(map[string]any{"projects": projects, "profiles": []any{}, "activeEnv": "e1",
			"envs": []any{map[string]any{"id": "e1", "name": "Local", "vars": map[string]any{"apiKey": "hidden-value"}}}})
		if err := db.SaveWorkspace(b); err != nil {
			t.Fatal(err)
		}
		db.Close()
		s, err := New(Config{DataDir: dir, Projects: folders, AllowSend: true, Version: "test"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return &session{t: t, s: s}
	}
	for name, c := range map[string]*session{
		"imported in the app": start([]any{project(true)}),
		"given with -project": start([]any{}, folder),
		"both":                start([]any{project(true)}, folder),
	} {
		for tool, args := range map[string]map[string]any{
			"list_operations":    {"project": "Imported"},
			"describe_operation": {"project": "Imported", "operation": "Add"},
			"send_request":       {"project": "Imported", "request": "Checked"},
			"run_suite":          {"project": "Imported", "suite": "Smoke"},
		} {
			if text, _ := c.call(tool, args); !strings.Contains(text, "review it first") {
				t.Errorf("%s, %s: %s", name, tool, text)
			}
		}
		if text, isErr := c.call("send_request", map[string]any{"project": "Imported", "request": "Validated"}); !isErr || !strings.Contains(text, "review it first") {
			t.Errorf("%s, validated send: %s", name, text)
		}
		if wsdlHits != 0 {
			t.Fatalf("%s: the address was requested %d times", name, wsdlHits)
		}
	}
	// approved in the app: the folder with the same address loads too
	start([]any{project(false)}, folder).call("list_operations", map[string]any{"project": "Imported"})
	if wsdlHits != 1 {
		t.Fatalf("approved address requested %d times", wsdlHits)
	}
}

func TestDescriptionsWithoutTheirSecrets(t *testing.T) {
	dir, _, _ := fixture(t)
	s, err := New(Config{DataDir: dir, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := &session{t: t, s: s}
	for tool, want := range map[string]string{"list_projects": "Adds numbers. User demo, password: (hidden)", "list_requests": "Uses ${apiKey} and (hidden) for ${a}", "get_request": "Uses ${apiKey} and (hidden) for ${a}"} {
		args := map[string]any{"project": "Calc", "request": "Add"}
		if tool == "list_projects" {
			args = nil
		} else if tool == "list_requests" {
			delete(args, "request")
		}
		if out, isErr := c.call(tool, args); isErr || !strings.Contains(out, want) || strings.Contains(out, "typed-by-hand") {
			t.Errorf("%s: %s", tool, out)
		}
	}
}
