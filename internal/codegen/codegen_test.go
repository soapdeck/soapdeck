package codegen

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

const env = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Add xmlns="http://example.com/calc" trace="false"><a>1</a><b>2</b><tags>x</tags><tags>y</tags><who><id>0</id></who></Add></s:Body></s:Envelope>`

func TestTemplateDataBoundary(t *testing.T) {
	in := Input{Request: soapclient.Request{
		Endpoint: "https://user:private@example.org", Headers: map[string]string{"X-Api-Key": "private"},
		Auth: soapclient.Auth{Type: "basic", Password: "private"},
		TLS:  soapclient.TLSConfig{ClientKeyPEM: "never-export", ClientKeyPassword: "private"},
	}}
	tmpl := Template{Source: `{{json .}} {{printf "%#v" .}}`}
	out, err := tmpl.Render(in)
	if err != nil || strings.Contains(out.Code, "private") || strings.Contains(out.Code, "never-export") || !strings.Contains(out.Code, "${SOAP_PASSWORD}") {
		t.Fatalf("default: %v %v", out, err)
	}
	in.InlineSecrets = true
	out, err = tmpl.Render(in)
	if err != nil || !strings.Contains(out.Code, "private") || strings.Contains(out.Code, "never-export") {
		t.Fatalf("inline: %v %v", out, err)
	}
	in.InlineSecrets, in.WithSecurity, in.Request.Security.UsernameToken = false, true, true
	if _, err := tmpl.Render(in); err == nil || !strings.Contains(err.Error(), "plaintext") {
		t.Fatalf("plaintext username token: %v", err)
	}
}

func TestAllLanguages(t *testing.T) {
	r := soapclient.Request{Endpoint: "https://h/svc", Action: "urn:Add", SOAPVersion: "1.1", Body: env,
		Headers: map[string]string{"X-T": "1"}, Auth: soapclient.Auth{Type: "basic", Username: "ann", Password: "s3cret"},
		TLS: soapclient.TLSConfig{ClientCertFile: "c.pem", ClientKeyFile: "k.pem", CAFile: "ca.pem"}}
	for _, l := range Langs {
		out, err := Generate(Input{Request: r, Lang: l.ID, WSDL: "calc.wsdl", Service: "CalcService", Port: "CalcSoap", Operation: "Add"})
		if err != nil {
			t.Fatalf("%s: %v", l.ID, err)
		}
		if strings.Contains(out.Code, "s3cret") {
			t.Errorf("%s: secret inlined", l.ID)
		}
		if l.ID == "go" {
			if _, err := parser.ParseFile(token.NewFileSet(), "m.go", out.Code, 0); err != nil {
				t.Errorf("go output does not parse: %v\n%s", err, out.Code)
			}
		}
		if l.ID == "python-zeep" && !strings.Contains(out.Code, `tags=["x", "y"]`) {
			t.Errorf("zeep args:\n%s", out.Code)
		}
	}
}
