package suite

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

// A suite that tests nothing must not look like one that passed: a pipeline would stay green.
func TestSuiteWithNothingToRun(t *testing.T) {
	wait := Step{ID: "s", Type: "delay"}
	off := wait
	off.Disabled = true
	for name, tc := range map[string]struct {
		cases []Case
		only  string
		fails bool
	}{
		"no cases":                   {nil, "", true},
		"only disabled cases":        {[]Case{{ID: "a", Name: "A", Disabled: true, Steps: []Step{wait}}}, "", true},
		"no steps":                   {[]Case{{ID: "a", Name: "A"}}, "", true},
		"only disabled steps":        {[]Case{{ID: "a", Name: "A", Steps: []Step{off}}}, "", true},
		"the chosen case is empty":   {[]Case{{ID: "a", Name: "A"}, {ID: "b", Name: "B", Steps: []Step{wait}}}, "A", true},
		"one empty case and another": {[]Case{{ID: "a", Name: "A"}, {ID: "b", Name: "B", Steps: []Step{wait}}}, "", false},
		"a disabled case, chosen":    {[]Case{{ID: "a", Name: "A", Disabled: true, Steps: []Step{wait}}}, "A", false},
	} {
		ws := &Workspace{Projects: []Project{{ID: "p", Name: "P", Suites: []Suite{{ID: "su", Name: "Smoke", Cases: tc.cases}}}}}
		res, err := Run(context.Background(), ws, "p", "su", Options{CaseID: tc.only})
		if (err != nil) != tc.fails {
			t.Errorf("%s: %+v, %v", name, res, err)
		}
		if err != nil && !strings.Contains(err.Error(), "Smoke") {
			t.Errorf("%s: the message does not name the suite: %v", name, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ws := &Workspace{Projects: []Project{{ID: "p", Name: "P", Suites: []Suite{{ID: "su", Name: "Smoke", Cases: []Case{{ID: "b", Name: "B", Steps: []Step{wait}}}}}}}}
	if _, err := Run(ctx, ws, "p", "su", Options{}); err != nil {
		t.Errorf("a cancelled run: %v", err)
	}
}

func check1(t *testing.T, typ, value, body string, ms int64) AssertionResult {
	t.Helper()
	return EvalAssertions([]Assertion{{Type: typ, Value: value}}, &soapclient.Response{Status: 200, Body: body, DurationMs: ms}, nil)[0]
}

func TestTimeLimitMustBeANumber(t *testing.T) {
	for value, want := range map[string]struct {
		ms   int64
		pass bool
	}{
		"100": {100, true}, " 100 ": {100, true}, "99": {100, false}, "1.5": {1, true}, "0.5": {1, false}, "1e3": {900, true}, "abc": {0, false}, "": {0, false}, "100ms": {5, false}, "NaN": {0, false}, "-1": {0, false}, "${limit}": {0, false},
	} {
		got := check1(t, "maxTime", value, "", want.ms)
		if got.Pass != want.pass {
			t.Errorf("limit %q after %d ms: %+v", value, want.ms, got)
		}
		if strings.ContainsAny(value, "abc${") && !strings.Contains(got.Message, "not a number") {
			t.Errorf("limit %q: %s", value, got.Message)
		}
	}
}

func TestElementCheck(t *testing.T) {
	const body = `<?xml version="1.0" encoding="ISO-8859-1"?><SOAP-ENV:Envelope xmlns:SOAP-ENV="x"><!-- <Old>1</Old> <m:Old/> --><SOAP-ENV:Body><my.ns:Result a="&lt;Attr>"/><b><![CDATA[<InCdata>x</InCdata>]]></b><m:A-B.c xmlns:m="m">1</m:A-B.c><žena/></SOAP-ENV:Body></SOAP-ENV:Envelope>`
	for name, want := range map[string]bool{"Envelope": true, "SOAP-ENV:Envelope": true, "Result": true, "my.ns:Result": true, "b": true, "A-B.c": true, "žena": true,
		"x:Result": false, "Old": false, "InCdata": false, "Attr": false, "B": false, "c": false, "Env": false, "": false, "Resul.": false} {
		if got := check1(t, "element", name, body, 0); got.Pass != want {
			t.Errorf("%q: %+v", name, got)
		}
	}
	for body, want := range map[string]bool{`<html><br><p>a & b<Result></html>`: true, `<a <b><Result>1</Result>`: true, `not XML`: false, ``: false} {
		if got := check1(t, "element", "Result", body, 0); got.Pass != want {
			t.Errorf("%q: %+v", body, got)
		}
	}
}

func TestXPathAllWithEmptyMatches(t *testing.T) {
	for _, tc := range []struct {
		doc, expr string
		want      []string
	}{
		{"<r><a/></r>", "//a", []string{""}}, {"<r><a/><a/></r>", "//a", []string{"", ""}}, {"<r><a/><a>1</a><a/></r>", "//a", []string{"", "1", ""}},
		{"<r/>", "//a", []string{}}, {"<r><a>1</a><a>2</a></r>", "//a", []string{"1", "2"}}, {"<r/>", "(1, 'x', '')", []string{"1", "x", ""}},
	} {
		got, err := xpathAll(tc.doc, tc.expr)
		if err != nil || fmt.Sprintf("%q", got) != fmt.Sprintf("%q", tc.want) {
			t.Errorf("%s in %s: %q, %v", tc.expr, tc.doc, got, err)
		}
	}
}

func TestAddressingWithSeveralRelations(t *testing.T) {
	msg := func(headers string) string {
		return `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:a="http://www.w3.org/2005/08/addressing"><s:Header>` + headers + `</s:Header><s:Body/></s:Envelope>`
	}
	sent := msg(`<a:MessageID>urn:1</a:MessageID>`)
	for name, tc := range map[string]struct {
		headers string
		pass    bool
	}{
		"one":                       {`<a:Action>r</a:Action><a:RelatesTo>urn:1</a:RelatesTo>`, true},
		"two":                       {`<a:Action>r</a:Action><a:RelatesTo RelationshipType="urn:other">urn:0</a:RelatesTo><a:RelatesTo>urn:1</a:RelatesTo>`, true},
		"two, the other way round":  {`<a:Action>r</a:Action><a:RelatesTo RelationshipType="http://www.w3.org/2005/08/addressing/reply"> urn:1 </a:RelatesTo><a:RelatesTo RelationshipType="urn:other">urn:0</a:RelatesTo>`, true},
		"only another relationship": {`<a:Action>r</a:Action><a:RelatesTo RelationshipType="urn:other">urn:1</a:RelatesTo>`, false},
		"another message":           {`<a:Action>r</a:Action><a:RelatesTo>urn:2</a:RelatesTo><a:RelatesTo>urn:3</a:RelatesTo>`, false},
		"none":                      {`<a:Action>r</a:Action>`, false},
		"two actions":               {`<a:Action>r</a:Action><a:Action>r</a:Action><a:RelatesTo>urn:1</a:RelatesTo>`, false},
	} {
		if ok, m := checkAddressing(sent, msg(tc.headers), ""); ok != tc.pass {
			t.Errorf("%s: %v %s", name, ok, m)
		}
	}
}

// The WSDL of a service behind a proxy or with a client certificate needs the same connection as the service.
func TestSchemaCheckUsesTheConnection(t *testing.T) {
	wsdlText, err := os.ReadFile("../../testdata/calc.wsdl")
	if err != nil {
		t.Fatal(err)
	}
	xsd, err := os.ReadFile("../../testdata/common.xsd")
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, _ := url.Parse(r.RequestURI); u == nil || u.Host != "wsdl.test.invalid" {
			http.Error(w, "not asked as a proxy", 400)
			return
		}
		switch {
		case r.Method == "POST":
			w.Header().Set("Content-Type", "text/xml")
			fmt.Fprint(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`)
		case strings.HasSuffix(r.URL.Path, ".xsd"):
			_, _ = w.Write(xsd)
		default:
			asked++
			_, _ = w.Write(wsdlText)
		}
	}))
	defer proxy.Close()
	ws := &Workspace{Envs: []Env{{ID: "e", Name: "E", Vars: map[string]string{"proxy": proxy.URL}}}, Profiles: []Profile{{ID: "pr", Proxy: "${proxy}"}},
		Projects: []Project{{ID: "p", Name: "P", ProfileID: "pr", Source: "http://wsdl.test.invalid/a/calc.wsdl",
			Requests: []SavedRequest{{ID: "r", Name: "Add", Endpoint: "http://wsdl.test.invalid/svc", Body: "<x/>", OpKey: "CalcService/CalcSoap11/Add", Assertions: []Assertion{{Type: "schema"}}}},
			Suites:   []Suite{{ID: "su", Name: "S", Cases: []Case{{ID: "c", Name: "C", Steps: []Step{{ID: "s", Type: "request", RequestID: "r"}}}}}}}}}
	res, err := Run(context.Background(), ws, "p", "su", Options{EnvID: "e"})
	if err != nil {
		t.Fatal(err)
	}
	if asked == 0 || strings.Contains(res.Cases[0].Steps[0].Assertions[0].Message, "could not load") {
		t.Errorf("the WSDL was asked for %d times through the proxy: %+v", asked, res.Cases[0].Steps[0])
	}
}
