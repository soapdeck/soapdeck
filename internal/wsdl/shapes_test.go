package wsdl

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// service writes a WSDL with one document operation Op, whose types, messages and binding input can be chosen.
func service(types, messages, input string) string {
	if messages == "" {
		messages = `<message name="In"><part name="body" element="t:Root"/></message>`
	}
	if input == "" {
		input = `<soap:body use="literal"/>`
	}
	return `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/" xmlns:mime="http://schemas.xmlsoap.org/wsdl/mime/" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="urn:t" xmlns:u="urn:u" targetNamespace="urn:t">
<types>` + types + `</types>` + messages + `
<portType name="PT"><operation name="Op"><input message="t:In"/></operation></portType>
<binding name="B" type="t:PT"><soap:binding style="document" transport="http://schemas.xmlsoap.org/soap/http"/><operation name="Op"><soap:operation soapAction="urn:op"/><input>` + input + `</input></operation></binding>
<service name="S"><port name="P" binding="t:B"><soap:address location="http://localhost/x"/></port></service></definitions>`
}

// loadText loads a WSDL and returns its operation and a check of requests against it.
func loadText(t *testing.T, text string) (Operation, func(env string) []string) {
	t.Helper()
	d, err := Load(text, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Warnings) > 0 {
		t.Errorf("warnings: %v", d.Warnings)
	}
	s, err := LoadSchema(text, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	return d.Services[0].Ports[0].Operations[0], func(env string) []string {
		errs, err := s.Validate("B", "Op", env, true)
		if err != nil {
			t.Fatal(err)
		}
		return errs
	}
}

func inFolder(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "service.wsdl")
}

func TestEndlessImportsStop(t *testing.T) {
	var asked atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := asked.Add(1)
		if r.URL.Path == "/schemas" {
			fmt.Fprintf(w, `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:%d"><xs:import namespace="urn:x" schemaLocation="/schemas?%d"/></xs:schema>`, n, n)
			return
		}
		next := fmt.Sprintf(`<import namespace="urn:x" location="/wsdl?%d"/>`, n)
		if r.URL.RawQuery == "xsd" {
			next = `<types><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="/schemas"/></xs:schema></types>`
		}
		fmt.Fprintf(w, `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/">%s</definitions>`, next)
	}))
	defer srv.Close()
	for _, q := range []string{"", "xsd"} {
		asked.Store(0)
		done := make(chan error, 1)
		go func() { _, err := Load(srv.URL+"/wsdl?"+q, nil); done <- err }()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "documents") {
				t.Errorf("%q: %v after %d documents", q, err, asked.Load())
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%q: still loading after %d documents", q, asked.Load())
		}
	}
}

func TestTypeThatContainsItselfGivesASmallSample(t *testing.T) {
	inner := ""
	for _, n := range strings.Fields("a b c d e f g h") {
		inner += `<xs:element name="` + n + `"><xs:complexType><xs:sequence><xs:element ref="t:Root"/></xs:sequence></xs:complexType></xs:element>`
	}
	many := ""
	for i := range 20 { // no type contains itself here, but each has two of the next one
		many += fmt.Sprintf(`<xs:complexType name="T%d"><xs:sequence><xs:element name="l" type="t:T%d"/><xs:element name="r" type="t:T%d"/></xs:sequence></xs:complexType>`, i, i+1, i+1)
	}
	many += `<xs:complexType name="T20"><xs:sequence><xs:element name="v" type="xs:int"/></xs:sequence></xs:complexType>`
	for name, types := range map[string]string{
		"by reference": `<xs:element name="Root"><xs:complexType><xs:sequence>` + inner + `</xs:sequence></xs:complexType></xs:element>`,
		"doubling":     many + `<xs:element name="Root" type="t:T0"/>`,
		"wide": `<xs:element name="Root"><xs:complexType><xs:sequence>` + strings.Repeat(`<xs:element name="w" type="t:W"/>`, 300) + `</xs:sequence></xs:complexType></xs:element><xs:complexType name="W"><xs:sequence>` +
			strings.Repeat(`<xs:element name="x"><xs:complexType><xs:sequence>`+strings.Repeat(`<xs:element name="y" type="xs:int"/>`, 100)+`</xs:sequence></xs:complexType></xs:element>`, 100) + `</xs:sequence></xs:complexType>`,
	} {
		start := time.Now()
		op, _ := loadText(t, service(`<xs:schema targetNamespace="urn:t">`+types+`</xs:schema>`, "", ""))
		if len(op.Request) > 500_000 || op.InputName != "Root" || strings.Contains(op.Request, "shortened") == (name == "by reference") {
			t.Errorf("%s: a sample of %d bytes for a WSDL of %d, root %q", name, len(op.Request), len(types), op.InputName)
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("%s: took %s", name, d)
		}
	}
	op, check := loadText(t, service(`<xs:schema targetNamespace="urn:t"><xs:element name="Root"><xs:complexType><xs:sequence><xs:element name="n" type="xs:int"/><xs:element ref="t:Root" minOccurs="0"/></xs:sequence></xs:complexType></xs:element></xs:schema>`, "", ""))
	if errs := check(op.Request); len(errs) > 0 || strings.Count(op.Request, "<n>") != 1 {
		t.Errorf("an optional element inside itself is left out: %v\n%s", errs, op.Request)
	}
}

// An XSD without a namespace takes the one of each schema that includes it.
func TestSchemaWithoutANamespaceServesEveryNamespace(t *testing.T) {
	src := inFolder(t, map[string]string{
		"service.wsdl": service(`<xs:schema><xs:import namespace="urn:t" schemaLocation="t.xsd"/><xs:import namespace="urn:u" schemaLocation="u.xsd"/><xs:import schemaLocation="none.xsd"/></xs:schema>`, "", ""),
		"t.xsd":        `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:u="urn:u" xmlns:t="urn:t" targetNamespace="urn:t" elementFormDefault="qualified"><xs:include schemaLocation="common.xsd"/><xs:import namespace="urn:u" schemaLocation="u.xsd"/><xs:import schemaLocation="none.xsd"/><xs:element name="Root"><xs:complexType><xs:sequence><xs:element name="mine" type="t:Common"/><xs:element ref="u:Other"/><xs:element ref="Plain"/></xs:sequence></xs:complexType></xs:element></xs:schema>`,
		"u.xsd":        `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:u="urn:u" targetNamespace="urn:u" elementFormDefault="qualified"><xs:include schemaLocation="common.xsd"/><xs:element name="Other" type="u:Common"/></xs:schema>`,
		"common.xsd":   `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" elementFormDefault="qualified"><xs:include schemaLocation="deeper.xsd"/><xs:complexType name="Common"><xs:sequence><xs:element name="size" type="Size"/></xs:sequence></xs:complexType></xs:schema>`,
		"deeper.xsd":   `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="common.xsd"/><xs:simpleType name="Size"><xs:restriction base="xs:string"><xs:enumeration value="S"/></xs:restriction></xs:simpleType></xs:schema>`,
		"none.xsd":     `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="Plain" type="xs:int"/></xs:schema>`,
	})
	d, err := Load(src, nil)
	if err != nil || len(d.Warnings) > 0 {
		t.Fatalf("%v %v", err, d)
	}
	if len(d.Documents) != 6 {
		t.Errorf("documents, each named once: %v", d.Documents)
	}
	req := d.Services[0].Ports[0].Operations[0].Request
	for _, want := range []string{"<ns1:mine>", "<ns1:size>S</ns1:size>", "<ns2:Other>", "<ns2:size>S</ns2:size>", "<Plain>0</Plain>"} {
		if !strings.Contains(req, want) {
			t.Errorf("no %s in\n%s", want, req)
		}
	}
	s, err := LoadSchema(src, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if errs, err := s.Validate("B", "Op", req, true); err != nil || len(errs) > 0 {
		t.Errorf("the sample is refused: %v %v", errs, err)
	}
	for _, ns := range []string{"ns1", "ns2"} {
		if errs, _ := s.Validate("B", "Op", strings.Replace(req, "<"+ns+":size>S", "<"+ns+":size>XXL", 1), true); len(errs) != 1 {
			t.Errorf("%s: a wrong size gives %v", ns, errs)
		}
	}
}

const twoElements = `<xs:schema targetNamespace="urn:t" elementFormDefault="qualified"><xs:element name="Root" type="xs:int"/><xs:element name="Head" type="xs:string"/></xs:schema>`

func TestHeaderAndBodyPartsWithTheSameName(t *testing.T) {
	op, check := loadText(t, service(twoElements,
		`<message name="In"><part name="parameters" element="t:Root"/></message><message name="H"><part name="parameters" element="t:Head"/></message>`,
		`<soap:header message="t:H" part="parameters" use="literal"/><soap:body use="literal"/>`))
	if op.InputName != "Root" || !strings.Contains(op.Request, "Head>?</") {
		t.Errorf("sample:\n%s", op.Request)
	}
	if errs := check(op.Request); len(errs) > 0 {
		t.Errorf("a correct request is refused: %v", errs)
	}
	// a header part of the message itself is still no part of the Body
	op, check = loadText(t, service(twoElements,
		`<message name="In"><part name="h" element="t:Head"/><part name="b" element="t:Root"/></message>`,
		`<soap:header message="t:In" part="h" use="literal"/><soap:body use="literal"/>`))
	if errs := check(op.Request); op.InputName != "Root" || len(errs) > 0 || strings.Count(op.Request, "Head>") != 2 {
		t.Errorf("%v\n%s", errs, op.Request)
	}
}

func TestAttachmentPartsAreNotInTheBody(t *testing.T) {
	messages := `<message name="In"><part name="body" element="t:Root"/><part name="photo" type="xs:base64Binary"/></message><message name="H"><part name="h" element="t:Head"/></message>`
	for name, body := range map[string]string{"parts named": ` parts="body"`, "parts not named": ``} {
		op, check := loadText(t, service(twoElements, messages,
			`<mime:multipartRelated><mime:part><soap:body use="literal"`+body+`/><soap:header message="t:H" part="h" use="literal"/></mime:part><mime:part><mime:content part="photo" type="image/png"/><mime:content part="photo" type="image/jpeg"/></mime:part></mime:multipartRelated>`))
		if op.InputName != "Root" || strings.Contains(op.Request, "<photo") || !strings.Contains(op.Request, "Head>?</") || !strings.Contains(op.Request, "photo") || !strings.Contains(op.Request, "image/png, image/jpeg") {
			t.Errorf("%s: sample:\n%s", name, op.Request)
		}
		if errs := check(op.Request); len(errs) > 0 {
			t.Errorf("%s: a correct request is refused: %v", name, errs)
		}
	}
	op, _ := loadText(t, service(twoElements, `<message name="In"><part name="a--b-" type="xs:base64Binary"/></message>`,
		`<mime:multipartRelated><mime:part><soap:body use="literal"/></mime:part><mime:part><mime:content part="a--b-" type="x--&gt;&lt;evil/&gt;"/></mime:part></mime:multipartRelated>`))
	if ns, name := bodyRoot(op.Request); name != "" || strings.Contains(op.Request, "<evil") {
		t.Errorf("a name ends the comment: %s %s\n%s", ns, name, op.Request)
	}
}

func TestWaysToGiveAWSDL(t *testing.T) {
	text := service(twoElements, "", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, text) }))
	defer srv.Close()
	for _, src := range []string{"\ufeff" + text, " \n\ufeff\n" + text, "HTTP" + strings.TrimPrefix(srv.URL, "http"), "Http" + strings.TrimPrefix(srv.URL, "http")} {
		if d, err := Load(src, nil); err != nil || len(d.Services) != 1 {
			t.Errorf("%.20q: %v", src, err)
		}
		if _, err := LoadSchema(src, nil, true); err != nil {
			t.Errorf("%.20q: %v", src, err)
		}
		if IsText(src) == IsURL(src) {
			t.Errorf("%.20q: text %v, address %v", src, IsText(src), IsURL(src))
		}
	}
	if IsText("C:/a.wsdl") || IsURL("C:/a.wsdl") || IsURL("httpx://a") {
		t.Error("a file is taken for something else")
	}
}
