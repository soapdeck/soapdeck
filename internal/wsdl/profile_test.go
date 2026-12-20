package wsdl

import "testing"

func TestProfileViolations(t *testing.T) {
	d, err := Load(`<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:s="http://schemas.xmlsoap.org/wsdl/soap/" targetNamespace="urn:example">
 <message name="input"><part name="x" type="a" element="b"/></message>
 <binding name="B"><s:binding transport="urn:other"/><operation name="Op"><input><s:body use="encoded" parts="x y" namespace="urn:bad"/></input></operation></binding>
 </definitions>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	failures := map[string]bool{}
	for _, c := range d.Profile {
		if !c.Pass {
			failures[c.Rule] = true
		}
	}
	for _, id := range []string{"R2306", "R2702", "R2706", "R2201", "R2716"} {
		if !failures[id] {
			t.Errorf("missing finding %s: %v", id, d.Profile)
		}
	}
}
