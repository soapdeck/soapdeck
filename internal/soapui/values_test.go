package soapui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/suite"
)

// tasks is a small service that gives every new task another number and echoes what it gets.
type tasks struct {
	*httptest.Server
	got []string // "path: body" of every call
}

func newTasks(t *testing.T) *tasks {
	s := &tasks{}
	created := 100
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		msg := regexp.MustCompile(`(?s)<m>(.*)</m>`).FindStringSubmatch(string(b))
		in := ""
		if msg != nil {
			in = msg[1]
		}
		s.got = append(s.got, r.URL.Path+": "+in)
		w.Header().Set("Content-Type", "text/xml")
		out := in
		if in == "create" {
			created++
			out = fmt.Sprint(created)
		}
		fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><t:taskResponse xmlns:t="urn:tasks">%s</t:taskResponse></s:Body></s:Envelope>`, out)
	}))
	t.Cleanup(s.Close)
	return s
}

const soapuiProject = `<con:soapui-project name="Tasks" xmlns:con="http://eviware.com/soapui/config">%s
<con:interface type="wsdl" name="TaskSoap" soapVersion="1_1" definition="http://tasks.invalid/?wsdl"><con:endpoints><con:endpoint>%s</con:endpoint></con:endpoints><con:operation name="Task" action="t"/></con:interface>
%s</con:soapui-project>`

func props(kv ...string) string {
	out := "<con:properties>"
	for i := 0; i < len(kv); i += 2 {
		out += "<con:property><con:name>" + kv[i] + "</con:name><con:value>" + kv[i+1] + "</con:value></con:property>"
	}
	return out + "</con:properties>"
}

func requestStep(name, msg string, more ...string) string {
	return `<con:testStep type="request" name="` + name + `"><con:config><con:interface>TaskSoap</con:interface><con:operation>Task</con:operation><con:request><con:request><![CDATA[<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><m>` +
		msg + `</m></s:Body></s:Envelope>]]></con:request>` + strings.Join(more, "") + `</con:request></con:config></con:testStep>`
}

func propertiesStep(name string, kv ...string) string {
	return `<con:testStep type="properties" name="` + name + `"><con:config>` + props(kv...) + `</con:config></con:testStep>`
}

func transferStep(name, attrs, from, what, path, to, target string) string {
	return `<con:testStep type="transfer" name="` + name + `"><con:config><con:transfers ` + attrs + `><con:name>t</con:name><con:sourceType>` + what + `</con:sourceType><con:sourceStep>` + from +
		`</con:sourceStep><con:sourcePath><![CDATA[` + path + `]]></con:sourcePath><con:targetType>` + target + `</con:targetType><con:targetStep>` + to + `</con:targetStep></con:transfers></con:config></con:testStep>`
}

func testCase(name string, parts ...string) string {
	return `<con:testCase name="` + name + `" id="id-` + name + `">` + strings.Join(parts, "") + `</con:testCase>`
}

// play imports a project with one test suite and runs a case of it.
func play(t *testing.T, s *tasks, project, suiteParts, caseName string) (*suite.SuiteResult, *Result) {
	t.Helper()
	res, err := Convert([]byte(fmt.Sprintf(soapuiProject, project, s.URL, `<con:testSuite name="S">`+suiteParts+`</con:testSuite>`)))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"projects": []any{res.Projects[0].Project}, "envs": res.Envs})
	var ws suite.Workspace
	if err := json.Unmarshal(b, &ws); err != nil {
		t.Fatal(err)
	}
	if len(ws.Envs) > 0 {
		ws.ActiveEnv = ws.Envs[0].ID
	}
	s.got = nil
	out, err := suite.Run(context.Background(), &ws, ws.Projects[0].ID, "S", suite.Options{CaseID: caseName})
	if err != nil {
		t.Fatal(err)
	}
	return out, res
}

func wantCalls(t *testing.T, s *tasks, out *suite.SuiteResult, res *Result, want ...string) {
	t.Helper()
	if strings.Join(s.got, "\n") != strings.Join(want, "\n") || !out.OK() {
		j, _ := json.MarshalIndent(out.Cases, "", " ")
		t.Errorf("the service got\n  %s\nwant\n  %s\npassed: %v\nwarnings: %s\n%s", strings.Join(s.got, "\n  "), strings.Join(want, "\n  "), out.OK(), strings.Join(res.Warnings, "\n  "), j)
	}
}

// The usual SoapUI flow: create something, put its number in a Properties step, use it in the next requests.
func TestValueKeptInAPropertiesStep(t *testing.T) {
	s := newTasks(t)
	for name, transfer := range map[string]string{
		"XPath":  transferStep("Transfer", `useXQuery="false"`, "Create", "Response", "declare namespace t='urn:tasks';\n//t:taskResponse", "Properties", "tid"),
		"XQuery": transferStep("Transfer", `useXQuery="true" transferTextContent="true"`, "Create", "Response", "<a>{*/*/*/text()}</a>", "Properties", "tid"),
	} {
		t.Run(name, func(t *testing.T) {
			s2 := newTasks(t)
			out, res := play(t, s2, "", testCase("C", requestStep("Create", "create"), propertiesStep("Properties", "tid", "952"), transfer,
				requestStep("Start", "start ${Properties#tid}"), requestStep("Stop", "stop ${Properties#TID}")), "C")
			wantCalls(t, s2, out, res, "/: create", "/: start 101", "/: stop 101")
		})
	}
	// without a transfer, the value of the step itself; SoapUI knows it before the step runs
	out, res := play(t, s, "", testCase("C", requestStep("First", "first ${Properties#tid}"), propertiesStep("Properties", "tid", "952"), requestStep("Then", "then ${Properties#tid}")), "C")
	wantCalls(t, s, out, res, "/: first 952", "/: then 952")
}

func TestValueReadFromAnotherStepsResponse(t *testing.T) {
	s := newTasks(t)
	out, res := play(t, s, "", testCase("C", requestStep("Create task", "create"), requestStep("Start", "start ${Create task#Response#//*:taskResponse/text()}"),
		requestStep("Stop", "stop ${Create task#ResponseAsXml#declare namespace t='urn:tasks'; //t:taskResponse}"), propertiesStep("Late", "id", "${Create task#Response#//*:taskResponse/text()}"),
		requestStep("End", "end ${Late#id}")), "C")
	wantCalls(t, s, out, res, "/: create", "/: start 101", "/: stop 101", "/: end 101")
}

// A property of the test case and one of the project can have the same name: each reference means its own.
func TestPropertiesOfTheSameName(t *testing.T) {
	s := newTasks(t)
	out, res := play(t, s, props("user", "project", "Only", "p"), props("user", "suite")+testCase("C", props("user", "case"), propertiesStep("Step", "user", "step"),
		requestStep("R", "${#Project#user} ${#TestSuite#user} ${#TestCase#user} ${Step#user} ${#Project#only}")), "C")
	wantCalls(t, s, out, res, "/: project suite case step p")
}

func TestTransfersBetweenOtherPlaces(t *testing.T) {
	s := newTasks(t)
	out, res := play(t, s, "", testCase("C", props("a", "one", "b", "two"), propertiesStep("P", "x", "ex"),
		transferStep("Case to step", "", "#TestCase#", "a", "", "P", "x"), requestStep("R1", "${P#x}"),
		transferStep("To the endpoint", "", "P", "x", "", "R2", "Endpoint"), propertiesStep("Q", "url", s.URL+"/other"),
		transferStep("To the endpoint 2", "", "Q", "url", "", "R2", "Endpoint"), requestStep("R2", "two"),
		`<con:testStep type="transfer" name="Off" disabled="true"><con:config><con:transfers><con:sourceType>b</con:sourceType><con:sourceStep>#TestCase#</con:sourceStep><con:targetType>x</con:targetType><con:targetStep>P</con:targetStep></con:transfers></con:config></con:testStep>`,
		requestStep("R3", "${P#x}")), "C")
	wantCalls(t, s, out, res, "/: one", "/other: two", "/: one")
	if !strings.Contains(strings.Join(res.Warnings, "\n"), `"Off"`) {
		t.Errorf("a transfer that is off should be mentioned: %v", res.Warnings)
	}
}

// A called test case gets the values it is called with; run by itself it has its own.
func TestCalledCaseGetsItsValues(t *testing.T) {
	s := newTasks(t)
	parts := testCase("Login", props("user", "default", "role", "r"), requestStep("Do login", "${#TestCase#user} ${#TestCase#role}")) +
		testCase("Main", props("user", "mine"), `<con:testStep type="calltestcase" name="Call"><con:config><con:targetTestCase>id-Login</con:targetTestCase>`+props("user", "for ${#TestCase#user}")+`</con:config></con:testStep>`,
			requestStep("After", "${#TestCase#user}"))
	out, res := play(t, s, "", parts, "Main")
	wantCalls(t, s, out, res, "/: for mine r", "/: mine")
	out, res = play(t, s, "", parts, "Login")
	wantCalls(t, s, out, res, "/: default r")
}

func TestXQueryMatchOfSoapUI(t *testing.T) {
	s := newTasks(t)
	match := func(path, want string) string {
		return `<con:assertion type="XQuery Match"><con:configuration><path><![CDATA[` + path + `]]></path><content><![CDATA[` + want + `]]></content></con:configuration></con:assertion>`
	}
	out, res := play(t, s, "", testCase("C", requestStep("R", "123",
		match("count(*/*/*)", "<xml-fragment>1</xml-fragment>"),
		match(`<a xmlns:x="urn:tasks">{//x:taskResponse/text()}</a>`, `<a xmlns:x="urn:tasks">123</a>`),
		match(`<a><b>{//*:taskResponse/text()}</b></a>`, "<a>\n  <b>123</b>\n</a>"),
	)), "C")
	wantCalls(t, s, out, res, "/: 123")
	out, _ = play(t, s, "", testCase("C", requestStep("R", "123", match("<a>{//*:taskResponse/text()}</a>", "<a>124</a>"), match("<a>{//*:taskResponse/text()}</a>", "<b>123</b>"),
		match("count(//*:nothing)", "<xml-fragment>1</xml-fragment>"))), "C")
	for _, a := range out.Cases[0].Steps[0].Assertions {
		if a.Pass {
			t.Errorf("%s passed although it expects %s", a.Value, a.Expected)
		}
	}
}

func TestNotContainsWithOptions(t *testing.T) {
	s := newTasks(t)
	not := func(token, options string) string {
		return `<con:assertion type="Simple NotContains"><con:configuration><token><![CDATA[` + token + `]]></token>` + options + `</con:configuration></con:assertion>`
	}
	regex, icase := "<useRegEx>true</useRegEx>", "<ignoreCase>true</ignoreCase>"
	pass, _ := play(t, s, "", testCase("C", requestStep("R", "an Error 42\nhere", not("(?s).*Error 7.*", regex), not("WARNING", icase), not("ERROR", ""), not(".*Err'or\".*", regex+icase))), "C")
	fail, _ := play(t, s, "", testCase("C", requestStep("R", "an Error 42\nhere", not(`(?s).*Error \d+.*`, regex), not("ERROR", icase), not("(?s).*error.*", regex+icase))), "C")
	for _, a := range pass.Cases[0].Steps[0].Assertions {
		if !a.Pass {
			t.Errorf("%s should pass: %s", a.Value, a.Message)
		}
	}
	for _, a := range fail.Cases[0].Steps[0].Assertions {
		if a.Pass {
			t.Errorf("%s should fail", a.Value)
		}
	}
}

func TestGroovyValuesWithAnEquivalent(t *testing.T) {
	im := &importer{warn: map[string]bool{}}
	for in, want := range map[string]string{
		"${=java.util.UUID.randomUUID()}":            "${=uuid}",
		"${=java.util.UUID.randomUUID().toString()}": "${=uuid}",
		"${=UUID.randomUUID()}":                      "${=uuid}",
		"${=javax.xml.datatype.DatatypeFactory.newInstance().newXMLGregorianCalendar(GregorianCalendar.getInstance())}": "${=now}",
		"${=new Date().format(\"yyyy-MM-dd\")}":                   "${=date}",
		"${=new Date().format(\"yyyy-MM-dd'T'HH:mm:ss.SSS'Z'\")}": "${=now}",
	} {
		if got := im.expand(in, "x"); got != want {
			t.Errorf("%s became %s, want %s", in, got, want)
		}
	}
	if len(im.warnings) > 0 {
		t.Errorf("warnings: %v", im.warnings)
	}
	for _, in := range []string{"${=new Date().format('HH:mm')}", "${=(int)(Math.random()*10)}", "${=UUID.randomUUID().toString().replace('-','')}"} {
		if got := im.expand(in, "x "+in); got != in {
			t.Errorf("%s became %s", in, got)
		}
	}
	if len(im.warnings) != 3 {
		t.Errorf("warnings: %v", im.warnings)
	}
}

func TestRequestOptionsAreImported(t *testing.T) {
	setting := func(k, v string) string {
		return `<con:setting id="com.eviware.soapui.impl.wsdl.WsdlRequest@` + k + `">` + v + `</con:setting>`
	}
	call := `<con:call name="A" timeout="2500" outgoingWss="Sign it" sslKeystore="client.jks"><con:settings>` + setting("follow-redirects", "false") + setting("skip-soap-action", "true") + setting("entitize-properties", "true") +
		`</con:settings><con:encoding>iso-8859-1</con:encoding><con:description>What it is for</con:description><con:request>x</con:request></con:call><con:call name="B"><con:encoding>UTF-8</con:encoding></con:call><con:call name="C"><con:encoding>EUC-JP</con:encoding></con:call>`
	res, err := Convert([]byte(strings.Replace(fmt.Sprintf(soapuiProject, "", "http://x.invalid/", ""), `action="t"/>`, `action="t">`+call+`</con:operation>`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res.Projects[0].Project)
	var p suite.Project
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if o := p.Requests[0].Transport; o.Encoding != "iso-8859-1" || o.TimeoutSec != 3 || o.FollowRedirects == nil || *o.FollowRedirects || !o.SkipAction || !o.EscapeXML {
		t.Errorf("options: %+v", o)
	}
	for _, r := range p.Requests[1:] {
		if o := r.Transport; o.Encoding != "" || o.TimeoutSec != 0 || o.FollowRedirects != nil || o.SkipAction || o.EscapeXML {
			t.Errorf("options of %s: %+v", r.Name, o)
		}
	}
	joined := strings.Join(res.Warnings, "\n")
	for _, w := range []string{"Sign it", "client.jks", "euc-jp", "description"} {
		if !strings.Contains(joined, w) {
			t.Errorf("no warning about %s in:\n%s", w, joined)
		}
	}
}

// A suite that calls two WSDLs goes to the one that most of its requests belong to.
func TestSuiteOfTwoWSDLs(t *testing.T) {
	other := `<con:interface type="wsdl" name="Other" soapVersion="1_1" definition="http://other.invalid/?wsdl"><con:operation name="Task" action="o"/></con:interface>`
	first := strings.Replace(requestStep("First", "x"), "TaskSoap", "Other", 1)
	res, err := Convert([]byte(fmt.Sprintf(soapuiProject, other, "http://x.invalid/", `<con:testSuite name="S">`+testCase("C", first, requestStep("A", "a"), requestStep("B", "b"))+`</con:testSuite>`)))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range res.Projects {
		n := len(m.Project["suites"].([]any))
		if want := strings.Contains(m.Project["name"].(string), "TaskSoap"); (n == 1) != want {
			t.Errorf("%s has %d suites", m.Project["name"], n)
		}
	}
}

// A jump can go to a step that is no step of its own in SoapDeck: it goes on after it.
func TestJumpToAStepThatIsNotKept(t *testing.T) {
	s := newTasks(t)
	jump := `<con:testStep type="goto" name="Go"><con:config><con:condition><con:name>c</con:name><con:type>XPATH</con:type><con:expression>true()</con:expression><con:targetStep>Values</con:targetStep></con:condition></con:config></con:testStep>`
	out, res := play(t, s, "", testCase("C", requestStep("One", "1"), jump, requestStep("Skipped", "no"), propertiesStep("Values", "v", "x"), requestStep("Two", "2 ${Values#v}")), "C")
	wantCalls(t, s, out, res, "/: 1", "/: 2 x")
}

// SoapUI's Mock Response step waits for a call. Its checks are kept, and it works once the service calls ${callbackUrl}.
func TestMockResponseStepBecomesACallback(t *testing.T) {
	step := `<con:testStep type="mockresponse" name="Wait"><con:config><con:interface>TaskSoap</con:interface><con:operation>Task</con:operation><con:path>/x</con:path><con:port>8989</con:port><con:timeout>9000</con:timeout><con:response name="R"><con:responseContent>ok</con:responseContent></con:response>` +
		`<con:assertion type="XPath Match"><con:configuration><path>//done/text()</path><content>${Values#id}</content></con:configuration></con:assertion><con:assertion type="Schema Compliance"/></con:config></con:testStep>`
	s := newTasks(t)
	out, res := play(t, s, "", testCase("C", requestStep("One", "1"), step, propertiesStep("Values", "id", "7")), "C")
	wantCalls(t, s, out, res, "/: 1")

	b, _ := json.Marshal(map[string]any{"projects": []any{res.Projects[0].Project}})
	var ws suite.Workspace
	if err := json.Unmarshal(b, &ws); err != nil {
		t.Fatal(err)
	}
	p := &ws.Projects[0]
	steps := p.Suites[0].Cases[0].Steps
	wait := &steps[len(steps)-1]
	if wait.Type != "callback" || !wait.Disabled || wait.TimeoutMs != 9000 || len(wait.Assertions) != 1 || !strings.Contains(strings.Join(res.Warnings, "\n"), "${callbackUrl}") {
		t.Fatalf("step %+v, warnings %v", wait, res.Warnings)
	}
	for id, pass := range map[string]bool{"7": true, "8": false} {
		service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			to := regexp.MustCompile(`<m>(.*)</m>`).FindStringSubmatch(string(b))[1]
			if resp, err := http.Post(to, "text/xml", strings.NewReader("<e><done>"+id+"</done></e>")); err == nil {
				resp.Body.Close()
			}
			fmt.Fprint(w, "<ok/>")
		}))
		wait.Disabled = false
		p.Requests[0].Endpoint, p.Requests[0].Body = service.URL, "<m>${callbackUrl}</m>"
		out, err := suite.Run(context.Background(), &ws, p.ID, "S", suite.Options{})
		service.Close()
		if err != nil || out.OK() != pass {
			t.Errorf("callback with %s: %v %+v", id, err, out)
		}
	}
}
