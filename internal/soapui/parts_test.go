package soapui

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/mock"
	"github.com/soapdeck/soapdeck/internal/suite"
)

func imported(t *testing.T, xml string) (*suite.Project, *Result) {
	t.Helper()
	res, err := Convert([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res.Projects[0].Project)
	p := &suite.Project{}
	if err := json.Unmarshal(b, p); err != nil {
		t.Fatal(err)
	}
	return p, res
}

func TestDescriptionsAreImported(t *testing.T) {
	d := func(s string) string { return "<con:description>" + s + "</con:description>" }
	step := strings.Replace(requestStep("One", "1", d("of the request in the step")), "<con:config>", d("of the step")+"<con:config>", 1)
	manual := `<con:testStep type="manualTestStep" name="Look">` + d("Check the screen") + `<con:config/></con:testStep>`
	xml := strings.Replace(fmt.Sprintf(soapuiProject, d("of the project\\r\nsecond line"), "http://x.invalid/", `<con:testSuite name="S">`+d(" of the suite ")+testCase("C", d("of the case ${x}"), step, manual)+testCase("D", d("  "))+`</con:testSuite>`),
		`action="t"/>`, `action="t">`+d("of an operation")+`<con:call name="A">`+d("of the request")+`<con:request>x</con:request></con:call></con:operation>`, 1)
	p, res := imported(t, xml)
	c := p.Suites[0].Cases[0]
	for want, got := range map[string]string{"of the project\nsecond line": p.Description, "of the request": p.Requests[0].Description, "of the request in the step": p.Requests[1].Description,
		"of the suite": p.Suites[0].Description, "of the case ${x}\n\nStep \"Look\", which SoapDeck does not have: Check the screen": c.Description, "of the step": c.Steps[0].Description, "": p.Suites[0].Cases[1].Description} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if w := strings.Join(res.Warnings, "\n"); !strings.Contains(w, "1 description(s) are not imported") {
		t.Errorf("the one of the operation is not reported: %s", w)
	}
}

func calcWithMocks(t *testing.T, mocks string) (*suite.Project, []mock.Service, *Result) {
	t.Helper()
	b, err := os.ReadFile("../../testdata/soapui/calc-soapui-project.xml")
	if err != nil {
		t.Fatal(err)
	}
	p, res := imported(t, strings.Replace(string(b), "</con:testSuite><con:properties>", "</con:testSuite>"+mocks+"<con:properties>", 1))
	list, err := mock.Services(p.ID, p.Mock, p.Mocks)
	if err != nil {
		t.Fatal(err)
	}
	return p, list, res
}

func TestSeveralMockServicesAreImported(t *testing.T) {
	second := strings.NewReplacer(`path="/mockCalc"`, `path="/other"`, `name="Forty"`, `name="Fifty"`, `<con:mockOperation`, `<con:description>The backup</con:description><con:mockOperation`).Replace(mockXML)
	p, list, res := calcWithMocks(t, mockXML+second)
	if len(list) != 2 || list[0].Name != "Calc mock" || list[1].Name != "Calc mock (2)" || list[1].ID == p.ID+"/1" || strings.Contains(strings.Join(res.Warnings, "\n"), "not imported") {
		t.Fatalf("%+v %v", list, res.Warnings)
	}
	var a, b mock.ProjectMock
	_ = json.Unmarshal(list[0].Settings, &a)
	_ = json.Unmarshal(list[1].Settings, &b)
	if a.Port != 8089 || b.Port != 8089 || a.Path != "/mockCalc" || b.Path != "/other" || b.Description != "The backup" || len(b.Ops) != 1 || b.PortKey != a.PortKey {
		t.Errorf("%+v\n%+v", a, b)
	}
}

// SoapUI has one step per call. The mock service gives their responses in turn.
func TestMockResponseStepsAtOneAddressBecomeOneMockService(t *testing.T) {
	step := func(name, port, body string) string {
		return `<con:testStep type="mockresponse" name="` + name + `"><con:config><con:interface>CalcSoap</con:interface><con:operation>Add</con:operation><con:path>/x</con:path><con:port>` + port + `</con:port><con:response name="Response"><con:responseContent>` + body + `</con:responseContent></con:response></con:config></con:testStep>`
	}
	_, list, _ := calcWithMocks(t, `<con:testSuite name="Calls">`+testCase("C", step("First", "8989", "1"), step("Second", "8989", "2"), step("Elsewhere", "8990", "3"))+`</con:testSuite>`)
	if len(list) != 2 || list[0].Name != "Mock Response steps" || list[1].Name != "Elsewhere" {
		t.Fatalf("%+v", list)
	}
	var m mock.ProjectMock
	_ = json.Unmarshal(list[0].Settings, &m)
	op := m.Ops["CalcService/CalcSoap/Add"]
	if op.Dispatch != "sequence" || len(op.Responses) != 2 || op.Responses[0].Name != "C › First" || op.Responses[1].Name != "C › Second" || op.Responses[1].Body != "2" {
		t.Errorf("%+v", op)
	}
}
