package soapui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/wsdl"
)

const head = `<con:soapui-project xmlns:con="http://eviware.com/soapui/config" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" name="P">`

func convert(t *testing.T, xml string) *Result {
	t.Helper()
	res, err := Convert([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// SoapUI writes the password type as an attribute of the request and the time to live as a setting.
func TestWSSecurityLoginsAreNotSentAsBasic(t *testing.T) {
	call := func(attrs, settings, creds, endpoint string) string {
		return head + `<con:interface type="wsdl" name="B" definition="http://x/b.wsdl" soapVersion="1_1"><con:operation name="Op" action="">
<con:call name="Mine" ` + attrs + `><con:settings>` + settings + `</con:settings><con:endpoint>` + endpoint + `</con:endpoint><con:request>&lt;a/></con:request><con:credentials>` + creds + `</con:credentials></con:call></con:operation></con:interface>
<con:endpointStrategy xsi:type="con:DefaultEndpointStrategy">
<con:endpoint mode="COMPLEMENT" username="shared" password="pw" wssType="PasswordText" wssTimeToLive="60">http://x/fill</con:endpoint>
<con:endpoint mode="OVERRIDE" username="shared" password="pw" wssType="PasswordDigest">http://x/replace</con:endpoint>
<con:endpoint mode="COPY" username="shared" password="pw">http://x/copy</con:endpoint>
<con:endpoint mode="COMPLEMENT">http://x/plain</con:endpoint>
</con:endpointStrategy></con:soapui-project>`
	}
	login := `<con:username>ana</con:username><con:password>s3</con:password><con:authType>Global HTTP Settings</con:authType>`
	ttl := `<con:setting id="com.eviware.soapui.impl.wsdl.WsdlRequest@wss-time-to-live">300</con:setting>`
	for _, c := range []struct {
		name, attrs, settings, creds, endpoint string
		auth, user, passType                   string
		ttl                                    int
	}{
		{"text", `wssPasswordType="PasswordText"`, "", login, "http://x/plain", "none", "ana", "text", 0},
		{"digest and a time to live", `wssPasswordType="PasswordDigest"`, ttl, login, "http://x/plain", "none", "ana", "digest", 300},
		{"only a time to live", ``, ttl, "", "http://x/plain", "none", "", "", 300},
		{"none", `wssPasswordType="None"`, "", login, "http://x/plain", "basic", "ana", "", 0},
		{"Basic", ``, "", login, "http://x/plain", "basic", "ana", "", 0},
		{"from the endpoint", ``, "", "", "http://x/fill", "none", "shared", "text", 60},
		{"the endpoint fills what is missing", ``, "", login, "http://x/fill", "none", "ana", "text", 60},
		{"the endpoint goes first", ``, "", login, "http://x/replace", "none", "shared", "digest", 0},
		{"copied from the endpoint", `wssPasswordType="PasswordText"`, "", login, "http://x/copy", "basic", "shared", "", 0},
	} {
		r := reqByName(convert(t, call(c.attrs, c.settings, c.creds, c.endpoint)).Projects[0].Project, "Mine")
		auth, sec := r["auth"].(map[string]any), r["security"].(map[string]any)
		if auth["type"] != c.auth {
			t.Errorf("%s: HTTP login %v, want %s", c.name, auth, c.auth)
		}
		if c.auth == "basic" && (auth["username"] != c.user || sec["usernameToken"] == true) {
			t.Errorf("%s: %v, security %v", c.name, auth, sec)
		}
		if c.passType != "" && (sec["usernameToken"] != true || sec["username"] != c.user || sec["passwordType"] != c.passType || sec["nonce"] != true || sec["created"] != true) {
			t.Errorf("%s: security %v", c.name, sec)
		}
		if got, _ := sec["ttlSeconds"].(int); got != c.ttl || sec["timestamp"] != (c.ttl > 0) {
			t.Errorf("%s: timestamp %v, %v seconds, want %d", c.name, sec["timestamp"], sec["ttlSeconds"], c.ttl)
		}
	}
}

// The documents SoapUI keeps refer to each other the way the originals did.
func TestSavedWSDLsKeepTheirSchemas(t *testing.T) {
	doc := func(url, kind, content string) string {
		return `<con:part><con:url>` + url + `</con:url><con:content><![CDATA[` + content + `]]></con:content><con:type>` + kind + `</con:type></con:part>`
	}
	const wsdlNS, xsdNS = "http://schemas.xmlsoap.org/wsdl/", "http://www.w3.org/2001/XMLSchema"
	main := func(ref string) string {
		return `<?xml version="1.0" encoding="ISO-8859-1"?><w:definitions xmlns:w="` + wsdlNS + `" xmlns:s="http://schemas.xmlsoap.org/wsdl/soap/" xmlns:t="urn:t" targetNamespace="urn:t">
<w:types><x:schema xmlns:x="` + xsdNS + `"><x:import namespace="urn:t"
   schemaLocation="` + ref + `"/></x:schema></w:types>
<w:message name="M"><w:part name="p" element="t:Müller"/></w:message>
<w:portType name="PT"><w:operation name="Op"><w:input message="t:M"/></w:operation></w:portType>
<w:binding name="B" type="t:PT"><s:binding transport="http://schemas.xmlsoap.org/soap/http"/><w:operation name="Op"><s:operation soapAction=""/><w:input><s:body use="literal"/></w:input></w:operation></w:binding>
<w:service name="S"><w:port name="P" binding="t:B"><s:address location="http://x/s"/></w:port></w:service></w:definitions>`
	}
	types := func(ref string) string {
		return `<schema xmlns="` + xsdNS + `" xmlns:t="urn:t" targetNamespace="urn:t"><include schemaLocation='` + ref + `'/><element name="Müller" type="t:Kind"/></schema>`
	}
	kind := `<schema xmlns="` + xsdNS + `" targetNamespace="urn:t"><simpleType name="Kind"><restriction base="string"><enumeration value="FromTheLastFile"/></restriction></simpleType></schema>`
	for name, c := range map[string][5]string{ // WSDL, its reference, the types, their reference, the last file
		"Windows paths":            {`C:\work\wsdl\shop.wsdl`, `..\xsd\types.xsd`, `C:\work\xsd\types.xsd`, `common/kind.xsd`, `C:\work\xsd\common\kind.xsd`},
		"Windows paths, / in refs": {`C:\work\wsdl\shop.wsdl`, `../xsd/types.xsd`, `C:\work\xsd\types.xsd`, `Common/Kind.xsd`, `C:\work\xsd\common\kind.xsd`},
		"file addresses":           {`file:/C:/work/wsdl/shop.wsdl`, `../my%20xsd/types.xsd`, `file:/C:/work/my%20xsd/types.xsd`, `./kind.xsd`, `file:/C:/work/my%20xsd/kind.xsd`},
		"unix paths":               {`file:/home/ana/wsdl/shop.wsdl`, `/home/ana/xsd/types.xsd`, `/home/ana/xsd/types.xsd`, `file:///home/ana/kind.xsd`, `file:/home/ana/kind.xsd`},
		"relative parts":           {`wsdl\shop.wsdl`, `../xsd/types.xsd`, `xsd\types.xsd`, `kind.xsd`, `xsd\kind.xsd`},
		"the same name twice":      {`http://x/wsdl/shop.wsdl`, `../a/types.xsd`, `http://x/a/types.xsd`, `../b/Types.xsd`, `http://x/b/Types.xsd`},
		"addresses with a query":   {`http://x/svc/shop?wsdl`, `shop?xsd=1&amp;v=2`, `http://x/svc/shop?xsd=1&amp;v=2`, `/svc/shop?xsd=2`, `http://x/svc/shop?xsd=2`},
		"only a query":             {`http://x/svc/shop?wsdl`, `?xsd=1`, `http://x/svc/shop?xsd=1`, `?xsd=2`, `http://x/svc/shop?xsd=2`},
	} {
		t.Run(name, func(t *testing.T) {
			res := convert(t, head+`<con:interface type="wsdl" name="B" definition="x" soapVersion="1_1"><con:definitionCache type="TEXT" rootPart="`+c[0]+`">`+
				doc(c[0], wsdlNS, main(c[1]))+doc(c[2], xsdNS, types(c[3]))+doc(c[4], xsdNS, kind)+
				`</con:definitionCache><con:operation name="Op" action=""/></con:interface></con:soapui-project>`)
			m, dir := res.Projects[0], t.TempDir()
			lower := map[string]bool{}
			for n, content := range m.Files {
				if lower[strings.ToLower(n)] || filepath.Dir(n) != "wsdl" {
					t.Errorf("file name %q", n)
				}
				lower[strings.ToLower(n)] = true
				p := filepath.Join(dir, filepath.FromSlash(n))
				_ = os.MkdirAll(filepath.Dir(p), 0o755)
				if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			d, err := wsdl.Load(filepath.Join(dir, filepath.FromSlash(m.Project["source"].(string))), nil)
			if err != nil {
				t.Fatalf("%v\n%v", err, keys(m.Files))
			}
			if body := d.Services[0].Ports[0].Operations[0].Request; !strings.Contains(body, "Müller") || !strings.Contains(body, "FromTheLastFile") {
				t.Errorf("sample:\n%s", body)
			}
			if len(res.Warnings) > 0 {
				t.Errorf("warnings: %v", res.Warnings)
			}
		})
	}

	res := convert(t, head+`<con:interface type="wsdl" name="B" definition="x" soapVersion="1_1"><con:definitionCache type="TEXT" rootPart="C:\w\shop.wsdl">`+
		doc(`C:\w\shop.wsdl`, wsdlNS, main(`gone.xsd`))+`</con:definitionCache></con:interface></con:soapui-project>`)
	if w := strings.Join(res.Warnings, "\n"); !strings.Contains(w, "gone.xsd") {
		t.Errorf("no warning about a schema that is not in the project: %v", w)
	}
}

func suiteXML(caseBody, more string) string {
	return head + `<con:interface type="wsdl" name="B" definition="http://x/b.wsdl" soapVersion="1_1"><con:operation name="Op" action=""/></con:interface>
<con:testSuite name="S"><con:properties/><con:testCase name="C">` + caseBody + `</con:testCase></con:testSuite>` + more + `</con:soapui-project>`
}

func step(body, assertions string) string {
	return `<con:testStep type="request" name="R"><con:config xsi:type="con:RequestStep"><con:interface>B</con:interface><con:operation>Op</con:operation><con:request name="R"><con:endpoint>http://x/s</con:endpoint><con:request><![CDATA[` + body + `]]></con:request>` + assertions + `</con:request></con:config></con:testStep>`
}

func TestWSAddressingChecksAreImported(t *testing.T) {
	check := func(id, conf string) (string, string) {
		res := convert(t, suiteXML(step("<a/>", `<con:assertion type="`+id+`"><con:configuration>`+conf+`</con:configuration></con:assertion>`), ""))
		st := res.Projects[0].Project["suites"].([]any)[0].(map[string]any)["cases"].([]any)[0].(map[string]any)["steps"].([]any)[0].(map[string]any)
		out := ""
		for _, a := range st["assertions"].([]any) {
			m := a.(map[string]any)
			out += m["type"].(string) + ":" + m["value"].(string)
		}
		return out, strings.Join(res.Warnings, "\n")
	}
	got, warn := check("WS-A Response Assertion", `<asertWsaAction>true</asertWsaAction><asertWsaTo>false</asertWsaTo><asertWsaRelatesTo>true</asertWsaRelatesTo><assertReplyToRefParams>false</assertReplyToRefParams>`)
	if got != "wsa:" || !strings.Contains(warn, "any reply action") || strings.Contains(warn, "wsa:To") {
		t.Errorf("the usual check: %q, %s", got, warn)
	}
	got, warn = check("WS-A Response Assertion", `<asertWsaTo>true</asertWsaTo><assertFaultToRefParams>true</assertFaultToRefParams>`)
	if got != "wsa:" || !strings.Contains(warn, "wsa:To") || !strings.Contains(warn, "reference parameters") {
		t.Errorf("a check with more options: %q, %s", got, warn)
	}
}

func TestLoadAndSecurityTestsAreMentioned(t *testing.T) {
	res := convert(t, suiteXML(step("<a/>", "")+`<con:loadTest name="Soak"/><con:loadTest name="Peak"/><con:securityTest name="Injections"/>`, ""))
	w := strings.Join(res.Warnings, "\n")
	for _, want := range []string{`"Soak"`, `"Peak"`, `"Injections"`, `"C"`} {
		if !strings.Contains(w, want) {
			t.Errorf("no warning about %s in %q", want, w)
		}
	}
}

// ${#Global#x}, ${#Env#x} and ${#System#x} are values of the computer SoapUI ran on, not of the project.
func TestValuesFromOutsideTheProject(t *testing.T) {
	res := convert(t, suiteXML(`<con:properties><con:property><con:name>copy</con:name><con:value>${#Project#user}</con:value></con:property></con:properties>`+
		step(`<a>${#Global#token} ${#Env#HOME} ${#System#user.name} ${#Global#user} ${#Project#user}</a>`, ""),
		`<con:properties><con:property><con:name>user</con:name><con:value>ana</con:value></con:property></con:properties>`))
	body := reqByName(res.Projects[0].Project, "C › R")["body"]
	if body != `<a>${token} ${HOME} ${user.name} ${global_user} ${user}</a>` {
		t.Errorf("the project's own user must not stand in for the global one: %s", body)
	}
	w := strings.Join(res.Warnings, "\n")
	for _, want := range []string{"${token}", "${HOME}", "${user.name}", "${global_user}"} {
		if !strings.Contains(w, want) {
			t.Errorf("no warning about %s in %q", want, w)
		}
	}
	set := res.Projects[0].Project["suites"].([]any)[0].(map[string]any)["cases"].([]any)[0].(map[string]any)["steps"].([]any)[0].(map[string]any)["set"].([]any)
	if v := set[0].(map[string]any)["v"]; v != "${user}" {
		t.Errorf("a property made of another one: %v", v)
	}
}

func TestSavedWSDLOfASecondInterface(t *testing.T) {
	res := convert(t, head+`<con:interface type="wsdl" name="A" definition="http://x/s?wsdl" soapVersion="1_1"><con:definitionCache/></con:interface>
<con:interface type="wsdl" name="B" definition="http://x/s?wsdl" soapVersion="1_2"><con:definitionCache type="TEXT" rootPart="http://x/s?wsdl"><con:part><con:url>http://x/s?wsdl</con:url><con:content>&lt;d/></con:content><con:type>http://schemas.xmlsoap.org/wsdl/</con:type></con:part></con:definitionCache></con:interface></con:soapui-project>`)
	if m := res.Projects[0]; len(res.Projects) != 1 || m.Project["source"] != "wsdl/s-wsdl.wsdl" || m.Files["wsdl/s-wsdl.wsdl"] != "<d/>" {
		t.Errorf("source %v, files %v", m.Project["source"], m.Files)
	}
}

// SoapUI on Windows writes a line end as \r, spelled out, and a line break. It is not part of a message.
func TestWindowsLineEndsAreNotText(t *testing.T) {
	body := "<a>\\r\n   <b>?</b>\\r\n</a>"
	res := convert(t, head+`<con:interface type="wsdl" name="B" definition="http://x/b.wsdl" soapVersion="1_1"><con:operation name="Op" action="">
<con:call name="Mine"><con:endpoint>http://x/</con:endpoint><con:request><![CDATA[`+body+`]]></con:request></con:call>
<con:call name="Escaped"><con:endpoint>http://x/</con:endpoint><con:request>`+strings.ReplaceAll(body, "<", "&lt;")+`</con:request></con:call>
<con:call name="Own"><con:endpoint>http://x/</con:endpoint><con:request><![CDATA[<a>C:\reports \r\n</a>]]></con:request></con:call></con:operation></con:interface></con:soapui-project>`)
	for name, want := range map[string]string{
		"Mine": "<a>\n   <b>?</b>\n</a>", "Escaped": "<a>\n   <b>?</b>\n</a>",
		"Own": `<a>C:\reports \r\n</a>`, // somebody's own backslashes stay
	} {
		if got := reqByName(res.Projects[0].Project, name)["body"]; got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	b, err := json.Marshal(convert(t, suiteXML(step(body, ""), "")))
	if err != nil || strings.Contains(string(b), `\\r`) || !strings.Contains(string(b), `\n   `) {
		t.Errorf("a test step: %v %s", err, b)
	}
}
