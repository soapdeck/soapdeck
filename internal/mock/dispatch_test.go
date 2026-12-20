package mock

import "testing"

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
