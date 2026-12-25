package projfile

import (
	"encoding/json"
	"strings"
	"testing"
)

func obj(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// A colleague who reorders headers must not make your saved ones disappear, or end up under another name.
func TestSecretsOfReorderedHeadersSurvive(t *testing.T) {
	old := obj(t, `{"requests":[{"id":"r","headers":[{"k":"X-Api-Key","v":"one"},{"k":"Accept","v":"text/xml"},{"k":"Authorization","v":"Basic two"},{"k":"Cookie","v":"a=1"},{"k":"Cookie","v":"b=2"}]}]}`)
	now := obj(t, `{"requests":[{"id":"r","headers":[{"k":"Cookie","v":""},{"k":"X-New-Token","v":""},{"k":"Authorization","v":""},{"k":"Accept","v":"text/xml"},{"k":"Cookie","v":""},{"k":"X-Api-Key","v":""}]}]}`)
	RestoreSecrets(now, old)
	b, _ := json.Marshal(now["requests"].([]any)[0].(map[string]any)["headers"])
	want := `[{"k":"Cookie","v":"a=1"},{"k":"X-New-Token","v":""},{"k":"Authorization","v":"Basic two"},{"k":"Accept","v":"text/xml"},{"k":"Cookie","v":"b=2"},{"k":"X-Api-Key","v":"one"}]`
	if string(b) != want {
		t.Errorf("got  %s\nwant %s", b, want)
	}
}

// The workspace a project is shown in belongs to one computer. In the shared file, it would hide the project on another.
func TestWorkspaceIsNotShared(t *testing.T) {
	m := Build(map[string]any{"id": "p", "name": "P", "workspace": "w1", "requests": []any{}}, nil)
	if _, ok := m.Project["workspace"]; ok {
		t.Error("the file names the workspace")
	}
	got, err := Parse([]byte(`{"format":"` + Format + `","version":1,"project":{"id":"p","name":"P","workspace":"theirs","Workspace":"theirs"}}`))
	if err != nil || got.Project["workspace"] != nil || got.Project["Workspace"] != nil {
		t.Errorf("%v %v", got, err)
	}
}

func TestProxyLoginIsNotShown(t *testing.T) {
	for _, p := range []string{"ann:hidden-pw@proxy:3128", "http://ann:hidden-pw@proxy:3128"} {
		if s := protection(map[string]any{"proxy": p}); strings.Contains(s, "hidden-pw") || !strings.Contains(s, "proxy:3128") {
			t.Errorf("%s is shown as %q", p, s)
		}
	}
}
