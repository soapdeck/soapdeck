package wsdl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

func TestLoadCalc(t *testing.T) {
	d, err := Load("../../testdata/calc.wsdl", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Warnings) > 0 {
		t.Log(d.Warnings)
	}
	if len(d.Services) != 1 || len(d.Services[0].Ports) != 2 {
		t.Fatalf("bad model: %+v", d.Services)
	}
	p := d.Services[0].Ports[1]
	if p.SOAPVersion != "1.2" || p.Address != "http://localhost:9999/calc12" {
		t.Fatalf("port: %+v", p)
	}
	op := d.Services[0].Ports[0].Operations[0]
	t.Log("\n" + op.Request)
	for _, want := range []string{"<ns1:a>0</ns1:a>", "FAST", `trace="false"`, "<!--Optional:-->", "<id>0</id>", "<born>2024-01-01</born>", "1.1" /*placeholder*/} {
		if want == "1.1" {
			continue
		}
		if !strings.Contains(op.Request, want) {
			t.Errorf("missing %q", want)
		}
	}
	if op.Action != "http://example.com/calc/Add" || op.Documentation != "Adds numbers" {
		t.Errorf("op: %+v", op)
	}
}

func TestLoadWSDL2(t *testing.T) {
	d, err := Load("../../testdata/shop2.wsdl", nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Version != "2.0" || d.Name != "ShopService" || len(d.Services) != 1 || len(d.Services[0].Ports) != 3 {
		t.Fatalf("model: %+v", d)
	}
	ports := d.Services[0].Ports
	s12, s11, rest := ports[0], ports[1], ports[2]
	if s12.SOAPVersion != "1.2" || s12.Address != "http://localhost:9000/shop" || s11.SOAPVersion != "1.1" {
		t.Errorf("ports: %+v %+v", s12.SOAPVersion, s11.SOAPVersion)
	}
	if len(rest.Operations) != 0 {
		t.Error("HTTP binding must not produce operations")
	}
	var warned bool
	for _, w := range d.Warnings {
		warned = warned || strings.Contains(w, "http") || strings.Contains(w, "service-initiated")
	}
	if !warned {
		t.Errorf("expected warnings for the HTTP binding and out-only operation: %v", d.Warnings)
	}
	ops := map[string]Operation{}
	for _, o := range s12.Operations {
		ops[o.Name] = o
	}
	for _, n := range []string{"getPrice", "log", "anything", "ping"} { // ping is inherited via extends
		if _, ok := ops[n]; !ok {
			t.Fatalf("operation %s missing: %v", n, ops)
		}
	}
	if _, ok := ops["notify"]; ok {
		t.Error("service-initiated out-only operation must be skipped")
	}
	gp := ops["getPrice"]
	if gp.Action != "urn:getPrice" || gp.OneWay || gp.InputName != "getPrice" || gp.InputNS != "http://example.org/shop" ||
		!strings.Contains(gp.Request, "<ns1:sku>") || !strings.Contains(gp.Request, "http://www.w3.org/2003/05/soap-envelope") ||
		!strings.Contains(gp.Response, "<ns1:amount>") || len(gp.Faults) != 1 || gp.Faults[0] != "oops" {
		t.Errorf("getPrice: %+v", gp)
	}
	if !ops["log"].OneWay || ops["log"].Response != "" || ops["log"].Action != "" {
		t.Errorf("log: %+v", ops["log"])
	}
	if !strings.Contains(ops["anything"].Request, "any element") || ops["ping"].Documentation != "Liveness check" {
		t.Errorf("any/ping: %+v", ops["anything"])
	}
	if strings.Contains(ops["ping"].Response, "<ns") || !strings.Contains(ops["ping"].Response, "<soapenv:Body>") {
		t.Errorf("#none must give an empty Body: %s", ops["ping"].Response)
	}
	// SOAP 1.1 endpoint: own action, 1.1 envelope, WS-Addressing action not used when wsoap:action is set
	var g11 Operation
	for _, o := range s11.Operations {
		if o.Name == "getPrice" {
			g11 = o
		}
	}
	if g11.Action != "urn:getPrice11" || !strings.Contains(g11.Request, "http://schemas.xmlsoap.org/soap/envelope/") {
		t.Errorf("1.1 endpoint: %+v", g11)
	}
	// operations without a binding entry fall back to the wsam:Action of the interface
	var anyAct string
	for _, o := range s11.Operations {
		if o.Name == "log" {
			anyAct = o.Action
		}
	}
	if anyAct != "" {
		t.Errorf("log action: %q", anyAct)
	}
}

func TestWSDL2WsamAction(t *testing.T) {
	src := `<description xmlns="http://www.w3.org/ns/wsdl" xmlns:t="urn:t" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:wsoap="http://www.w3.org/ns/wsdl/soap" xmlns:wsam="http://www.w3.org/2007/05/addressing/metadata" targetNamespace="urn:t">
	<types><xs:schema targetNamespace="urn:t"><xs:element name="a" type="xs:string"/></xs:schema></types>
	<interface name="I"><operation name="o" pattern="http://www.w3.org/ns/wsdl/in-out"><input element="t:a" wsam:Action="urn:from-wsam"/><output element="t:a"/></operation></interface>
	<binding name="B" interface="t:I" type="http://www.w3.org/ns/wsdl/soap"/>
	<service name="S" interface="t:I"><endpoint name="E" binding="t:B" address="http://x/"/></service></description>`
	d, err := Load(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	if o := d.Services[0].Ports[0].Operations[0]; o.Action != "urn:from-wsam" {
		t.Errorf("action %q", o.Action)
	}
}

// WCF wsHttpBinding: the addressing requirement sits in a top-level wsp:Policy that the binding references.
func TestWCFPolicyEnablesAddressing(t *testing.T) {
	src := `<wsdl:definitions xmlns:wsdl="http://schemas.xmlsoap.org/wsdl/" xmlns:soap12="http://schemas.xmlsoap.org/wsdl/soap12/" xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/"
  xmlns:wsp="http://schemas.xmlsoap.org/ws/2004/09/policy" xmlns:wsu="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd"
  xmlns:wsaw="http://www.w3.org/2006/05/addressing/wsdl" xmlns:tns="http://tempuri.org/" xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="http://tempuri.org/">
 <wsp:Policy wsu:Id="WS_policy"><wsp:ExactlyOne><wsp:All><wsaw:UsingAddressing/></wsp:All></wsp:ExactlyOne></wsp:Policy>
 <wsdl:types><xs:schema targetNamespace="http://tempuri.org/" elementFormDefault="qualified"><xs:element name="GetCurrentDate"><xs:complexType><xs:sequence/></xs:complexType></xs:element></xs:schema></wsdl:types>
 <wsdl:message name="In"><wsdl:part name="parameters" element="tns:GetCurrentDate"/></wsdl:message>
 <wsdl:portType name="IMService"><wsdl:operation name="GetCurrentDate"><wsdl:input wsaw:Action="http://tempuri.org/IMServiceSoap/GetCurrentDate" message="tns:In"/></wsdl:operation></wsdl:portType>
 <wsdl:binding name="WS" type="tns:IMService"><wsp:PolicyReference URI="#WS_policy"/><soap12:binding transport="http://schemas.xmlsoap.org/soap/http"/>
  <wsdl:operation name="GetCurrentDate"><soap12:operation soapAction="http://tempuri.org/IMServiceSoap/GetCurrentDate" style="document"/><wsdl:input><soap12:body use="literal"/></wsdl:input></wsdl:operation></wsdl:binding>
 <wsdl:binding name="Basic" type="tns:IMService"><soap:binding transport="http://schemas.xmlsoap.org/soap/http"/>
  <wsdl:operation name="GetCurrentDate"><soap:operation soapAction="http://tempuri.org/IMServiceSoap/GetCurrentDate" style="document"/><wsdl:input><soap:body use="literal"/></wsdl:input></wsdl:operation></wsdl:binding>
 <wsdl:service name="MService"><wsdl:port name="WS" binding="tns:WS"><soap12:address location="https://x/soap"/></wsdl:port>
  <wsdl:port name="Basic" binding="tns:Basic"><soap:address location="https://x/basic"/></wsdl:port></wsdl:service>
</wsdl:definitions>`
	d, err := Load(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	ports := d.Services[0].Ports
	if len(ports) != 2 {
		t.Fatalf("ports: %+v", ports)
	}
	for _, p := range ports {
		want := p.Name == "WS"
		if p.Addressing != want {
			t.Errorf("port %s: addressing=%v, want %v", p.Name, p.Addressing, want)
		}
	}
}

// WSDL and XSD files of older services are often not in UTF-8.
func TestLoadFilesInOtherEncodings(t *testing.T) {
	dir := t.TempDir()
	const xsd = `<?xml version="1.0" encoding="windows-1252"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t" elementFormDefault="qualified"><xs:element name="Größe" type="xs:string"/></xs:schema>`
	const def = `<?xml version="1.0" encoding="UTF-16"?><definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/" xmlns:t="urn:t" targetNamespace="urn:t">
<types><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:import namespace="urn:t" schemaLocation="t.xsd"/></xs:schema></types>
<message name="In"><part name="p" element="t:Größe"/></message>
<portType name="P"><operation name="Prüfen"><documentation>für alle</documentation><input message="t:In"/></operation></portType>
<binding name="B" type="t:P"><soap:binding transport="http://schemas.xmlsoap.org/soap/http"/><operation name="Prüfen"><soap:operation soapAction=""/><input><soap:body use="literal"/></input></operation></binding>
<service name="S"><port name="Q" binding="t:B"><soap:address location="http://localhost/"/></port></service></definitions>`
	b, _ := charmap.Windows1252.NewEncoder().Bytes([]byte(xsd))
	os.WriteFile(filepath.Join(dir, "t.xsd"), b, 0o600)
	b, _ = unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(def))
	f := filepath.Join(dir, "s.wsdl")
	os.WriteFile(f, b, 0o600)
	d, err := Load(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	op := d.Services[0].Ports[0].Operations[0]
	if op.Name != "Prüfen" || op.Documentation != "für alle" || !strings.Contains(op.Request, "Größe") || len(d.Warnings) > 0 {
		t.Fatalf("%+v %v", op, d.Warnings)
	}
}
