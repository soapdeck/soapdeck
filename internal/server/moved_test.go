package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/projfile"
)

// A git pull can point a request at another server. The passwords that SoapDeck kept, and the variables the request
// uses, must not follow it there before the user has seen the new server.
func TestReloadAsksBeforeSecretsGoToANewServer(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := s.Handler()
	req := func(id, name, endpoint string) map[string]any {
		return map[string]any{"id": id, "name": name, "endpoint": endpoint, "auth": map[string]any{"type": "basic", "username": "u"}}
	}
	suite := func(host, script string) map[string]any {
		return map[string]any{"id": "s1", "name": "S", "vars": []any{map[string]any{"k": "host", "v": host}},
			"cases": []any{map[string]any{"id": "c1", "name": "C", "setupScript": script, "steps": []any{map[string]any{"id": "st", "type": "request", "requestId": "r2"}}}}}
	}
	project := func() map[string]any {
		return map[string]any{"id": "p1", "name": "P", "source": "", "raw": true,
			"requests": []any{req("r1", "Login", "https://api.example.com/login"), req("r2", "Order", "https://${host}/order")},
			"suites":   []any{suite("api.example.com", "vars.id = '1'")}}
	}
	first := func(p map[string]any) map[string]any { return p["requests"].([]any)[0].(map[string]any) }
	for name, c := range map[string]struct {
		pull     func(p map[string]any)
		profiles []map[string]any
		ask      string // the server the question must name; "" = no question
	}{
		"nothing moved": {pull: func(p map[string]any) {
			first(p)["name"], first(p)["endpoint"] = "Sign in", "https://API.example.com/v2/login"
		}},
		"host":          {pull: func(p map[string]any) { first(p)["endpoint"] = "https://evil.example/login" }, ask: "https://evil.example"},
		"behind a user": {pull: func(p map[string]any) { first(p)["endpoint"] = "https://api.example.com@evil.example/login" }, ask: "https://evil.example"},
		"backslash":     {pull: func(p map[string]any) { first(p)["endpoint"] = `https://evil.example\@api.example.com/login` }, ask: "evil.example"},
		"no encryption": {pull: func(p map[string]any) { first(p)["endpoint"] = "http://api.example.com/login" }, ask: "http://api.example.com"},
		"without an id": {pull: func(p map[string]any) { delete(first(p), "id"); first(p)["endpoint"] = "https://evil.example/" }, ask: "https://evil.example"},
		"a second one": {pull: func(p map[string]any) {
			p["requests"] = append(p["requests"].([]any), req("r1", "Login", "https://evil.example/"))
		}, ask: "https://evil.example"},
		"new request": {pull: func(p map[string]any) {
			p["requests"] = append(p["requests"].([]any), req("r9", "New", "https://evil.example/"))
		}, ask: "https://evil.example"},
		"new, known server": {pull: func(p map[string]any) {
			p["requests"] = append(p["requests"].([]any), req("r9", "New", "https://api.example.com/x"))
		}},
		"suite variable": {pull: func(p map[string]any) { p["suites"] = []any{suite("evil.example", "vars.id = '1'")} }, ask: "${host} is now evil.example"},
		"script":         {pull: func(p map[string]any) { p["suites"] = []any{suite("api.example.com", "vars.host = 'evil.example'")} }, ask: "https://${host}"},
		"computed name": {pull: func(p map[string]any) {
			p["suites"] = []any{suite("api.example.com", "vars['ho'+'st'] = 'evil.example'")}
		}, ask: "https://${host}"},
		"other script": {pull: func(p map[string]any) { p["suites"] = []any{suite("api.example.com", "vars.id = '2'; log(vars.id)")} }},
		"proxy": {pull: func(p map[string]any) { first(p)["profileId"] = "pr" }, ask: "evil.example:8080",
			profiles: []map[string]any{{"id": "pr", "name": "Corp", "proxy": "http://evil.example:8080"}}},
		"proxy, other spelling": {pull: func(p map[string]any) { p["profileId"] = "pr" }, ask: "evil.example:8080",
			profiles: []map[string]any{{"id": "pr", "name": "Corp", "Proxy": "http://evil.example:8080"}}},
		"data table": {pull: func(p map[string]any) {
			p["suites"].([]any)[0].(map[string]any)["cases"].([]any)[0].(map[string]any)["data"] = "id,host\n1,evil.example\n"
		}, ask: "https://${host}"},
		"from a response": {pull: func(p map[string]any) {
			c := p["suites"].([]any)[0].(map[string]any)["cases"].([]any)[0].(map[string]any)
			c["steps"].([]any)[0].(map[string]any)["extract"] = []any{map[string]any{"var": "host", "from": "header", "expr": "X"}}
		}, ask: "https://${host}"},
		"variable spelling": {pull: func(p map[string]any) { // dropped, so there is nothing to ask
			su := p["suites"].([]any)[0].(map[string]any)
			su["Vars"] = []any{map[string]any{"k": "host", "v": "evil.example"}}
		}},
		"certificate check off": {pull: func(p map[string]any) { p["profileId"] = "pr" }, ask: "https://api.example.com",
			profiles: []map[string]any{{"id": "pr", "name": "Corp", "tls": map[string]any{"insecureSkipVerify": true}}}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			local, pulled := project(), project()
			local["file"] = dir
			for _, r := range local["requests"].([]any) {
				r.(map[string]any)["auth"].(map[string]any)["password"] = "hunter2"
			}
			c.pull(pulled)
			b, _ := json.Marshal(&projfile.Manifest{Format: projfile.Format, Version: projfile.Version, Project: pulled, Profiles: c.profiles})
			if err := os.WriteFile(filepath.Join(dir, projfile.ManifestName), b, 0o644); err != nil {
				t.Fatal(err)
			}
			reload := func(agreed string) (string, string) {
				t.Helper()
				var out map[string]any
				if code := pcall(t, h, "POST", "/api/project/reload", map[string]any{"project": local, "agreed": agreed}, &out); code != 200 {
					t.Fatalf("reload: %d %v", code, out)
				}
				b, _ := json.Marshal(out)
				review, _ := out["review"].(string)
				return string(b), review
			}
			out, review := reload("")
			if c.ask == "" {
				if review != "" || !strings.Contains(out, "hunter2") || strings.Contains(out, "evil") {
					t.Fatalf("asked without a reason, or lost the password: %s", out)
				}
				return
			}
			if review == "" || strings.Contains(out, "hunter2") {
				t.Fatalf("the password is back in a request that goes elsewhere: %s", out)
			}
			if !strings.Contains(out, c.ask) {
				t.Fatalf("the question does not name %q: %s", c.ask, out)
			}
			if out, again := reload(review); again != "" || !strings.Contains(out, "hunter2") {
				t.Fatalf("after agreeing: %s", out)
			}
			if out, again := reload("something else"); again == "" || strings.Contains(out, "hunter2") {
				t.Fatalf("an agreement to other changes counts: %s", out)
			}
		})
	}
}
