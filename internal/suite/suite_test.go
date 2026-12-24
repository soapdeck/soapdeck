package suite

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/mock"
)

func env(body string) string {
	return `<e:Envelope xmlns:e="http://schemas.xmlsoap.org/soap/envelope/"><e:Header/><e:Body>` + body + `</e:Body></e:Envelope>`
}

func startMock(t *testing.T) string {
	mg := mock.NewManager()
	t.Cleanup(mg.StopAll)
	route := func(name, resp string) mock.Route {
		return mock.Route{OpKey: name, InputName: name, Responses: []mock.Response{{Name: "r", Body: env(resp)}}}
	}
	st, err := mg.Start(mock.Config{ID: "t", Routes: []mock.Route{
		route("Login", `<LoginResponse><token>T-${=uuid}</token><user id="${req.user}">ok</user></LoginResponse>`),
		route("Get", `<GetResponse><echo>${req.token}</echo></GetResponse>`),
		route("Add", `<AddResponse><r>${req.a}${req.b}</r></AddResponse>`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	return st.URL
}

// A workspace in exactly the shape the web UI saves (extra/unknown fields included).
func workspaceJSON(url string) string {
	req := func(id, body string, asserts string) string {
		return fmt.Sprintf(`{"id":%q,"name":%q,"opKey":"x/y/z","endpoint":%q,"action":"urn:x","soapVersion":"1.1","body":%q,
		 "headers":[{"k":"X-Test","v":"1"}],"auth":{"type":"none"},"security":{"usernameToken":false,"passwordType":"text"},
		 "assertions":%s,"newUiField":true}`, id, id, url, env(body), asserts)
	}
	return fmt.Sprintf(`{"activeEnv":"e1","envs":[{"id":"e1","name":"Local","vars":{"who":"alice"}}],"profiles":[],
	 "projects":[{"id":"p1","name":"Shop","profileId":"","requests":[
	   %s,%s,%s,%s],
	 "suites":[{"id":"s1","name":"Smoke","vars":[{"k":"suiteVar","v":"sv"}],"cases":[
	   {"id":"c1","name":"login flow","steps":[
	     {"id":"a","type":"request","requestId":"login","extract":[{"var":"token","from":"xpath","expr":"//token"},{"var":"uid","from":"xpath","expr":"//user/@id"},{"var":"st","from":"status"}]},
	     {"id":"b","type":"set","set":[{"k":"greeting","v":"hi ${who} ${suiteVar}"}]},
	     {"id":"c","type":"request","requestId":"get","assertions":[{"type":"xpath","value":"//echo = ${token}"},{"type":"xpath","value":"//echo != nothing"}]}]},
	   {"id":"c2","name":"data driven","data":"a,b\n1,2\n30,40","steps":[{"id":"d","type":"request","requestId":"add","assertions":[{"type":"xpath","value":"//r = ${a}${b}"}]}]},
	   {"id":"c3","name":"stops on failure","steps":[
	     {"id":"e","type":"request","requestId":"login","assertions":[{"type":"contains","value":"NOPE"}]},
	     {"id":"f","type":"request","requestId":"get"}]},
	   {"id":"c4","name":"continues","continueOnFail":true,"steps":[
	     {"id":"g","type":"request","requestId":"login","assertions":[{"type":"contains","value":"NOPE"}]},
	     {"id":"h","type":"request","requestId":"login"}]},
	   {"id":"c5","name":"disabled","disabled":true,"steps":[{"id":"i","type":"request","requestId":"login"}]},
	   {"id":"c6","name":"bad extract","steps":[{"id":"j","type":"request","requestId":"login","extract":[{"var":"zz","from":"xpath","expr":"//nothere"}]}]}
	 ]}]}]}`,
		req("login", `<Login><user>${who}</user></Login>`, `[{"type":"status","value":"200"},{"type":"noFault","value":""}]`),
		req("get", `<Get><token>${token}</token></Get>`, `[{"type":"status","value":"200"}]`),
		req("add", `<Add><a>${a}</a><b>${b}</b></Add>`, `[]`),
		`{"id":"dead","name":"dead","endpoint":"http://127.0.0.1:1/","soapVersion":"1.1","body":"<e/>","headers":[],"auth":{"type":"none"},"assertions":[]}`)
}

func TestSuiteRun(t *testing.T) {
	url := startMock(t)
	var ws Workspace
	if err := json.Unmarshal([]byte(workspaceJSON(url)), &ws); err != nil {
		t.Fatal(err)
	}
	var events []string
	res, err := Run(context.Background(), &ws, "Shop", "Smoke", Options{Emit: func(e Event) { events = append(events, e.Type) }})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string][]CaseResult{}
	for _, c := range res.Cases {
		byName[c.Name] = append(byName[c.Name], c)
	}
	get := func(n string) CaseResult { return byName[n][0] }

	c := get("login flow")
	if c.Status != "pass" {
		t.Fatalf("login flow: %+v", c)
	}
	if tok := c.Steps[0].Extracted["token"]; !strings.HasPrefix(tok, "T-") || c.Steps[0].Extracted["uid"] != "alice" || c.Steps[0].Extracted["st"] != "200" {
		t.Errorf("extraction: %+v", c.Steps[0].Extracted)
	}
	if c.Steps[1].Extracted["greeting"] != "hi alice sv" {
		t.Errorf("set step / variable layers: %+v", c.Steps[1].Extracted)
	}
	if len(byName["data driven"]) != 2 || byName["data driven"][0].Status != "pass" || byName["data driven"][1].Status != "pass" || byName["data driven"][1].Row["b"] != "40" {
		t.Errorf("data driven: %+v", byName["data driven"])
	}
	if s := get("stops on failure"); s.Status != "fail" || s.Steps[0].Status != "fail" || s.Steps[1].Status != "skipped" {
		t.Errorf("stop on failure: %+v", s.Steps)
	}
	if s := get("continues"); s.Steps[0].Status != "fail" || s.Steps[1].Status != "pass" {
		t.Errorf("continue on failure: %+v", s.Steps)
	}
	if _, ran := byName["disabled"]; ran {
		t.Error("disabled case must not run")
	}
	if s := get("bad extract"); s.Status != "fail" || !strings.Contains(s.Steps[0].Assertions[len(s.Steps[0].Assertions)-1].Message, "no match") {
		t.Errorf("failed extraction must fail the step: %+v", s.Steps[0])
	}
	if res.OK() || res.Failed != 3 || res.Skipped != 1 {
		t.Errorf("totals: failed=%d skipped=%d ok=%v", res.Failed, res.Skipped, res.OK())
	}
	if events[0] != "caseStart" || events[len(events)-1] != "done" {
		t.Errorf("events: %v", events)
	}

	// JUnit
	var parsed jSuites
	if err := xml.Unmarshal([]byte(JUnit(res)), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Tests != res.Steps || parsed.Failures != res.Failed || len(parsed.Suites[0].Cases) != res.Steps || parsed.Suites[0].Cases[0].Classname != "Shop.Smoke.login flow" {
		t.Errorf("junit: %+v", parsed)
	}

	// single case, with an override variable and a dead endpoint
	ws.Projects[0].Suites[0].Cases = append(ws.Projects[0].Suites[0].Cases, Case{ID: "c7", Name: "dead", Steps: []Step{{Type: "request", RequestID: "dead"}}})
	r2, err := Run(context.Background(), &ws, "p1", "s1", Options{CaseID: "dead"})
	if err != nil || r2.Errors != 1 || r2.Cases[0].Steps[0].Status != "error" {
		t.Errorf("transport error must be reported as error: %v %+v", err, r2)
	}
	if _, err := Run(context.Background(), &ws, "p1", "s1", Options{CaseID: "nope"}); err == nil {
		t.Error("unknown case must be an error")
	}
}

func TestSelectText(t *testing.T) {
	x := `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><n:R xmlns:n="http://n"><n:item id="1"><n:v>a</n:v></n:item><n:item id="2"><n:v>b</n:v></n:item></n:R></s:Body></s:Envelope>`
	for expr, want := range map[string]string{
		"//v": "a", "//n:item[2]/n:v": "b", "/Envelope/Body/R/item/v": "a", "//item[@id='2']/v": "b", "//item/@id": "1", "//item[2]/@id": "2", "//v/text()": "a",
	} {
		got, ok, err := SelectText(x, expr)
		if err != nil || !ok || got != want {
			t.Errorf("%s -> %q %v %v (want %q)", expr, got, ok, err, want)
		}
	}
	if _, ok, _ := SelectText(x, "//missing"); ok {
		t.Error("missing node must not match")
	}
}

func TestRequestProfileOverride(t *testing.T) {
	w := &Workspace{Profiles: []Profile{
		{ID: "a", Proxy: "http://proxy-a:1", TimeoutSec: 5},
		{ID: "b", Proxy: "http://proxy-b:1"},
	}}
	p := &Project{ID: "p", ProfileID: "a"}
	r := &SavedRequest{ID: "r", Endpoint: "https://x/"}
	if got := w.BuildRequest(p, r); got.Proxy != "http://proxy-a:1" || got.TimeoutSec != 5 {
		t.Fatalf("inherit: %+v", got)
	}
	r.ProfileID = "b"
	if got := w.BuildRequest(p, r); got.Proxy != "http://proxy-b:1" {
		t.Fatalf("override: %+v", got)
	}
	r.ProfileID = "-"
	if got := w.BuildRequest(p, r); got.Proxy != "" || !got.TLS.IsZero() {
		t.Fatalf("none: %+v", got)
	}
}

func TestSettingsApplyToBuiltRequests(t *testing.T) {
	no := false
	ws := &Workspace{
		Settings: Settings{UserAgent: "Acme/1", TimeoutSec: 15, FollowRedirects: &no, Headers: []KV{{K: "X-Env", V: "test"}, {K: "X-Who", V: "global"}}},
		Profiles: []Profile{{ID: "slow", TimeoutSec: 120}},
		Projects: []Project{{ID: "p", Requests: []SavedRequest{{ID: "r", Headers: []KV{{K: "X-Who", V: "request"}}}}}},
	}
	p := &ws.Projects[0]
	req := ws.BuildRequest(p, &p.Requests[0])
	if req.Headers["User-Agent"] != "Acme/1" || req.Headers["X-Env"] != "test" || req.Headers["X-Who"] != "request" {
		t.Fatalf("headers: %v", req.Headers)
	}
	if req.TimeoutSec != 15 || req.FollowRedirects == nil || *req.FollowRedirects {
		t.Fatalf("timeout %d, redirects %v", req.TimeoutSec, req.FollowRedirects)
	}
	p.ProfileID = "slow"
	if req := ws.BuildRequest(p, &p.Requests[0]); req.TimeoutSec != 120 {
		t.Fatalf("a profile's timeout must win over the default: %d", req.TimeoutSec)
	}
}

func TestDataTables(t *testing.T) {
	for _, c := range []struct{ name, data, want string }{
		{"commas", "user, amount\nalice, 10\nbob,\n", `[{"amount":"10","user":"alice"},{"amount":"","user":"bob"}]`},
		{"semicolons", "user;amount\r\nalice;1,5\r\n;2\r\n", `[{"amount":"1,5","user":"alice"},{"amount":"2","user":""}]`},
		{"quotes", "a,b\n\"x, y\",\"say \"\"hi\"\"\"", `[{"a":"x, y","b":"say \"hi\""}]`},
		{"a quoted space", "a,b\n\" x\",1", `[{"a":" x","b":"1"}]`},
		{"blank lines around it", "\n  \na,b\n1,2\n\n  \n", `[{"a":"1","b":"2"}]`},
		{"nothing", " \n\t\n", `[null]`},
		// pasted from a spreadsheet: an empty cell is nothing between two tabs
		{"empty cells", "user\tnote\tamount\nalice\t\t10\n\tx\t20\n\t\t30\ncarol\t\t\n\t\t\n", `[{"amount":"10","note":"","user":"alice"},{"amount":"20","note":"x","user":""},{"amount":"30","note":"","user":""},{"amount":"","note":"","user":"carol"}]`},
		{"a column without a name", "\ta\tb\n1\t2\t3", `[{"":"1","a":"2","b":"3"}]`},
		{"spaces around tabs", "a \t b\n1\t 2", `[{"a":"1","b":"2"}]`},
		{"byte order mark", "\ufeffuser,amount\nalice,10", `[{"amount":"10","user":"alice"}]`},
		{"byte order mark and quotes", "\ufeff\"user\";amount\nalice;10", `[{"amount":"10","user":"alice"}]`},
	} {
		rows, err := parseCSV(c.data)
		got, _ := json.Marshal(rows)
		if err != nil || string(got) != c.want {
			t.Errorf("%s:\n got %s %v\nwant %s", c.name, got, err, c.want)
		}
	}
	if _, err := parseCSV("a,b\n"); err == nil {
		t.Error("a header without rows must be an error")
	}
}
