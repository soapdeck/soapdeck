package suite

import (
	"context"
	"github.com/soapdeck/soapdeck/internal/soapclient"
	"strings"
	"testing"
)

func TestBranchAndCall(t *testing.T) {
	c := Case{ID: "a", Steps: []Step{
		{Type: "set", Set: []KV{{K: "x", V: "ready"}}},
		{Type: "goto", Branches: []Branch{{Left: "${x}", Right: "ready", Target: "jump"}}},
		{Type: "request", RequestID: "missing"},
		{ID: "jump", Type: "call", CaseID: "b"},
	}}
	sub := Case{ID: "b", Name: "Child", Disabled: true, Steps: []Step{{Type: "goto", Branches: []Branch{{Left: "${x}", Right: "ready", Target: "end"}}}, {Type: "request", RequestID: "missing"}, {ID: "end", Type: "set"}}}
	w := Workspace{Projects: []Project{{ID: "p", Suites: []Suite{{ID: "s", Cases: []Case{c, sub}}}}}}
	got, err := Run(context.Background(), &w, "p", "s", Options{})
	if err != nil || !got.OK() || got.Passed != 3 {
		t.Fatalf("flow: %+v %v", got, err)
	}
	sub.Steps[2] = Step{ID: "end", Type: "call", CaseID: "a"}
	got, err = Run(context.Background(), &w, "p", "s", Options{})
	if err != nil || got.OK() || !strings.Contains(got.Cases[0].Steps[2].Error, "recursive") {
		t.Fatalf("cycle: %+v %v", got, err)
	}
}

func TestResponseAddressingAndQuery(t *testing.T) {
	const envelope = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:w="http://www.w3.org/2005/08/addressing"><s:Header><w:Action>urn:reply</w:Action><w:RelatesTo>abc</w:RelatesTo></s:Header><s:Body><item>3</item><item>7</item></s:Body></s:Envelope>`
	r := &soapclient.Response{SentBody: strings.ReplaceAll(envelope, "RelatesTo", "MessageID"), Body: envelope}
	as := []Assertion{{Type: "wsa", Value: "urn:reply"}, {Type: "xquery", Value: `sum(//item)`, Expected: "10"}}
	for _, a := range EvalAssertions(as, r, nil) {
		if !a.Pass {
			t.Fatal(a.Message)
		}
	}
	r.Body = strings.ReplaceAll(envelope, "abc", "unrelated")
	if EvalAssertions(as[:1], r, nil)[0].Pass {
		t.Fatal("wrong correlation accepted")
	}
}
