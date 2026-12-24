package mcp

import (
	"encoding/base64"
	"html"
	"strings"
	"testing"
	"time"

	"github.com/soapdeck/soapdeck/internal/suite"
)

func testRedactor() *redactor {
	var c vault
	c.add(map[string]any{
		"requests": []any{
			map[string]any{"auth": map[string]any{"username": "svc", "password": `p<a>&"s\ é`}, "endpoint": "http://bob:s%40cret1@host/${x}"},
			map[string]any{"auth": map[string]any{"username": "svc", "password": "${pin}x"}},
			map[string]any{"headers": []any{map[string]any{"k": "X-Auth-Enabled", "v": "true"}, map[string]any{"k": "Authorization", "v": "Basic " + base64.StdEncoding.EncodeToString([]byte("amy:fromheader"))}}}},
		"envs": []any{
			map[string]any{"id": "a", "vars": map[string]any{"other": "same-value"}},
			map[string]any{"id": "b", "vars": map[string]any{"base": "https://api.example.com/v1/svc", "hook": "https://hooks.example.com/T00/a8b7c6d5e4f3a2b1c0", "stage": "test", "year": "2026", "pin": "4711",
				"useToken": "true", "abc": "abc", "name": "same-value", "long": "same-value-longer", "word": "Calculator"}}}})
	return c.redactor("b")
}

func TestRedactor(t *testing.T) {
	r := testRedactor()
	pw := `p<a>&"s\ é`
	for in, want := range map[string]string{
		pw:                                        hidden,
		"x" + pw + "x":                            "x" + hidden + "x",
		html.EscapeString(pw):                     hidden,
		`p&lt;a>&amp;&quot;s\ é`:                  hidden,
		html.EscapeString(html.EscapeString(pw)):  hidden,
		`p%3Ca%3E%26%22s%5C+%C3%A9`:               hidden,
		`p%3ca%3e%26%22s%5c%20%c3%a9`:             hidden,
		`p%253Ca%253E%2526%2522s%255C%2520%C3%A9`: hidden,
		`p\u003ca\u003e\u0026\"s\\ \u00e9`:        hidden,
		`p<a>&\\\"s\\\\ é`:                        hidden, // JSON in JSON
		"http://bob:s%40cret1@host/x":             "http://bob:(hidden)@host/x",
		"got s@cret1":                             "got (hidden)",
		"http://eve:old@host and http://a:${p}@b": "http://eve:(hidden)@host and http://a:${p}@b",
		"pw fromheader " + base64.StdEncoding.EncodeToString([]byte("svc:4711x")): "pw (hidden) (hidden)",
		"same-value same-value-longer":                                            "${name} ${long}", // the active environment's name, the longest match
		"test latest tests a%22test%22 test_1":                                    "${stage} latest tests a%22${stage}%22 ${stage}_1",
		"<Calculator><CalculatorResult/>":                                         "<${word}><CalculatorResult/>",
		"pin 4711, 94711, abc, 2026, true, https://api.example.com/v1/svc":        "pin ${pin}, 94711, abc, 2026, true, https://api.example.com/v1/svc",
		"to https://hooks.example.com/T00/a8b7c6d5e4f3a2b1c0":                     "to ${hook}",
		"&lt &; & %zz % \\ \\u12 +":                                               "&lt &; & %zz % \\ \\u12 +",
		"":                                                                        "",
	} {
		if got := r.text(in); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
	// a cut must not leave the first half of a value
	for n := 0; n < 30; n++ {
		if got := r.clip("0123456789same-value-longer and more", n); strings.Contains(got, "sam") {
			t.Errorf("cut at %d: %s", n, got)
		}
	}
	if got := r.clip("0123456789", 4); got != "0123\n… (6 more bytes not shown)" {
		t.Error(got)
	}
}

func TestSentCredentialsAreHiddenByName(t *testing.T) {
	r := testRedactor()
	in := `<Login apiKey="old1" id="7"><wsse:UsernameToken wsu:Id="t1"><u>bob</u></wsse:UsernameToken><ns:AccessToken>old2</ns:AccessToken><Pwd> ${pin} </Pwd><token/><city>Rome</city></Login>`
	want := `<Login apiKey="(hidden)" id="7"><wsse:UsernameToken wsu:Id="t1"><u>bob</u></wsse:UsernameToken><ns:AccessToken>(hidden)</ns:AccessToken><Pwd> ${pin} </Pwd><token/><city>Rome</city></Login>`
	if got := r.sent(in); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Large answers and values made to be ambiguous must not hang the server.
func TestRedactorIsFast(t *testing.T) {
	vars := map[string]string{"slash": strings.Repeat(`\`, 500), "percent": strings.Repeat("%25", 300), "amp": strings.Repeat("&amp;", 300)}
	for i := 0; i < 100; i++ {
		vars["v"+strings.Repeat("x", i)] = string(rune('a'+i%26)) + strings.Repeat("value", i%7+1)
	}
	c := vault{envs: []suite.Env{{Vars: vars}}}
	r := c.redactor("")
	start := time.Now()
	for _, s := range []string{strings.Repeat("<row><name>a value</name></row>", 30000), strings.Repeat(`\`, 20000), strings.Repeat("%25", 10000), strings.Repeat("&amp;", 10000)} {
		r.text(s)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %v", d)
	} else {
		t.Log(d)
	}
}
