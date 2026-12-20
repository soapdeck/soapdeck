package wsdl

import (
	"strings"
	"testing"
)

const calcReq = `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:c="http://example.com/calc">
<soapenv:Body><c:Add trace="true"><c:a>1</c:a><c:b>2</c:b>%s<c:mode>FAST</c:mode><c:tags>x</c:tags><c:tags>y</c:tags>
<c:who><id>7</id><name>Ann</name><born>1990-01-02</born></c:who></c:Add></soapenv:Body></soapenv:Envelope>`

func TestSchemaComplianceCalc(t *testing.T) {
	s, err := LoadSchema("../../testdata/calc.wsdl", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	check := func(name, env string, request bool, want ...string) {
		t.Helper()
		errs, err := s.Validate("CalcSoap", "Add", env, request)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		joined := strings.Join(errs, "\n")
		if len(want) == 0 && len(errs) > 0 {
			t.Errorf("%s: expected valid, got:\n%s", name, joined)
		}
		for _, w := range want {
			if !strings.Contains(joined, w) {
				t.Errorf("%s: expected a problem mentioning %q, got:\n%s", name, w, joined)
			}
		}
	}
	ok := strings.Replace(calcReq, "%s", "", 1)
	check("valid request", ok, true)
	check("optional element present", strings.Replace(calcReq, "%s", "<c:note>hi</c:note>", 1), true)
	check("bad int", strings.Replace(ok, "<c:a>1</c:a>", "<c:a>one</c:a>", 1), true, `"one" is not a valid xs:int`)
	check("int out of range", strings.Replace(ok, "<c:a>1</c:a>", "<c:a>99999999999</c:a>", 1), true, "xs:int")
	check("missing element", strings.Replace(ok, "<c:b>2</c:b>", "", 1), true, "unexpected element mode (expected b)")
	check("wrong order", strings.Replace(ok, "<c:a>1</c:a><c:b>2</c:b>", "<c:b>2</c:b><c:a>1</c:a>", 1), true, "unexpected element b")
	check("enum", strings.Replace(ok, "FAST", "MEDIUM", 1), true, `"MEDIUM" is not one of FAST, SLOW`)
	check("required attribute", strings.Replace(ok, ` trace="true"`, "", 1), true, "missing required attribute trace")
	check("bad attribute value", strings.Replace(ok, `trace="true"`, `trace="yes"`, 1), true, "xs:boolean")
	check("unexpected attribute", strings.Replace(ok, `trace="true"`, `trace="true" extra="1"`, 1), true, "unexpected attribute extra")
	check("unqualified local element of the other schema", strings.Replace(ok, "<name>Ann</name>", "<c:name>Ann</c:name>", 1), true, "unexpected element name")
	check("extension base content first", strings.Replace(ok, "<id>7</id><name>Ann</name>", "<name>Ann</name><id>7</id>", 1), true, "unexpected element name")
	check("bad date in extension", strings.Replace(ok, "1990-01-02", "02.01.1990", 1), true, "xs:date")
	check("missing trailing element", strings.Replace(ok, "<c:who><id>7</id><name>Ann</name><born>1990-01-02</born></c:who>", "", 1), true, "missing element tags or who")
	check("wrong root", strings.Replace(strings.Replace(ok, "c:Add ", "c:Sub ", 1), "</c:Add>", "</c:Sub>", 1), true, "expected element {http://example.com/calc}Add")

	resp := `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><AddResponse xmlns="http://example.com/calc"><result>%s</result></AddResponse></s:Body></s:Envelope>`
	check("valid response", strings.Replace(resp, "%s", "3", 1), false)
	check("bad response", strings.Replace(resp, "%s", "3.5", 1), false, "xs:int")
	check("fault accepted", `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Server</faultcode><faultstring>x</faultstring></s:Fault></s:Body></s:Envelope>`, false)
	check("not soap", `<foo/>`, false, "not a SOAP Envelope")
	if _, err := s.Validate("Nope", "Add", ok, true); err == nil {
		t.Error("unknown binding accepted")
	}
}

// Every sample SoapDeck generates must comply with its own WSDL.
func TestSamplesComply(t *testing.T) {
	for _, src := range []string{"../../testdata/calc.wsdl", "../../testdata/shop2.wsdl"} {
		d, err := Load(src, nil)
		if err != nil {
			t.Fatal(err)
		}
		if d.Version == "2.0" {
			continue // validation covers WSDL 1.1 bindings
		}
		s, err := LoadSchema(src, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, sv := range d.Services {
			for _, p := range sv.Ports {
				for _, o := range p.Operations {
					for _, dir := range []struct {
						env string
						req bool
					}{{o.Request, true}, {o.Response, false}} {
						if dir.env == "" {
							continue
						}
						errs, err := s.Validate(p.Binding, o.Name, dir.env, dir.req)
						if err != nil || len(errs) > 0 {
							t.Errorf("%s %s/%s request=%v: %v %v\n%s", src, p.Binding, o.Name, dir.req, err, errs, dir.env)
						}
					}
				}
			}
		}
	}
}
