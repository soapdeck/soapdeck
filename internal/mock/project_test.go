package mock

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/wsdl"
)

func TestFromProject(t *testing.T) {
	d, err := wsdl.Load("../../testdata/calc.wsdl", nil)
	if err != nil {
		t.Fatal(err)
	}
	// no settings at all: first port, sample responses
	cfg, err := FromProject("p", nil, d)
	if err != nil || len(cfg.Routes) != 1 || cfg.Routes[0].OpKey != "CalcService/CalcSoap/Add" || !strings.Contains(cfg.Routes[0].Responses[0].Body, "AddResponse") {
		t.Fatalf("defaults: %v %+v", err, cfg)
	}
	raw := []byte(`{"bind":"127.0.0.1","port":0,"path":"/calc","portKey":"CalcService/CalcSoap12","ops":{"CalcService/CalcSoap12/Add":{"dispatch":"match","responses":[
	 {"name":"big","body":"<big/>","matchType":"contains","matchValue":"<a>9</a>"},{"name":"other","body":"<other/>","status":202}]}}}`)
	cfg, err = FromProject("p", raw, d)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Path != "/calc" || cfg.Routes[0].OpKey != "CalcService/CalcSoap12/Add" || cfg.Routes[0].Responses[0].Status != 200 {
		t.Fatalf("stored settings: %+v", cfg)
	}
	if _, err := FromProject("p", []byte(`{"portKey":"Nope/Nope"}`), d); err == nil {
		t.Error("unknown port accepted")
	}

	mg := NewManager()
	st, err := mg.Start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer mg.StopAll()
	post := func(a string) (int, string) {
		env := `<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><Add xmlns="http://example.com/calc"><a>` + a + `</a></Add></s:Body></s:Envelope>`
		r, err := http.Post(st.URL, "application/soap+xml", strings.NewReader(env))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	if c, b := post("9"); c != 200 || b != "<big/>" {
		t.Errorf("match: %d %s", c, b)
	}
	if c, b := post("1"); c != 202 || b != "<other/>" {
		t.Errorf("fallback: %d %s", c, b)
	}
}
