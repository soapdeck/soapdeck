package mock

import (
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/xmldom"
)

func TestNameDispatch(t *testing.T) {
	var in instance
	rt := Route{Responses: []Response{{Name: "Yes"}, {Name: "No"}}, DefaultResponse: "No"}
	for mode, expression := range map[string]string{"xpath": "//*:Name", "script": `return xpath('//*:Name');`} {
		rt.Dispatch, rt.Expression = mode, expression
		for input, want := range map[string]string{"Yes": "Yes", "other": "No"} {
			got, err := in.choose(&rt, "<Name>"+input+"</Name>", nil)
			if err != nil || got == nil || got.Name != want {
				t.Fatalf("%s: %v %v", mode, got, err)
			}
		}
	}
}

// The UI adds a response behind the one that always answers, and with a condition that is still empty.
func TestConditionsComeBeforeAlways(t *testing.T) {
	always, big := Response{Name: "always"}, Response{Name: "big", MatchType: "contains", MatchValue: ">100<"}
	for _, c := range []struct {
		name, body, want string
		responses        []Response
	}{
		{"condition behind always", "<Add><a>100</a></Add>", "big", []Response{always, big}},
		{"condition that does not fit", "<Add><a>7</a></Add>", "always", []Response{always, big}},
		{"first of two conditions", "<Add><a>100</a></Add>", "big", []Response{always, big, {Name: "Add", MatchType: "element", MatchValue: "a"}}},
		{"first of two always", "<Add/>", "always", []Response{always, {Name: "second"}}},
		{"empty text", "<Add/>", "always", []Response{{Name: "new", MatchType: "contains"}, always}},
		{"empty pattern", "<Add/>", "always", []Response{{Name: "new", MatchType: "regex"}, always}},
		{"empty XPath", "<Add/>", "always", []Response{{Name: "new", MatchType: "xpath"}, always}},
		{"only an empty condition", "<Add/>", "new", []Response{{Name: "new", MatchType: "contains"}}},
		{"nothing fits", "<Add/>", "", []Response{big}},
	} {
		root, err := xmldom.Parse(strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		in := &instance{seq: map[string]int{}}
		got := ""
		if r, err := in.choose(&Route{Dispatch: "match", Responses: c.responses}, c.body, root); err != nil {
			got = "error: " + err.Error()
		} else if r != nil {
			got = r.Name
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
