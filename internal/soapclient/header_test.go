package soapclient

import (
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/xmldom"
)

// The login goes into the Header of the envelope, however the message is written.
func TestSecurityHeaderGoesIntoTheEnvelopeHeader(t *testing.T) {
	const ns = `"http://schemas.xmlsoap.org/soap/envelope/"`
	sec := Security{UsernameToken: true, Username: "u", Password: "pw", MustUnderstand: true, Addressing: true}
	for name, env := range map[string]string{
		"dash, header":            `<SOAP-ENV:Envelope xmlns:SOAP-ENV=` + ns + `><SOAP-ENV:Header><h/></SOAP-ENV:Header><SOAP-ENV:Body><a/></SOAP-ENV:Body></SOAP-ENV:Envelope>`,
		"dash, no header":         `<SOAP-ENV:Envelope xmlns:SOAP-ENV=` + ns + `><SOAP-ENV:Body><a/></SOAP-ENV:Body></SOAP-ENV:Envelope>`,
		"dash, empty header":      `<SOAP-ENV:Envelope xmlns:SOAP-ENV=` + ns + `><SOAP-ENV:Header /><SOAP-ENV:Body/></SOAP-ENV:Envelope>`,
		"dot in the prefix":       `<s.1:Envelope xmlns:s.1=` + ns + `><s.1:Body><a/></s.1:Body></s.1:Envelope>`,
		"no prefix":               `<Envelope xmlns=` + ns + `><Body><a xmlns=""/></Body></Envelope>`,
		"Header in a comment":     `<s:Envelope xmlns:s=` + ns + `><!-- <s:Header> old </s:Header> --><s:Body><a/></s:Body></s:Envelope>`,
		"Header in the Body":      `<s:Envelope xmlns:s=` + ns + `><s:Body><Header>x</Header></s:Body></s:Envelope>`,
		"Header in CDATA":         `<s:Envelope xmlns:s=` + ns + `><s:Body><a><![CDATA[<s:Header>]]></a></s:Body></s:Envelope>`,
		"Body in a header":        `<s:Envelope xmlns:s=` + ns + `><s:Header><m><Body/></m></s:Header><s:Body><a/></s:Body></s:Envelope>`,
		"> in an attribute":       `<s:Envelope xmlns:s=` + ns + ` x="a>b"><s:Header y="/>"><h/></s:Header><s:Body><a/></s:Body></s:Envelope>`,
		"prefix declared on Body": `<Envelope xmlns=` + ns + `><s:Body xmlns:s=` + ns + `><a/></s:Body></Envelope>`,
		"Envelope in a comment":   `<?xml version="1.0" encoding="ISO-8859-1"?><!-- <x:Envelope> --><s:Envelope xmlns:s=` + ns + `><s:Body>é</s:Body></s:Envelope>`,
	} {
		out, err := SecureEnvelope(env, sec, TLSConfig{}, "urn:a", "http://h/")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		root, err := xmldom.Parse(strings.NewReader(out))
		if err != nil {
			t.Errorf("%s: %v\n%s", name, err, out)
			continue
		}
		var hdr *xmldom.Node
		for _, c := range root.Children {
			if c.Local == "Header" && c.Space == root.Space {
				hdr = c
			}
		}
		if hdr == nil || hdr.First("Security") == nil || hdr.First("To") == nil || strings.Count(out, "UsernameToken-1") != 1 {
			t.Errorf("%s: not in the Header: %s", name, out)
			continue
		}
		if hdr.First("Security").AttrNS(root.Space, "mustUnderstand") != "1" {
			t.Errorf("%s: mustUnderstand has the wrong namespace: %s", name, out)
		}
	}

	// Without a place for the login, the request must not go out as if it had one.
	for name, env := range map[string]string{
		"no envelope": `<a/>`, "empty": ``, "no Body": `<s:Envelope xmlns:s=` + ns + `/>`, "text": `hello`, "broken": `<s:Envelope xmlns:s=` + ns + `><s:Bo`,
		"Body of something else": `<x><Envelope><Body/></Envelope></x>`,
	} {
		if out, err := SecureEnvelope(env, sec, TLSConfig{}, "", ""); err == nil {
			t.Errorf("%s: no error, message %q", name, out)
		}
		if out, err := SecureEnvelope(env, Security{}, TLSConfig{}, "", ""); err != nil || out != env {
			t.Errorf("%s without security: %q %v", name, out, err)
		}
	}
	// what comes after the start of the Body does not matter: people test services with broken messages
	if out, err := SecureEnvelope(`<s:Envelope xmlns:s=`+ns+`><s:Body><a></b>`, sec, TLSConfig{}, "", ""); err != nil || !strings.Contains(out, "UsernameToken-1") {
		t.Errorf("broken body: %q %v", out, err)
	}
}
