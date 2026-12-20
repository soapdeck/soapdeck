package suite

import (
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

func TestSchemaAndStatusAssertions(t *testing.T) {
	ok := `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><AddResponse xmlns="http://example.com/calc"><result>3</result></AddResponse></s:Body></s:Envelope>`
	bad := strings.Replace(ok, "<result>3</result>", "<result>three</result><extra/>", 1)
	as := []Assertion{{Type: "schema"}, {Type: "soap"}, {Type: "status", Value: "200, 202"}, {Type: "notStatus", Value: "500"}}
	byOpKey := &Target{Source: "${dir}/calc.wsdl", OpKey: "CalcService/CalcSoap/Add"}
	byHint := &Target{Source: "../../testdata/calc.wsdl", Binding: "CalcSoap12", Operation: "Add"}
	vars := map[string]string{"dir": "../../testdata"}
	for _, tg := range []*Target{byOpKey, byHint} {
		for _, r := range EvalAssertionsFor(as, &soapclient.Response{Status: 202, Body: ok}, vars, tg) {
			if !r.Pass {
				t.Errorf("%s should pass: %s", r.Type, r.Message)
			}
		}
		res := EvalAssertionsFor(as[:1], &soapclient.Response{Status: 200, Body: bad}, vars, tg)
		if res[0].Pass || !strings.Contains(res[0].Message, "xs:int") {
			t.Errorf("invalid response passed schema: %+v", res[0])
		}
	}
	res := EvalAssertionsFor(as, &soapclient.Response{Status: 500, Body: "<html/>"}, nil, nil)
	for _, r := range res {
		if r.Pass {
			t.Errorf("%s should fail: %s", r.Type, r.Message)
		}
	}
	if !strings.Contains(res[0].Message, "not tied to a WSDL") {
		t.Errorf("schema without target: %s", res[0].Message)
	}
}

func TestWorkspaceProjectLookup(t *testing.T) {
	ws := &Workspace{Workspaces: []WorkspaceRef{{ID: "default", Name: "Default"}, {ID: "w2", Name: "Team B"}},
		Projects: []Project{{ID: "a", Name: "Billing"}, {ID: "b", Name: "Billing", Workspace: "w2"}}}
	if p := ws.Project("Team B/Billing"); p == nil || p.ID != "b" {
		t.Fatalf("Team B/Billing: %+v", p)
	}
	if p := ws.Project("Default/Billing"); p == nil || p.ID != "a" {
		t.Fatalf("Default/Billing: %+v", p)
	}
	if ws.WorkspaceName(&ws.Projects[1]) != "Team B" || (&Workspace{}).WorkspaceName(&ws.Projects[0]) != "" {
		t.Error("WorkspaceName")
	}
}
