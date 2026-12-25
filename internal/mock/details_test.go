package mock

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/wsdl"
	"github.com/soapdeck/soapdeck/internal/xmldom"
)

func start(t *testing.T, cfg Config) (url string) {
	t.Helper()
	mg := NewManager()
	t.Cleanup(mg.StopAll)
	cfg.ID = "m"
	st, err := mg.Start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return st.URL
}

func ask(t *testing.T, method, url, action, contentType, body string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if action != "" {
		req.Header.Set("SOAPAction", `"`+action+`"`)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("the connection was dropped: %v", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

const query11 = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Header>%</s:Header><s:Body><Query xmlns="urn:x"><a>1</a></Query></s:Body></s:Envelope>`

func TestOperationsWithTheSameElementAreToldApartByAction(t *testing.T) {
	route := func(op, action, ns string) Route {
		return Route{OpKey: op, Action: action, InputNS: ns, InputName: "Query", Responses: []Response{{Body: "<" + op + "/>"}}}
	}
	url := start(t, Config{Routes: []Route{route("Wrong", "urn:b", "urn:other"), route("A", "urn:a", "urn:x"), route("B", "urn:b", "urn:x"), route("C", "", "urn:x")}})
	env12Body := strings.Replace(query11, env11, env12, 1)
	for name, c := range map[string][4]string{
		"first":         {"urn:a", "", query11, "<A/>"},
		"second":        {"urn:b", "", query11, "<B/>"},
		"SOAP 1.2":      {"", `application/soap+xml; charset=utf-8; action="urn:b"`, env12Body, "<B/>"},
		"WS-Addressing": {"", "", strings.Replace(query11, "%", `<w:Action xmlns:w="http://www.w3.org/2005/08/addressing"> urn:b </w:Action>`, 1), "<B/>"},
		"unknown":       {"urn:zzz", "", query11, "<A/>"},
		"none":          {"", "", query11, "<A/>"},
	} {
		if _, got := ask(t, "POST", url, c[0], c[1], strings.Replace(c[2], "%", "", 1)); got != c[3] {
			t.Errorf("%s: %s, not %s", name, got, c[3])
		}
	}
}

func TestOwnContentTypeOfAResponse(t *testing.T) {
	for _, c := range []struct{ own, want, body string }{
		{"", "text/xml; charset=utf-8", "<a>é</a>"},
		{"application/xml", "application/xml", "<a>é</a>"},
		{"text/xml; charset=ISO-8859-1", "text/xml; charset=ISO-8859-1", "<a>\xe9</a>"},
		{"text/xml; charset=nonsense", "text/xml; charset=nonsense", "<a>é</a>"},
	} {
		h := map[string]string{"X-Own": "1", "content-length": "3"}
		if c.own != "" {
			h["content-type"] = c.own
		}
		url := start(t, Config{Routes: []Route{{InputName: "Query", Responses: []Response{{Body: "<a>é</a>", Headers: h}}}}})
		r, got := ask(t, "POST", url, "", "", strings.Replace(query11, "%", "", 1))
		if r.Header.Get("Content-Type") != c.want || got != c.body || r.Header.Get("X-Own") != "1" {
			t.Errorf("%q: %q with %q", c.own, got, r.Header)
		}
	}
}

func TestCopiedValuesKeepTheReplyValid(t *testing.T) {
	url := start(t, Config{Routes: []Route{{InputName: "Query", Responses: []Response{{Body: `<r a="${req.a}" b='${req.a}'>${req.a}</r>`}}}}})
	_, got := ask(t, "POST", url, "", "", `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Query><a>5" x='1' &lt;b&gt; &amp;amp; one&#xD;two</a></Query></s:Body></s:Envelope>`)
	n, err := xmldom.Parse(strings.NewReader(got))
	const want = "5\" x='1' <b> &amp; one\rtwo"
	if err != nil || n.Attr("a") != want || n.Attr("b") != want || n.Text != want || len(n.Attrs) != 2 {
		t.Errorf("%v: %s", err, got)
	}
}

func TestStatusCodesThatDoNotExist(t *testing.T) {
	for st, want := range map[int]int{0: 200, 202: 202, 299: 299, 599: 599, 99: 500, 100: 500, 199: 500, 1000: 500, -5: 500, 1 << 40: 500} {
		url := start(t, Config{Routes: []Route{{InputName: "Query", Responses: []Response{{Name: "R", Status: st, Body: "<a/>"}}}}})
		r, got := ask(t, "POST", url, "", "", strings.Replace(query11, "%", "", 1))
		if r.StatusCode != want || (want == 500) != strings.Contains(got, "HTTP status") {
			t.Errorf("%d: %d %s", st, r.StatusCode, got)
		}
	}
}

func TestMockServesItsWSDL(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"main.wsdl": `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="urn:t" targetNamespace="urn:t">
<import namespace="urn:t" location="sub/parts.wsdl"/><types><xs:schema targetNamespace="urn:t"><xs:include schemaLocation="types.xsd"/><xs:import namespace="urn:gone" schemaLocation="gone.xsd"/></xs:schema></types>
<service name="S"><port name="P" binding="t:B"><soap:address location="https://real.example/orders?tenant=7"/></port></service></definitions>`,
		"parts.wsdl": `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/" xmlns:t="urn:t" targetNamespace="urn:t"><import namespace="urn:t" location="../main.wsdl"/>
<message name="In"><part name="p" element="t:Query"/></message><portType name="PT"><operation name="Query"><input message="t:In"/></operation></portType>
<binding name="B" type="t:PT"><soap:binding transport="http://schemas.xmlsoap.org/soap/http"/><operation name="Query"><soap:operation soapAction="urn:q"/><input><soap:body use="literal"/></input></operation></binding></definitions>`,
		"types.xsd": `<?xml version="1.0" encoding="ISO-8859-1"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t"><!-- M` + "\xfc" + `ller --><xs:element name="Query" type="xs:string"/></xs:schema>`,
	} {
		if name == "parts.wsdl" {
			name = filepath.Join("sub", name)
			_ = os.Mkdir(filepath.Join(dir, "sub"), 0o700)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pasted, _ := os.ReadFile("../../testdata/calc.wsdl")
	for name, src := range map[string]string{"files": filepath.Join(dir, "main.wsdl"), "pasted": strings.ReplaceAll(string(pasted), "common.xsd", filepath.ToSlash(filepath.Join("..", "..", "testdata", "common.xsd"))), "WSDL 2.0": "../../testdata/shop2.wsdl"} {
		loads, pub := 0, &wsdl.Publisher{}
		url := start(t, Config{Path: "/orders", WSDL: func() (*wsdl.Published, error) {
			return pub.Get(src, func() (*http.Client, error) { loads++; return nil, nil })
		}, Routes: []Route{{InputName: "Query", Responses: []Response{{Body: "<a/>"}}}}})
		before, err := wsdl.Load(src, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{"?wsdl", "?WSDL", "?singleWsdl"} {
			d, err := wsdl.Load(url+q, nil)
			if err != nil {
				t.Fatalf("%s%s: %v", name, q, err)
			}
			if q != "?wsdl" {
				continue
			}
			if len(d.Services) != len(before.Services) || len(d.Documents) != len(before.Documents) {
				t.Errorf("%s: %d services in %v, not as in %v", name, len(d.Services), d.Documents, before.Documents)
			}
			for si, s := range d.Services {
				for pi, p := range s.Ports {
					if p.Address != url || len(p.Operations) != len(before.Services[si].Ports[pi].Operations) || (len(p.Operations) > 0 && p.Operations[0].Request != before.Services[si].Ports[pi].Operations[0].Request) {
						t.Errorf("%s: port %s at %s", name, p.Name, p.Address)
					}
				}
			}
		}
		if loads != 1 {
			t.Errorf("%s: the WSDL was read %d times", name, loads)
		}
		r, text := ask(t, "GET", url+"?wsdl", "", "", "")
		if r.Header.Get("Content-Type") != "text/xml; charset=utf-8" || strings.Contains(text, "real.example") || strings.Contains(text, dir) {
			t.Errorf("%s: %s %s", name, r.Header, text)
		}
		for _, bad := range []string{"?wsdl=99", "?wsdl=-1", "?wsdl=x", "?xsd"} {
			if r, _ := ask(t, "GET", url+bad, "", "", ""); r.StatusCode != 404 {
				t.Errorf("%s%s: %d", name, bad, r.StatusCode)
			}
		}
		if r, _ := ask(t, "GET", strings.TrimSuffix(url, "/orders")+"/else?wsdl", "", "", ""); r.StatusCode != 404 {
			t.Errorf("another path: %d", r.StatusCode)
		}
	}
	for name, f := range map[string]func() (*wsdl.Published, error){"none": nil, "error": func() (*wsdl.Published, error) { return nil, errors.New("cannot read " + dir) }} {
		r, text := ask(t, "GET", start(t, Config{WSDL: f})+"?wsdl", "", "", "")
		if r.StatusCode != 404 || strings.Contains(text, dir) {
			t.Errorf("%s: %d %s", name, r.StatusCode, text)
		}
	}
	if r, text := ask(t, "GET", start(t, Config{}), "", "", ""); r.StatusCode != 200 || !strings.Contains(text, "POST SOAP requests") {
		t.Errorf("%d %s", r.StatusCode, text)
	}
}

func TestRequestThatIsNotXMLGetsAFault(t *testing.T) {
	mg := NewManager()
	defer mg.StopAll()
	st, err := mg.Start(Config{ID: "m"})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"", "not xml", "<a>"} {
		if r, text := ask(t, "POST", st.URL, "", "text/xml", body); r.StatusCode != 400 || !strings.Contains(text, "not well-formed XML") {
			t.Errorf("%q: %d %s", body, r.StatusCode, text)
		}
	}
	if n := len(mg.Log("m", false)); n != 3 {
		t.Errorf("%d requests in the log", n)
	}
}

// With one port there is nothing to choose, so a mock keeps working after the port got another name in the WSDL.
func TestRenamedPortOfAWSDLWithOnePort(t *testing.T) {
	d, err := wsdl.Load("../../testdata/calc.wsdl", nil)
	if err != nil {
		t.Fatal(err)
	}
	d.Services[0].Ports = d.Services[0].Ports[:1]
	cfg, err := FromProject("p", []byte(`{"portKey":"CalcService/OldName"}`), d)
	if err != nil || len(cfg.Routes) != 1 || cfg.Routes[0].OpKey != "CalcService/CalcSoap/Add" {
		t.Errorf("%v %+v", err, cfg.Routes)
	}
}
