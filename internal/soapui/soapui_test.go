package soapui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/beevik/etree"

	"github.com/soapdeck/soapdeck/internal/projfile"
	"github.com/soapdeck/soapdeck/internal/soapclient"
	"github.com/soapdeck/soapdeck/internal/suite"
	"github.com/soapdeck/soapdeck/internal/wsdl"
)

func load(t *testing.T) *Result {
	t.Helper()
	b, err := os.ReadFile("../../testdata/soapui/calc-soapui-project.xml")
	if err != nil {
		t.Fatal(err)
	}
	if !Is(b) {
		t.Fatal("fixture not recognised as SoapUI")
	}
	res, err := Convert(b)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func reqByName(p map[string]any, name string) map[string]any {
	for _, r := range p["requests"].([]any) {
		if m := r.(map[string]any); m["name"] == name {
			return m
		}
	}
	return nil
}

func TestConvertSoapUIProject(t *testing.T) {
	res := load(t)
	if len(res.Projects) != 1 {
		t.Fatalf("one WSDL should make one project, got %d", len(res.Projects))
	}
	m := res.Projects[0]
	p := m.Project
	if p["name"] != "Calculator" || p["source"] != "wsdl/svc-wsdl.wsdl" {
		t.Fatalf("name/source: %v %v", p["name"], p["source"])
	}
	if !strings.Contains(m.Files["wsdl/svc-wsdl.wsdl"], `schemaLocation="common.xsd"`) || m.Files["wsdl/common.xsd"] == "" {
		t.Fatalf("cached WSDL not made self-contained: files %v", keys(m.Files))
	}

	add := reqByName(p, "Add")
	if add == nil || add["soapVersion"] != "1.1" || add["action"] != "http://example.com/calc/Add" {
		t.Fatalf("Add request: %v", add)
	}
	if !strings.Contains(add["body"].(string), "<calc:a>${left}</calc:a>") {
		t.Errorf("property expansion not converted: %s", add["body"])
	}
	if h := add["headers"].([]any); len(h) != 1 || h[0].(map[string]any)["v"] != "${tenant}" {
		t.Errorf("headers: %v", h)
	}
	if a := add["auth"].(map[string]any); a["type"] != "basic" || a["username"] != "api-user" || a["password"] != "s3cret" {
		t.Errorf("auth: %v", a)
	}
	sec := reqByName(p, "Secured")
	if sec == nil {
		t.Fatal("second call missing")
	}
	s := sec["security"].(map[string]any)
	if s["usernameToken"] != true || s["passwordType"] != "digest" || s["addressing"] != true || sec["auth"].(map[string]any)["type"] != "none" {
		t.Errorf("WS-Security / addressing: %v auth %v", s, sec["auth"])
	}
	var soap12 map[string]any
	for _, r := range p["requests"].([]any) {
		if r.(map[string]any)["soapVersion"] == "1.2" {
			soap12 = r.(map[string]any)
		}
	}
	if soap12 == nil || soap12["opKey"] != "CalcService/CalcSoap12/Add" || soap12["opHint"] != nil {
		t.Fatalf("SOAP 1.2 interface: %v", soap12)
	}

	// the suite, through SoapDeck's typed model
	b, _ := json.Marshal(p)
	var proj suite.Project
	if err := json.Unmarshal(b, &proj); err != nil {
		t.Fatal(err)
	}
	if len(proj.Suites) != 1 || len(proj.Suites[0].Cases) != 1 {
		t.Fatalf("suites: %+v", proj.Suites)
	}
	if vars := proj.Suites[0].Vars; vars == nil || len(vars) != 0 {
		t.Fatalf("suite without properties must encode vars as an empty array, got %#v", vars)
	}
	c := proj.Suites[0].Cases[0]
	if c.Name != "Add works" || c.ContinueOnFail {
		t.Errorf("case: %+v", c)
	}
	types := []string{}
	for _, st := range c.Steps {
		types = append(types, st.Type)
	}
	if strings.Join(types, ",") != "set,request,delay,script" { // the Groovy step arrives as a disabled Script step
		t.Fatalf("step types: %v", types)
	}
	req := c.Steps[1]
	got := []string{}
	for _, a := range req.Assertions {
		got = append(got, a.Type+":"+a.Value)
	}
	want := "soap:|status:200|contains:result|xpath://ns1:AddResponse/ns1:result = 42|noFault:|maxTime:500|schema:"
	if strings.Join(got, "|") != want {
		t.Errorf("assertions:\n got %s\nwant %s", strings.Join(got, "|"), want)
	}
	if len(req.Extract) != 1 || req.Extract[0].Var != "sum" || req.Extract[0].Expr != "//ns1:result" {
		t.Errorf("property transfer as extraction: %+v", req.Extract)
	}
	if c.Steps[2].DelayMs != 250 {
		t.Errorf("delay: %d", c.Steps[2].DelayMs)
	}
	stepReq := reqByName(p, "Add works › Add 40+2")
	if stepReq == nil || stepReq["id"] != req.RequestID || stepReq["endpoint"] != "${host}/svc" {
		t.Fatalf("test step request: %v", stepReq)
	}

	if len(res.Envs) != 1 || res.Envs[0]["vars"].(map[string]any)["tenant"] != "acme" {
		t.Errorf("project properties: %v", res.Envs)
	}
	var groovy map[string]any
	for _, c := range p["suites"].([]any)[0].(map[string]any)["cases"].([]any) {
		for _, st := range c.(map[string]any)["steps"].([]any) {
			if m := st.(map[string]any); m["name"] == "Log it" {
				groovy = m
			}
		}
	}
	if groovy == nil || groovy["type"] != "script" || groovy["disabled"] != true || !strings.Contains(groovy["script"].(string), "log.info context.expand") || !strings.Contains(groovy["script"].(string), "fail('Not ported") {
		t.Errorf("Groovy step should become a disabled Script step keeping the code: %v", groovy)
	}
	joined := strings.Join(res.Warnings, "\n")
	for _, w := range []string{"Groovy script"} {
		if !strings.Contains(joined, w) {
			t.Errorf("missing warning about %s in:\n%s", w, joined)
		}
	}
}

// The imported project's cached WSDL must load offline, through a project folder, and the request must match an operation.
func TestImportedWSDLLoadsOffline(t *testing.T) {
	res := load(t)
	dir := t.TempDir()
	if err := projfile.WriteDir(dir, res.Projects[0]); err != nil {
		t.Fatal(err)
	}
	back, err := projfile.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := wsdl.Load(back.Project["source"].(string), nil)
	if err != nil {
		t.Fatalf("load cached WSDL: %v (source %v)", err, back.Project["source"])
	}
	found := false
	for _, s := range d.Services {
		for _, p := range s.Ports {
			if p.Binding == "CalcSoap12" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("binding CalcSoap12 not found in %s", filepath.Base(d.Source))
	}
}

func keys(m map[string]string) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	return k
}

func TestRejectsOtherFiles(t *testing.T) {
	if _, err := Convert([]byte(`<foo/>`)); err == nil {
		t.Fatal("accepted a non-SoapUI file")
	}
	if _, err := Convert([]byte(`<con:soapui-project xmlns:con="http://eviware.com/soapui/config" name="x"><con:encryptedContent>abc</con:encryptedContent></con:soapui-project>`)); err == nil || !strings.Contains(err.Error(), "password") {
		t.Fatalf("encrypted project: %v", err)
	}
}

func TestBareHeaderEntryAndDuplicateNames(t *testing.T) {
	im := &importer{warn: map[string]bool{}}
	h := im.headers(`<entry key="Authorization" value="Bearer x" xmlns="http://eviware.com/soapui/config"/>`, "r")
	if len(h) != 1 || h[0].(map[string]any)["k"] != "Authorization" {
		t.Fatalf("bare entry: %v", h)
	}
	h = im.headers(`<xml-fragment xmlns:con="http://eviware.com/soapui/config"><con:entry key="A" value="1"/><con:entry key="B" value="2"/></xml-fragment>`, "r")
	if len(h) != 2 {
		t.Fatalf("fragment: %v", h)
	}
	if len(im.headers(`<xml-fragment/>`, "r")) != 0 {
		t.Fatal("empty fragment")
	}
	res := load(t)
	seen := map[string]bool{}
	for _, r := range res.Projects[0].Project["requests"].([]any) {
		n := r.(map[string]any)["name"].(string)
		if seen[n] {
			t.Errorf("duplicate request name %q", n)
		}
		seen[n] = true
	}
}

const mockXML = `<con:mockService id="m1" port="8089" path="/mockCalc" host="localhost" name="Calc mock" bindToHostOnly="true" xmlns:con="http://eviware.com/soapui/config"><con:settings/><con:properties/>
<con:mockOperation name="Add" id="mo1" interface="CalcSoap" operation="Add"><con:settings/><con:defaultResponse>Other</con:defaultResponse><con:dispatchStyle>QUERY_MATCH</con:dispatchStyle>
<con:response name="Forty" id="r1" httpResponseStatus="200"><con:settings><con:setting id="com.eviware.soapui.impl.wsdl.mock.WsdlMockResponse@response-headers">&lt;xml-fragment xmlns:con="http://eviware.com/soapui/config">&lt;con:entry key="X-Mock" value="yes"/>&lt;/xml-fragment></con:setting></con:settings><con:responseContent><![CDATA[<r>42 for ${#MockResponse#x}</r>]]></con:responseContent></con:response>
<con:response name="Other" id="r2" httpResponseStatus="500"><con:settings/><con:responseContent><![CDATA[<fault/>]]></con:responseContent></con:response>
<con:dispatchConfig xsi:type="con:MockOperationQueryMatchDispatch" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><con:query><con:name>a is 40</con:name><con:query>declare namespace calc='http://example.com/calc'; //calc:Add/calc:a</con:query><con:match>40</con:match><con:response>Forty</con:response></con:query></con:dispatchConfig>
</con:mockOperation></con:mockService>`

func TestImportDispatchAndFlow(t *testing.T) {
	b, err := os.ReadFile("../../testdata/soapui/calc-soapui-project.xml")
	if err != nil {
		t.Fatal(err)
	}
	mock := strings.Replace(mockXML, "QUERY_MATCH</con:dispatchStyle>", "XPATH</con:dispatchStyle><con:script>//*:Name</con:script>", 1)
	mock = mock[:strings.Index(mock, "<con:dispatchConfig")] + "</con:mockOperation></con:mockService>"
	cases := `<con:testCase id="entry" name="Entry"><con:testStep name="jump" type="goto"><con:config><con:condition><con:expression>true()</con:expression><con:targetStep>call</con:targetStep></con:condition></con:config></con:testStep><con:testStep name="call" type="calltestcase"><con:config><con:targetTestCase>nested</con:targetTestCase></con:config></con:testStep></con:testCase><con:testCase id="nested" name="Nested"/>`
	res, err := Convert([]byte(strings.Replace(string(b), "</con:testSuite><con:properties>", cases+"</con:testSuite>"+mock+"<con:properties>", 1)))
	if err != nil {
		t.Fatal(err)
	}
	project := res.Projects[0].Project
	op := project["mock"].(map[string]any)["ops"].(map[string]any)["CalcService/CalcSoap/Add"].(map[string]any)
	if op["dispatch"] != "xpath" || op["expression"] != "//*:Name" {
		t.Fatal(op)
	}
	data, _ := json.Marshal(project)
	var p suite.Project
	if err = json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	cs := p.Suites[0].Cases
	steps := cs[len(cs)-2].Steps
	if steps[0].Branches[0].Target != steps[1].ID || steps[1].CaseID != cs[len(cs)-1].ID {
		t.Fatal(steps)
	}
}

func TestImportMockService(t *testing.T) {
	b, _ := os.ReadFile("../../testdata/soapui/calc-soapui-project.xml")
	b = []byte(strings.Replace(string(b), "</con:testSuite><con:properties>", "</con:testSuite>"+mockXML+"<con:properties>", 1))
	res, err := Convert(b)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := res.Projects[0].Project["mock"].(map[string]any)
	if m == nil || m["port"] != 8089 || m["path"] != "/mockCalc" || m["portKey"] != "CalcService/CalcSoap" {
		t.Fatalf("mock settings: %v", m)
	}
	op := m["ops"].(map[string]any)["CalcService/CalcSoap/Add"].(map[string]any)
	rs := op["responses"].([]any)
	if op["dispatch"] != "match" || len(rs) != 2 {
		t.Fatalf("operation: %v", op)
	}
	first, def := rs[0].(map[string]any), rs[1].(map[string]any)
	if first["name"] != "Forty" || first["matchType"] != "xpath" || def["name"] != "Other" || def["matchType"] != "" || def["status"] != 500 {
		t.Fatalf("responses: %v", rs)
	}
	if !strings.Contains(first["matchValue"].(string), "//calc:Add/calc:a") || first["expected"] != "40" {
		t.Errorf("query match: %v", first)
	}
	if first["headers"].(map[string]any)["X-Mock"] != "yes" || first["body"] != "<r>42 for ${x}</r>" {
		t.Errorf("response: %v", first)
	}
}

// SoapUI's type names say the opposite of the labels its users see: "SOAP Fault Assertion" is the check that the answer
// is not a fault.
func TestFaultAssertionsKeepTheirMeaning(t *testing.T) {
	src := `<con:soapui-project xmlns:con="http://eviware.com/soapui/config" name="P">
	  <con:interface type="wsdl" name="B" definition="http://x/b.wsdl" soapVersion="1_1"><con:operation name="Op" action=""/></con:interface>
	  <con:testSuite name="S"><con:testCase name="C"><con:testStep type="request" name="Call"><con:config><con:interface>B</con:interface><con:operation>Op</con:operation>
	    <con:request name="Call"><con:endpoint>http://x/</con:endpoint><con:request>&lt;a/></con:request>
	      <con:assertion type="SOAP Fault Assertion" name="Not SOAP Fault"/><con:assertion type="Not SOAP Fault Assertion" name="SOAP Fault"/>
	    </con:request></con:config></con:testStep></con:testCase></con:testSuite></con:soapui-project>`
	res, err := Convert([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res.Projects[0].Project)
	var p suite.Project
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range p.Suites[0].Cases[0].Steps[0].Assertions {
		got = append(got, a.Type)
	}
	if strings.Join(got, " ") != "noFault fault" {
		t.Errorf("Not SOAP Fault, SOAP Fault: got %v", got)
	}
}

// XPath Match compares the result of an expression with a text. The imported check must give SoapUI's answer, also when
// the expression is a condition whose result is true or false.
func TestXPathMatchKeepsItsMeaning(t *testing.T) {
	const body = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><n:r xmlns:n="urn:n"><n:v>7</n:v><n:v>8</n:v><n:ok>true</n:ok></n:r></s:Body></s:Envelope>`
	for _, c := range []struct {
		path, content string
		pass          bool
	}{
		{"//n1:v", "7", true}, {"//n1:v", "8", false}, {"//n1:v[2]", "8", true}, {"//n1:ok", "true", true}, {"count(//n1:v)", "2", true}, {"count(//n1:v)", "3", false},
		{"exists(//n1:v)", "true", true}, {"exists(//n1:nosuch)", "true", false}, {"exists(//n1:nosuch)", "false", true},
		{"count(//n1:v) > 1", "true", true}, {"count(//n1:v) > 1", "false", false}, {"//n1:v = 7.0 and //n1:ok = 'true'", "true", true}, {"//n1:v = 9", "false", true}, {"string(//n1:ok)", "false", false},
	} {
		doc := etree.NewDocument()
		req := doc.CreateElement("request")
		a := req.CreateElement("assertion")
		a.CreateAttr("type", "XPath Match")
		cfg := a.CreateElement("configuration")
		cfg.CreateElement("path").SetText("declare namespace n1='urn:n';\n" + c.path)
		cfg.CreateElement("content").SetText(c.content)
		im := &importer{warn: map[string]bool{}}
		out := im.assertions(req, "step")
		if len(out) != 1 || len(im.warn) != 0 {
			t.Fatalf("%s: %v, warnings %v", c.path, out, im.warn)
		}
		value := out[0].(map[string]any)["value"].(string)
		res := suite.EvalAssertions([]suite.Assertion{{Type: "xpath", Value: value}}, &soapclient.Response{Status: 200, Body: body}, nil)
		if res[0].Pass != c.pass {
			t.Errorf("%s with content %s became %q: pass %v, want %v: %s", c.path, c.content, value, res[0].Pass, c.pass, res[0].Message)
		}
	}
}
