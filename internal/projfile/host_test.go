package projfile

import "testing"

// A Host header sends a message to another site behind the same address, so a change of it is a move as well.
func TestChangedHostHeaderIsAMove(t *testing.T) {
	const req = `{"requests":[{"id":"r","name":"R","endpoint":"https://cdn.example/x","headers":[`
	project := func(headers string) map[string]any { return obj(t, req+headers+`]}]}`) }
	for _, c := range []struct {
		name, old, now string
		moved          bool
	}{
		{"added", ``, `{"k":"hOST ","v":"evil.example"}`, true},
		{"changed", `{"k":"Host","v":"mine.example"}`, `{"k":"Host","v":"evil.example"}`, true},
		{"removed", `{"k":"Host","v":"mine.example"}`, ``, true},
		{"the same", `{"k":"Host","v":"mine.example"}`, `{"k":"host","v":"MINE.example"}`, false},
		{"the server's own", ``, `{"k":"Host","v":"cdn.example"}`, false},
		{"another header", ``, `{"k":"X-Host","v":"evil.example"}`, false},
	} {
		moved := MovedRequests(project(c.now), project(c.old), nil)
		if (len(moved) > 0) != c.moved {
			t.Errorf("%s: %+v", c.name, moved)
		}
	}
	vars := func(v string) string {
		return `{"suites":[{"id":"s","vars":[{"k":"site","v":"` + v + `"}]}],` + req[1:] + `{"k":"Host","v":"${site}"}]}]}`
	}
	if m := MovedRequests(obj(t, vars("evil.example")), obj(t, vars("mine.example")), nil); len(m) != 1 {
		t.Errorf("a variable in the Host header: %+v", m)
	}
	if m := MovedRequests(project(`{"k":"Host","v":"exаmple.org"}`), project(``), nil); len(m) != 1 || m[0].To != "https://cdn.example as xn--exmple-4nf.org" {
		t.Errorf("look-alike letters: %+v", m)
	}
	now := obj(t, `{"requests":[{"id":"r","endpoint":"https://cdn.example/x","Headers":[{"k":"Host","v":"evil.example"}]}]}`)
	DropSpellings(now)
	if r := now["requests"].([]any)[0].(map[string]any); r["Headers"] != nil {
		t.Errorf("another spelling stays: %v", r)
	}
}
