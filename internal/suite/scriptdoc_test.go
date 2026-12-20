package suite

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

// The examples in docs/scripting.md marked <!-- check: KIND [vars="a=1,b=2"] [response=fault|login] --> are run
// here against the guide's sample responses and must pass, so the guide cannot drift from the code.

const guideOrder = `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Body>
    <GetOrderResponse xmlns="urn:example:orders">
      <Order id="A-1001" status="SHIPPED">
        <Customer>Example Ltd</Customer>
        <Line sku="BK-1" qty="2" price="12.50"/>
        <Line sku="PN-7" qty="1" price="3.00"/>
        <Total currency="EUR">28.00</Total>
      </Order>
    </GetOrderResponse>
  </soap:Body>
</soap:Envelope>`

const guideFault = `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body>
  <soap:Fault>
    <faultcode>soap:Client</faultcode>
    <faultstring>Order A-9 not found</faultstring>
    <detail><e:OrderFault xmlns:e="urn:example:orders"><e:Code>NOT_FOUND</e:Code></e:OrderFault></detail>
  </soap:Fault>
</soap:Body></soap:Envelope>`

const guideLogin = `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><LoginResponse xmlns="urn:example:auth"><Token>eyJ.example.token</Token></LoginResponse></soap:Body></soap:Envelope>`

func guideResponse(body string, status int) *soapclient.Response {
	return &soapclient.Response{Status: status, Body: body, DurationMs: 120, Fault: soapclient.ParseFault([]byte(body)),
		Headers: map[string]string{"Content-Type": "text/xml; charset=utf-8"}}
}

func TestScriptingGuideExamples(t *testing.T) {
	doc, err := os.ReadFile("../../docs/scripting.md")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile("(?s)<!-- check: (\\w+)([^>]*)-->\\s*```js\\n(.*?)```")
	attr := regexp.MustCompile(`(\w+)=("[^"]*"|\S+)`)
	matches := re.FindAllStringSubmatch(string(doc), -1)
	if len(matches) < 25 {
		t.Fatalf("found only %d checked examples", len(matches))
	}
	kinds := map[string]scriptKind{"assertion": kindAssertion, "step": kindStep, "setup": kindSetup, "teardown": kindTeardown}
	for i, m := range matches {
		kind, ok := kinds[m[1]]
		if !ok {
			t.Fatalf("example %d: unknown kind %q", i+1, m[1])
		}
		vars := map[string]string{}
		resp := guideResponse(guideOrder, 200)
		responses := map[string]*soapclient.Response{"Get order": resp, "": resp}
		for _, a := range attr.FindAllStringSubmatch(m[2], -1) {
			v := strings.Trim(a[2], `"`)
			switch a[1] {
			case "vars":
				for _, kv := range strings.Split(v, ",") {
					k, val, _ := strings.Cut(kv, "=")
					vars[k] = val
				}
			case "response":
				switch v {
				case "fault":
					resp = guideResponse(guideFault, 500)
				case "login":
					responses["Login"] = guideResponse(guideLogin, 200)
				}
			}
		}
		in := scriptInput{kind: kind, code: m[3], vars: vars, response: resp, previous: resp, responses: responses,
			caseName: "Guide", stepNames: []string{"Get order", "Login", "Wait 2 s", "Done"}}
		if kind == kindSetup {
			in.previous = nil
		}
		out := runScript(context.Background(), in)
		if out.status != "pass" {
			first := strings.SplitN(strings.TrimSpace(m[3]), "\n", 2)[0]
			t.Errorf("guide example %d (%s, starts %q): %s %s", i+1, m[1], first, out.status, out.message)
		}
	}
}
