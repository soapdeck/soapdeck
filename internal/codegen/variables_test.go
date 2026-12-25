package codegen

import (
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

// The MCP server hands requests over as they are saved, with ${variables} in the address.
func TestAddressesWithVariables(t *testing.T) {
	for _, l := range Langs {
		for _, u := range []string{"https://${host}/svc", "${base}/svc", "${base}", "http://localhost:${port}/a?b=${c}", "${scheme}://${host}:${port}/x", "http://${a b}/x"} {
			in := Input{Lang: l.ID, WSDL: u + "?wsdl", Service: "S", Port: "P", Operation: "O", Request: soapclient.Request{Endpoint: u, SOAPVersion: "1.1", Body: "<a/>", Proxy: "http://${proxy}:8080"}}
			out, err := Generate(in)
			if err != nil {
				t.Errorf("%s %s: %v", l.ID, u, err)
				continue
			}
			if !strings.Contains(strings.ReplaceAll(out.Code, `\$`, "$"), u) {
				t.Errorf("%s: %s is not in the code:\n%s", l.ID, u, out.Code)
			}
		}
	}
	out, err := Generate(Input{Lang: "java", Request: soapclient.Request{Endpoint: "http://x.test", Proxy: `http://p.test:${1); evil(); (}`}})
	if err != nil || !strings.Contains(out.Code, `Integer.parseInt("${1); evil(); (}")`) {
		t.Errorf("a variable's name became code: %v %v", out, err)
	}
	for _, u := range []string{"", "-o/etc/x", "http://a b/"} {
		if _, err := Generate(Input{Lang: "curl", Request: soapclient.Request{Endpoint: u}}); err == nil {
			t.Errorf("%q was taken", u)
		}
	}
}

// A login inside an address is left out of the code, also when the rest holds a variable.
func TestLoginInAnAddressWithVariablesIsLeftOut(t *testing.T) {
	for _, l := range Langs {
		for _, proxy := range []string{"http://ann:hidden-pw@${proxy}:8080", "ann:hidden-pw@${proxy}:8080", "ann:hidden-pw@proxy:8080"} {
			in := Input{Lang: l.ID, WSDL: "https://ann:hidden-pw@${host}/svc?wsdl", Service: "S", Port: "P", Operation: "O",
				Request: soapclient.Request{Endpoint: "https://ann:hidden-pw@${host}:${port}/svc", Proxy: proxy, SOAPVersion: "1.1", Body: "<a/>"}}
			out, err := Generate(in)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.Code, "hidden-pw") || strings.Contains(out.Code, "ann") {
				t.Errorf("%s with the proxy %s:\n%s", l.ID, proxy, out.Code)
			}
		}
	}
}
