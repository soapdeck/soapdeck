package mcp

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/soapdeck/soapdeck/internal/store"
)

// Text an agent has read can steer it, so no tool may hand it a stored value: not in results, not in errors, and not
// piece by piece through a search.

// stored holds the values of the workspace below that an agent must never see.
var stored = map[string]string{
	"basic password":        "b4sic&pass",
	"username token":        "ut<pass>word1",
	"typed header":          "typed-header-t0ken",
	"subscription key":      "0123456789abcdef",
	"default header":        "d3fault-header",
	"password variable":     `v4r"pass\word`,
	"other variable":        "Kennwort des Kunden",
	"old name for a key":    "geslo-9f3k",
	"password in a URL":     "ur1pass",
	"suite variable":        "su1te-secret",
	"password of the proxy": "pr0xypass",
}

func workspaceWithSecrets(t *testing.T, soapURL string) string {
	t.Helper()
	const env = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Op><key>${apiKey}</key><c>${customer}</c><g>${geslo}</g></Op></s:Body></s:Envelope>`
	step := func(id string) map[string]any {
		return map[string]any{"id": "st" + id, "type": "request", "requestId": id, "assertions": []any{
			map[string]any{"type": "contains", "value": "no ${apiKey} here"}, map[string]any{"type": "xpath", "value": "//nosuch = ${customer}"}}}
	}
	u := strings.Replace(soapURL, "http://", "http://svc:"+stored["password in a URL"]+"@", 1)
	ws := map[string]any{
		"projects": []any{map[string]any{"id": "p1", "name": "Shop", "source": u + "/wsdl?key=${apiKey}", "profileId": "f1",
			"requests": []any{
				map[string]any{"id": "echo", "name": "Echo", "endpoint": soapURL + "/echo?k=${apiKey}", "soapVersion": "1.1", "body": env,
					"auth": map[string]any{"type": "basic", "username": "svc", "password": stored["basic password"]},
					"headers": []any{map[string]any{"k": "X-Auth-Token", "v": stored["typed header"]}, map[string]any{"k": "Ocp-Apim-Subscription-Key", "v": stored["subscription key"]},
						map[string]any{"k": "X-Client-Secret", "v": "${apiKey}"}, map[string]any{"k": "Authentication", "v": "Bearer ${apiKey}"}, map[string]any{"k": "X-Env", "v": "test"}},
					"assertions": []any{map[string]any{"type": "contains", "value": "no ${apiKey} here"}, map[string]any{"type": "contains", "value": stored["typed header"] + "?"}}},
				map[string]any{"id": "down", "name": "Down", "endpoint": "http://127.0.0.1:1/${apiKey}?c=${customer}", "soapVersion": "1.1", "body": env,
					"security": map[string]any{"usernameToken": true, "username": "u", "password": stored["username token"], "passwordType": "text"}},
				map[string]any{"id": "url", "name": "In the URL", "endpoint": u + "/echo", "soapVersion": "1.1", "body": env}},
			"suites": []any{map[string]any{"id": "s1", "name": "Smoke", "vars": []any{map[string]any{"k": "dbPassword", "v": stored["suite variable"]}},
				"cases": []any{map[string]any{"id": "c1", "name": "all", "continueOnFail": true, "steps": []any{step("echo"), step("down"), step("url")}}}}}}},
		"profiles": []any{map[string]any{"id": "f1", "name": "Direct", "proxy": "none"}, map[string]any{"id": "f2", "name": "Proxy", "proxy": "http://me:" + stored["password of the proxy"] + "@127.0.0.1:1"}},
		"envs": []any{map[string]any{"id": "e1", "name": "Local", "vars": map[string]any{"apiKey": stored["password variable"], "customer": stored["other variable"],
			"geslo": stored["old name for a key"], "debug": "true", "year": "2026", "base": soapURL}}},
		"activeEnv": "e1", "settings": map[string]any{"headers": []any{map[string]any{"k": "X-Gateway-Token", "v": stored["default header"]}}},
	}
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b, _ := json.Marshal(ws)
	if err := db.SaveWorkspace(b); err != nil {
		t.Fatal(err)
	}
	return dir
}

// leaks names the stored values that appear in text, plain or in a form that is easy to turn back.
func leaks(text string) (out []string) {
	for name, v := range stored {
		js, _ := json.Marshal(v)
		for form, s := range map[string]string{"plain": v, "XML": html.EscapeString(v), "XML text": strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(v), "query": url.QueryEscape(v), "path": url.PathEscape(v),
			"JSON": strings.Trim(string(js), `"`), "quoted": strings.Trim(fmt.Sprintf("%q", v), `"`), "Basic": base64.StdEncoding.EncodeToString([]byte("svc:" + v))} {
			if strings.Contains(text, s) {
				out = append(out, name+" ("+form+")")
			}
		}
	}
	return out
}

func TestAgentNeverSeesStoredValues(t *testing.T) {
	soap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/wsdl" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/xml")
		w.Header().Set("X-Seen", r.Header.Get("Authorization")+" "+r.Header.Get("X-Auth-Token"))
		fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>no access for %s</faultstring><detail>`, html.EscapeString(r.Header.Get("X-Client-Secret")))
		fmt.Fprintf(w, "<url>%s</url>", html.EscapeString(r.URL.String()))
		for k, vs := range r.Header {
			fmt.Fprintf(w, "<h><k>%s</k><v>%s</v></h>", k, html.EscapeString(vs[0]))
		}
		fmt.Fprintf(w, "<sent>%s</sent></detail></s:Fault></s:Body></s:Envelope>", html.EscapeString(string(b)))
	}))
	defer soap.Close()
	s, err := New(Config{DataDir: workspaceWithSecrets(t, soap.URL), AllowSend: true, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := &session{t: t, s: s}
	type args = map[string]any
	check := func(tool string, a args, want ...string) string {
		t.Helper()
		text, _ := c.call(tool, a)
		if l := leaks(text); l != nil {
			t.Errorf("%s %v shows %s:\n%.1500s", tool, a, strings.Join(l, ", "), text)
		}
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Errorf("%s %v: %q is missing:\n%.1500s", tool, a, w, text)
			}
		}
		return text
	}
	check("list_projects", nil, `"apiKey"`, "/wsdl?key=${apiKey}")
	check("list_operations", args{"project": "Shop"}, "404")
	check("describe_operation", args{"project": "Shop", "operation": "Op"}, "404")
	check("list_requests", args{"project": "Shop"}, "/echo?k=${apiKey}")
	for _, r := range []string{"Echo", "Down", "In the URL"} {
		check("get_request", args{"project": "Shop", "request": r}, "<key>${apiKey}</key>")
		check("generate_code", args{"project": "Shop", "request": r, "lang": "curl"}, "<key>${apiKey}</key>")
	}
	check("get_request", args{"project": "Shop", "request": "Echo"}, `"Authentication": "Bearer ${apiKey}"`, `"X-Client-Secret": "${apiKey}"`, `"X-Env": "test"`, `"X-Auth-Token": "(hidden)"`)
	check("send_request", args{"project": "Shop", "request": "Echo"}, `"status": 200`, "no access for ${apiKey}", "no ${apiKey} here", "/echo?k=${apiKey}")
	check("send_request", args{"project": "Shop", "request": "Down"}, "send failed", "refused")
	check("send_request", args{"project": "Shop", "request": "In the URL"}, `"status": 200`)
	check("send_raw", args{"endpoint": soap.URL + "/echo", "body": "<x>${apiKey}</x>"}, "&lt;x&gt;${apiKey}")
	check("run_suite", args{"project": "Shop", "suite": "Smoke"}, `"errors": 1`, "//nosuch = ${customer}")
	for _, w := range []string{"Shop", "nosuch"} {
		check("load_wsdl", args{"source": "http://127.0.0.1:1/" + w + "?p=${apiKey}"})
	}
	check("load_wsdl", args{"source": soap.URL + "/wsdl", "profile": "Proxy"})

	var hist []map[string]any
	if err := json.Unmarshal([]byte(check("search_history", args{"limit": 50}, "Echo", "${customer}")), &hist); err != nil || len(hist) != 4 {
		t.Fatalf("history: %d entries, %v", len(hist), err)
	}
	for _, h := range hist {
		check("get_history_entry", args{"id": h["id"]})
	}
	check("get_history_entry", args{"id": hist[len(hist)-1]["id"]}, "<key>${apiKey}</key><c>${customer}</c>", soap.URL+"/echo?k=${apiKey}", `"X-Env": "test"`)

	// a search must not say whether a guess at a hidden value is right
	for _, guess := range []string{"v4r", "k=v4", "Kennwort", "typed-header", "0123456789", "hidden-by", "b4sic", "ut&lt;"} {
		if text := check("search_history", args{"text": guess}); strings.Contains(text, `"id"`) {
			t.Errorf("searching for %q finds a hidden value: %s", guess, text)
		}
	}
	// and an error that quotes the agent must not either
	guess := stored["password variable"] + " " + stored["basic password"] + " wrong"
	for tool, a := range map[string]args{
		"list_requests": {"project": guess}, "get_request": {"project": "Shop", "request": guess}, "generate_code": {"project": "Shop", "request": "Echo", "lang": guess},
		"load_wsdl": {"source": "/" + guess}, "run_suite": {"project": "Shop", "suite": guess}, "send_raw": {"endpoint": guess, "body": "<x/>"},
		"send_request": {"project": "Shop", "request": "Echo", "env": guess},
	} {
		if text, isErr := c.call(tool, a); !isErr || strings.Contains(text, hidden) || strings.Contains(text, "${apiKey}") {
			t.Errorf("%s says that a guess is right: %s", tool, text)
		}
	}
	check("search_history", args{"text": "no ACCESS for"}, "Echo")
	check("search_history", args{"text": "/echo?"}, "Echo")
}

// load_wsdl takes an address from the agent. SoapDeck must not put variables into it, and must not leave the hosts that
// -allow-host names, also when a WSDL imports from elsewhere or a server redirects.
func TestAgentCannotSendVariablesWithAWSDLAddress(t *testing.T) {
	var mu sync.Mutex
	var hits []string
	srv := httptest.NewServer(nil)
	defer srv.Close()
	elsewhere := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, r.Host[:strings.Index(r.Host, ":")]+r.URL.String())
		mu.Unlock()
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, elsewhere+"/redirected", http.StatusFound)
		case "/ok":
			fmt.Fprint(w, `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" name="Fine"/>`)
		case "/import":
			fmt.Fprintf(w, `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"><import namespace="urn:x" location="%s/imported"/></definitions>`, elsewhere)
		default:
			http.NotFound(w, r)
		}
	})
	dir := workspaceWithSecrets(t, srv.URL)
	open, err := New(Config{DataDir: dir, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	c := &session{t: t, s: open}
	for _, src := range []string{srv.URL + "/x?p=${apiKey}", "${base}/ok", `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"><import location="` + srv.URL + `/x?p=${apiKey}"/></definitions>`} {
		if text, isErr := c.call("load_wsdl", map[string]any{"source": src}); !isErr || !strings.Contains(text, "variables") || len(hits) != 0 {
			t.Errorf("%s: %s, requested %q", src, text, hits)
		}
		hits = nil
	}
	limited, err := New(Config{DataDir: dir, AllowSend: true, AllowHosts: []string{"127.0.0.1"}, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer limited.Close()
	c = &session{t: t, s: limited}
	if text, isErr := c.call("load_wsdl", map[string]any{"source": srv.URL + "/ok"}); isErr || !strings.Contains(text, "Fine") {
		t.Errorf("an allowed host: %s", text)
	}
	for _, src := range []string{elsewhere + "/ok", srv.URL + "/redirect", srv.URL + "/import", `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"><import location="` + elsewhere + `/inline"/></definitions>`} {
		text, _ := c.call("load_wsdl", map[string]any{"source": src})
		if !strings.Contains(text, "not allowed") {
			t.Errorf("%s: %s", src, text)
		}
	}
	for _, h := range hits {
		if strings.HasPrefix(h, "localhost") {
			t.Errorf("requested %s although only 127.0.0.1 is allowed", h)
		}
	}
}

// Without -allow-host, an agent must not get saved logins and variables sent to a host that no project uses.
func TestAgentCannotSendSecretsToAnUnknownHost(t *testing.T) {
	var got []string
	soap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Host)
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprint(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`)
	}))
	defer soap.Close()
	unknown := strings.Replace(soap.URL, "127.0.0.1", "localhost", 1)
	const env = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>%s</s:Body></s:Envelope>`
	req := func(name, endpoint, body string, more map[string]any) map[string]any {
		r := map[string]any{"id": name, "name": name, "endpoint": endpoint, "soapVersion": "1.1", "body": fmt.Sprintf(env, body)}
		for k, v := range more {
			r[k] = v
		}
		return r
	}
	start := func(settings map[string]any, hosts ...string) *session {
		dir := t.TempDir()
		db, err := store.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		suite := func(id, request string, vars ...any) map[string]any {
			return map[string]any{"id": id, "name": id, "vars": vars, "cases": []any{map[string]any{"id": "c", "name": "c", "steps": []any{map[string]any{"id": "s", "type": "request", "requestId": request}}}}}
		}
		b, _ := json.Marshal(map[string]any{"settings": settings, "activeEnv": "e", "envs": []any{map[string]any{"id": "e", "name": "E", "vars": map[string]any{"base": soap.URL, "site": "site.test", "pw": "p4ssw0rd"}}},
			"projects": []any{map[string]any{"id": "p", "name": "P", "raw": true, "requests": []any{
				req("Plain", "${base}/x", "<a/>", nil),
				req("Login", "${base}/x", "<a/>", map[string]any{"auth": map[string]any{"type": "basic", "username": "u", "password": "p4ss"}}),
				req("Token", "${base}/x", "<a/>", map[string]any{"security": map[string]any{"usernameToken": true, "username": "u", "password": "p4ss"}}),
				req("Signed", "${base}/x", "<a/>", map[string]any{"security": map[string]any{"sign": true}}),
				req("Header", "${base}/x", "<a/>", map[string]any{"headers": []any{map[string]any{"k": "X-Api-Key", "v": "abc"}}}),
				req("Variable", "${base}/x", "<a>${pw}</a>", nil),
				req("Site", "${base}/x", "<a>${pw}</a>", map[string]any{"headers": []any{map[string]any{"k": "host", "v": "${site}"}}}),
				req("Suite", "${host}/x", "<a>${pw}</a>", nil)},
				"suites": []any{suite("S", "Variable"), suite("Sites", "Site"), suite("OwnHost", "Suite", map[string]any{"k": "host", "v": unknown})}}}})
		if err := db.SaveWorkspace(b); err != nil {
			t.Fatal(err)
		}
		db.Close()
		s, err := New(Config{DataDir: dir, AllowSend: true, AllowHosts: hosts, Version: "test"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return &session{t: t, s: s}
	}
	type args = map[string]any
	check := func(c *session, sent bool, tool string, a args) {
		t.Helper()
		got = nil
		text, _ := c.call(tool, a)
		if (len(got) > 0) != sent || !sent && !strings.Contains(text, "-allow-host") {
			t.Errorf("%s %v: reached %q, want sent = %v: %s", tool, a, got, sent, text)
		}
	}
	open := start(nil)
	for _, r := range []string{"Login", "Token", "Signed", "Header", "Variable"} {
		check(open, false, "send_request", args{"project": "P", "request": r, "endpoint": unknown})
		check(open, false, "send_request", args{"project": "P", "request": r, "vars": args{"base": unknown}})
	}
	check(open, false, "send_raw", args{"endpoint": unknown, "body": "<x>${pw}</x>"})
	check(open, false, "send_raw", args{"endpoint": unknown + "/${pw}", "body": "<x/>"})
	check(open, false, "send_raw", args{"endpoint": unknown, "body": "<x/>", "headers": args{"X": "${pw}"}})
	check(open, false, "run_suite", args{"project": "P", "suite": "S", "vars": args{"base": unknown}})
	check(start(args{"headers": []any{args{"k": "X-Gateway-Token", "v": "abc"}}}), false, "send_raw", args{"endpoint": unknown, "body": "<x/>"})

	// a Host header names a server as well: a shared one, such as a CDN, passes the message on to it
	check(open, false, "send_raw", args{"endpoint": soap.URL, "body": "<x>${pw}</x>", "headers": args{"hOST": "evil.test"}})
	check(open, false, "send_raw", args{"endpoint": soap.URL, "body": "<x>${pw}</x>", "headers": args{"Host": "site.test@evil.test"}})
	check(open, false, "send_request", args{"project": "P", "request": "Site", "vars": args{"site": "evil.test"}})
	check(open, false, "run_suite", args{"project": "P", "suite": "Sites", "vars": args{"site": "evil.test"}})
	check(open, true, "send_request", args{"project": "P", "request": "Site"})
	check(open, true, "run_suite", args{"project": "P", "suite": "Sites"})
	check(open, true, "send_raw", args{"endpoint": soap.URL, "body": "<x>${pw}</x>", "headers": args{"Host": "site.test:80"}})
	check(open, true, "send_raw", args{"endpoint": soap.URL, "body": "<x/>", "headers": args{"Host": "evil.test"}})
	if text, _ := start(nil, "127.0.0.1").call("send_raw", args{"endpoint": soap.URL, "body": "<x/>", "headers": args{"Host": "evil.test"}}); !strings.Contains(text, "not allowed") {
		t.Errorf("-allow-host does not hold for the Host header: %s", text)
	}
	if text, _ := start(nil, "127.0.0.1").call("run_suite", args{"project": "P", "suite": "Sites"}); !strings.Contains(text, "not allowed") {
		t.Errorf("-allow-host does not hold for the Host header in a suite: %s", text)
	}

	// what still works: hosts of the projects, requests without anything stored, and hosts that a suite names itself
	check(open, true, "send_request", args{"project": "P", "request": "Login"})
	check(open, true, "send_request", args{"project": "P", "request": "Variable", "endpoint": soap.URL + "/other"})
	check(open, true, "send_request", args{"project": "P", "request": "Plain", "endpoint": unknown})
	check(open, true, "send_raw", args{"endpoint": unknown, "body": "<x>${mine}</x>", "vars": args{"mine": "1"}})
	check(open, true, "send_raw", args{"endpoint": unknown, "body": "<x>${pw}</x>", "vars": args{"pw": "1"}})
	check(open, true, "run_suite", args{"project": "P", "suite": "S", "vars": args{"pw": "1"}})
	check(open, true, "run_suite", args{"project": "P", "suite": "OwnHost"})
	check(open, true, "run_suite", args{"project": "P", "suite": "OwnHost", "vars": args{"pw": "1"}})
	check(start(nil, "localhost"), true, "send_request", args{"project": "P", "request": "Login", "endpoint": unknown})

	// saying no must not tell the agent whether its own text is a stored value
	if text, _ := open.call("send_raw", args{"endpoint": unknown, "body": "<x>p4ssw0rd</x>"}); !strings.Contains(text, `"status": 200`) {
		t.Errorf("a guess was confirmed: %s", text)
	}
}

// -allow-host must also hold when an allowed server redirects.
func TestRedirectDoesNotLeaveTheAllowedHosts(t *testing.T) {
	var hosts []string
	srv := httptest.NewServer(nil)
	defer srv.Close()
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hosts = append(hosts, r.Host)
		http.Redirect(w, r, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)+r.URL.Path, http.StatusTemporaryRedirect)
	})
	s, err := New(Config{DataDir: workspaceWithSecrets(t, srv.URL), AllowSend: true, AllowHosts: []string{"127.0.0.1"}, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := &session{t: t, s: s}
	for tool, a := range map[string]map[string]any{"send_request": {"project": "Shop", "request": "Echo"}, "run_suite": {"project": "Shop", "suite": "Smoke"}} {
		if text, _ := c.call(tool, a); !strings.Contains(text, "redirect") || leaks(text) != nil {
			t.Errorf("%s: %s", tool, text)
		}
	}
	if all := strings.Join(hosts, " "); all == "" || strings.Contains(all, "localhost") {
		t.Errorf("requested %q", hosts)
	}
}
