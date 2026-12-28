package suite

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

const calcReply = `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body>` +
	`<AddResponse xmlns="http://example.com/calc"><AddResult>42</AddResult><Item id="a">x</Item><Item id="b">y</Item></AddResponse>` +
	`</soap:Body></soap:Envelope>`

func reply() *soapclient.Response {
	return &soapclient.Response{Status: 200, Body: calcReply, SentBody: "<Add/>", DurationMs: 12,
		Headers: map[string]string{"Content-Type": "text/xml; charset=utf-8", "X-Request-Id": "abc"}}
}

func TestScriptAssertions(t *testing.T) {
	cases := []struct {
		name, code string
		pass       bool
		msg        string
	}{
		{"assert.equal compares text", `assert.equal(response.xpath('//*:AddResult'), 42)`, true, "script passed"},
		{"assert.equal reports both sides", `assert.equal(response.xpath('//*:AddResult'), 41, 'sum')`, false, `sum: expected "41", got "42"`},
		{"plain assert", `assert(response.status === 200, 'HTTP 200 expected')`, true, ""},
		{"fail with message", `fail('nope')`, false, "nope"},
		{"returning false fails", `return response.status === 500`, false, "the script returned false"},
		{"returning true passes", `return response.status === 200`, true, ""},
		{"last log line is the message", `log('sum is', response.xpath('//*:AddResult'))`, true, "sum is 42"},
		{"xpathAll", `assert.equal(response.xpathAll('//*:Item/@id').join(','), 'a,b')`, true, ""},
		{"xpathAll no match", `assert.equal(response.xpathAll('//*:Missing').length, 0)`, true, ""},
		{"exists", `assert(response.exists('//*:AddResult') && !response.exists('//*:Nope'))`, true, ""},
		{"header is case-insensitive", `assert.equal(response.header('x-request-id'), 'abc'); assert(response.header('nope') === null)`, true, ""},
		{"fault is null", `assert(response.fault === null)`, true, ""},
		{"number helper", `const n = assert.number(response.xpath('//*:AddResult')); assert(n > 40)`, true, ""},
		{"number helper fails on text", `assert.number('abc', 'total')`, false, `total: expected a number, got "abc"`},
		{"match", `assert.match(response.body, /AddResult>4\d</)`, true, ""},
		{"contains", `assert.contains(response.body, 'AddResponse'); assert.notContains(response.body, 'Fault')`, true, ""},
		{"vars are readable", `assert.equal(vars.expected, '42'); assert.equal(response.xpath('//*:AddResult'), vars.expected)`, true, ""},
		{"runtime error names the line", "const a = 1;\nnosuch()", false, "script error: ReferenceError: nosuch is not defined at line 2"},
		{"syntax error", "if (", false, "script error: syntax error"},
		{"bad xpath is an error", `response.xpath('//[')`, false, "script error: xpath(\"//[\")"},
		{"gotoStep is steps-only", `gotoStep('x')`, false, "only works in Script steps"},
		{"no file system", `require('fs')`, false, "require is not defined"},
	}
	for _, c := range cases {
		pass, msg := scriptAssertion(c.code, reply(), map[string]string{"expected": "42"})
		if pass != c.pass || !strings.Contains(msg, c.msg) {
			t.Errorf("%s: pass=%v msg=%q, want pass=%v and %q", c.name, pass, msg, c.pass, c.msg)
		}
	}
}

func TestScriptAssertionThroughEvalAssertions(t *testing.T) {
	// ${...} is not substituted inside script code: scripts use vars instead
	res := EvalAssertions([]Assertion{{Type: "script", Value: "assert.equal('${expected}', '${' + 'expected}')"}}, reply(), map[string]string{"expected": "42"})
	if len(res) != 1 || !res[0].Pass {
		t.Fatalf("%+v", res)
	}
}

func TestScriptUtil(t *testing.T) {
	code := `
assert.equal(util.sha256('abc'), 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
assert.equal(util.sha1('abc'), 'a9993e364706816aba3e25717850c26c9cd0d89d');
assert.equal(util.md5('abc'), '900150983cd24fb0d6963f7d28e17f72');
assert.equal(util.hmacSha256('key', 'The quick brown fox jumps over the lazy dog'), 'f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8');
assert.equal(util.base64Encode('čšž'), 'xI3FocW+');
assert.equal(util.base64Decode('xI3FocW+'), 'čšž');
assert.equal(util.hexToBase64('a9993e36'), 'qZk+Ng==');
assert.match(util.uuid(), /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
assert.match(util.now(), /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/);
for (let i = 0; i < 50; i++) { const n = util.randomInt(1, 3); assert(n >= 1 && n <= 3, 'range'); }
assert.equal(xml.escape('<a & "b">'), '&lt;a &amp; &quot;b&quot;&gt;');
assert.equal(xml.xpath('<r><v>1</v><v>2</v></r>', 'sum(//v)'), '3');
assert.equal(xml.xpathAll('<r><v>1</v><v>2</v></r>', '//v').length, 2);
assert(xml.exists('<r/>', '/r'));
`
	if pass, msg := scriptAssertion(code, reply(), nil); !pass {
		t.Fatal(msg)
	}
}

func TestScriptTimeout(t *testing.T) {
	out := runScript(context.Background(), scriptInput{kind: kindStep, code: "while (true) {}", timeout: 50 * time.Millisecond})
	if out.status != "error" || !strings.Contains(out.message, "ran longer than") {
		t.Fatalf("%+v", out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(30 * time.Millisecond); cancel() }()
	out = runScript(ctx, scriptInput{kind: kindStep, code: "while (true) {}"})
	if out.status != "error" || out.message != "cancelled" {
		t.Fatalf("%+v", out)
	}
}

// On a slow computer a script can be cancelled before it has begun.
func TestScriptCancelledAtTheStart(t *testing.T) {
	for i := range 300 {
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(time.Duration(i)*10*time.Microsecond, cancel)
		if out := runScript(ctx, scriptInput{kind: kindStep, code: "while (true) {}"}); out.status != "error" || out.message != "cancelled" {
			t.Fatalf("%+v", out)
		}
	}
}

func TestScriptVars(t *testing.T) {
	vars := map[string]string{"keep": "1", "drop": "x", "n": "5"}
	out := runScript(context.Background(), scriptInput{kind: kindStep, vars: vars, code: `
vars.orderId = 'A-' + (Number(vars.n) + 1);
vars.count = 3;
vars.flag = true;
vars.data = { a: 1 };
delete vars.drop;
vars.nothing = null;
// values read back as the strings later steps will see
if (vars.count !== '3' || vars.flag !== 'true' || vars.data !== '{"a":1}' || 'nothing' in vars) throw new Error('not converted on assignment');
vars.n += 1; if (vars.n !== '51') throw new Error('+= on a string variable concatenates');`})
	sr := StepResult{Status: "pass"}
	applyScriptOutput(&sr, out, vars)
	want := map[string]string{"keep": "1", "n": "51", "orderId": "A-6", "count": "3", "flag": "true", "data": `{"a":1}`}
	if fmt.Sprint(vars) != fmt.Sprint(want) {
		t.Fatalf("vars = %v", vars)
	}
	if sr.Extracted["orderId"] != "A-6" || sr.Extracted["drop"] != "(removed)" || sr.Extracted["keep"] != "" {
		t.Fatalf("extracted = %v", sr.Extracted)
	}
}

// TestScriptsInASuite runs script steps, setup and teardown inside a real case with a fake SOAP service.
func TestScriptsInASuite(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprintf(w, `<Envelope><Body><Status>%s</Status><Order>%d</Order></Body></Envelope>`, map[bool]string{true: "ready", false: "pending"}[calls >= 2], calls)
	}))
	defer server.Close()
	cs := Case{ID: "c", Name: "Poll",
		SetupScript: `vars.started = util.now(); vars.attempt = 0; log('setup for', testCase.name);`,
		Steps: []Step{
			{ID: "poll", Name: "Get status", Type: "request", RequestID: "status"},
			{ID: "check", Name: "Check", Type: "script", Script: `
vars.attempt = Number(vars.attempt) + 1;
const status = previous.xpath('//Status');
log('attempt', vars.attempt, 'status', status);
if (status !== 'ready') {
  assert(vars.attempt < 5, 'gave up after 5 attempts');
  gotoStep('Get status');
}
vars.order = previous.xpath('//Order');`},
			{ID: "after", Name: "Use earlier response", Type: "script", Script: `
const first = responseOf('Get status');
assert.equal(first.xpath('//Status'), 'ready');
assert.equal(vars.order, '2');`},
		},
		TeardownScript: `log('case finished with', testCase.status);`,
	}
	ws := Workspace{Projects: []Project{{ID: "p", Requests: []SavedRequest{{ID: "status", Endpoint: server.URL, Body: "<GetStatus/>"}}, Suites: []Suite{{ID: "s", Cases: []Case{cs}}}}}}
	res, err := Run(context.Background(), &ws, "p", "s", Options{})
	if err != nil {
		t.Fatal(err)
	}
	steps := res.Cases[0].Steps
	var names []string
	for _, s := range steps {
		names = append(names, s.Name+":"+s.Status)
	}
	got := strings.Join(names, " ")
	want := "Setup script:pass Get status:pass Check:pass Get status:pass Check:pass Use earlier response:pass Teardown script:pass"
	if got != want {
		t.Fatalf("steps\n got %s\nwant %s\n%+v", got, want, steps)
	}
	if !res.OK() || calls != 2 {
		t.Fatalf("ok=%v calls=%d", res.OK(), calls)
	}
	if steps[0].Log[0] != "setup for Poll" || steps[2].Log[0] != "attempt 1 status pending" || steps[6].Log[0] != "case finished with pass" {
		t.Fatalf("logs: %q %q %q", steps[0].Log, steps[2].Log, steps[6].Log)
	}
	if _, ok := steps[2].Extracted["order"]; ok {
		t.Error("gotoStep should end the script: the line after it ran")
	}
	if steps[4].Extracted["order"] != "2" {
		t.Fatalf("extracted: %v", steps[4].Extracted)
	}
}

func TestSetupFailureSkipsStepsButTeardownRuns(t *testing.T) {
	cs := Case{ID: "c", SetupScript: `fail('no test data')`, TeardownScript: `log('cleanup', testCase.status)`,
		Steps: []Step{{Type: "set", Set: []KV{{K: "a", V: "1"}}}}}
	ws := Workspace{Projects: []Project{{ID: "p", Suites: []Suite{{ID: "s", Cases: []Case{cs}}}}}}
	res, _ := Run(context.Background(), &ws, "p", "s", Options{})
	s := res.Cases[0].Steps
	if len(s) != 3 || s[0].Status != "fail" || s[0].Assertions[0].Message != "no test data" || s[1].Status != "skipped" || s[2].Status != "pass" || s[2].Log[0] != "cleanup fail" {
		t.Fatalf("%+v", s)
	}
}
