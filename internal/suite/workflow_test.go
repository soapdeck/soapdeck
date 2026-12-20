package suite

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

func TestCallbackBeforeTriggerReturns(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.HasPrefix(string(b), "http://127.0.0.1:") {
			t.Error("missing callback URL")
			return
		}
		res, err := http.Post(string(b), "text/xml", strings.NewReader(`<result xmlns:p="urn:x"><p:Profile><p:Name>John &amp; Mary</p:Name></p:Profile></result>`))
		if err != nil {
			t.Error(err)
			return
		}
		res.Body.Close()
		if res.StatusCode != 202 {
			t.Error(res.Status)
		}
	}))
	defer server.Close()
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		xml := string(data)
		if !strings.Contains(xml, "John &amp; Mary") || !strings.Contains(xml, "urn:x") || strings.Contains(xml, "Placeholder") {
			t.Errorf("wrong transfer: %s", xml)
		}
		fmt.Fprint(w, "ok")
	}))
	defer dest.Close()
	cs := Case{ID: "flow", Steps: []Step{
		{Type: "request", RequestID: "send"},
		{Type: "callback", TimeoutMs: 1000, Assertions: []Assertion{{Type: "contains", Value: "Mary"}}, Extract: []Extract{{From: "xml", Expr: "//*:Profile", Var: "profile"}}},
		{Type: "request", RequestID: "save", Insert: []Insertion{{Var: "profile", Path: "//Placeholder"}}},
	}}
	ws := Workspace{Projects: []Project{{ID: "p", Requests: []SavedRequest{{ID: "send", Endpoint: server.URL, Body: "${callbackUrl}"}, {ID: "save", Endpoint: dest.URL, Body: "<Save><Placeholder/></Save>"}}, Suites: []Suite{{ID: "s", Cases: []Case{cs}}}}}}
	res, err := Run(context.Background(), &ws, "p", "s", Options{})
	if err != nil || res.Passed != 3 {
		t.Fatalf("workflow: %+v %v", res, err)
	}
}

func TestDeadlineAndPreflight(t *testing.T) {
	cs := Case{TimeoutMs: 20, Steps: []Step{{Type: "delay", DelayMs: 1000}, {Type: "set"}}}
	ws := Workspace{Projects: []Project{{ID: "p", Suites: []Suite{{ID: "s", Cases: []Case{cs}}}}}}
	res, err := Run(context.Background(), &ws, "p", "s", Options{})
	if err != nil || res.Errors != 1 || res.Skipped != 1 || !strings.Contains(res.Cases[0].Steps[0].Error, "deadline") {
		t.Fatal(res, err)
	}
	r := soapclient.Request{Body: `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Add xmlns="http://example.com/calc"><a>${n}</a></Add></s:Body></s:Envelope>`, Transport: soapclient.RequestOptions{EscapeXML: true}}
	r = ApplyVars(r, map[string]string{"n": "A&B"})
	if !strings.Contains(r.Body, "A&amp;B") {
		t.Error(r.Body)
	}
	err = ValidateRequest(context.Background(), r, &Target{Source: "../../testdata/calc.wsdl", OpKey: "CalcService/CalcSoap/Add"}, nil, true)
	if err == nil || !strings.Contains(err.Error(), "Add") {
		t.Fatal(err)
	}
}
