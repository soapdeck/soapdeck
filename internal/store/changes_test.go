package store

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func patch(t *testing.T, s string) Changes {
	t.Helper()
	var c Changes
	if err := json.Unmarshal([]byte(s), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSaveChanges(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	is := func(want string) {
		t.Helper()
		b, err := d.Workspace()
		if err != nil {
			t.Fatal(err)
		}
		var g, w any
		_ = json.Unmarshal(b, &g)
		if err := json.Unmarshal([]byte(want), &w); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("stored %s\nwant   %s", b, want)
		}
	}
	rev := ""
	save := func(p, name string) ([]string, bool) {
		t.Helper()
		relink, all, err := d.SaveChanges(patch(t, p), []string{rev}, name)
		if err != nil {
			t.Fatal(err)
		}
		rev = name
		return relink, all
	}
	// into an empty database
	save(`{"workspace":{"a":1,"profiles":[{"id":"x","tls":{"clientKeyPassword":"pw"}}],"projects":[{"id":"p","name":"P","requests":[{"id":"1","name":"one"},{"id":"2","name":"two","auth":{"password":"s3cret"}}]},{"id":"q","name":"Q","file":"/f","requests":[{"id":"1","name":"other"}]}]},"projects":["p","q"],"requests":{"p":["1","2"],"q":["1"]}}`, "v1")
	const profiles = `"profiles":[{"id":"x","tls":{"clientKeyPassword":"pw"}}]`
	is(`{"a":1,` + profiles + `,"projects":[{"id":"p","name":"P","requests":[{"id":"1","name":"one"},{"id":"2","name":"two","auth":{"password":"s3cret"}}]},{"id":"q","name":"Q","file":"/f","requests":[{"id":"1","name":"other"}]}]}`)
	// one request, others moved, a project's own fields left alone, projects in another order
	relink, all := save(`{"workspace":{"b":2,`+profiles+`,"projects":[{"id":"p","requests":[{"id":"3","name":"three"}]}]},"projects":["q","p"],"requests":{"p":["2","3","1"]},"same":["p"]}`, "v2")
	if len(relink) != 0 || all {
		t.Errorf("relink %v %v", relink, all)
	}
	is(`{"b":2,` + profiles + `,"projects":[{"id":"q","name":"Q","file":"/f","requests":[{"id":"1","name":"other"}]},{"id":"p","name":"P","requests":[{"id":"2","name":"two","auth":{"password":"s3cret"}},{"id":"3","name":"three"},{"id":"1","name":"one"}]}]}`)
	// a request and a project deleted, own fields changed, a folder to write
	relink, all = save(`{"workspace":{"profiles":[],"projects":[{"id":"q","name":"Q2","file":"/f","requests":[]}]},"projects":["q"],"requests":{"q":[]}}`, "v3")
	if !reflect.DeepEqual(relink, []string{"q"}) || !all {
		t.Errorf("relink %v %v", relink, all)
	}
	is(`{"profiles":[],"projects":[{"id":"q","name":"Q2","file":"/f","requests":[]}]}`)
	// a new project under the id of the deleted one has none of its requests
	save(`{"workspace":{"projects":[{"id":"p","name":"new","requests":[]}]},"projects":["q","p"],"requests":{"p":[]}}`, "v4")
	want := `{"projects":[{"id":"q","name":"Q2","file":"/f","requests":[]},{"id":"p","name":"new","requests":[]}]}`
	is(want)

	for name, c := range map[string]struct {
		patch string
		err   error
	}{
		"a project nobody knows":            {`{"workspace":{},"projects":["q","p","z"]}`, ErrOutdated},
		"a request nobody knows":            {`{"workspace":{"projects":[{"id":"p","requests":[]}]},"projects":["q","p"],"requests":{"p":["9"]},"same":["p"]}`, ErrOutdated},
		"changes of a project not stored":   {`{"workspace":{"projects":[{"id":"z","requests":[]}]},"projects":["q","p","z"],"same":["z"]}`, ErrOutdated},
		"a project that is not in the list": {`{"workspace":{"projects":[{"id":"z","requests":[]}]},"projects":["q","p"]}`, ErrChanges},
		"a request that is not in the list": {`{"workspace":{"projects":[{"id":"p","requests":[{"id":"1"}]}]},"projects":["q","p"],"requests":{"p":[]},"same":["p"]}`, ErrChanges},
		"a request twice":                   {`{"workspace":{"projects":[{"id":"p","requests":[{"id":"1"},{"id":"1"}]}]},"projects":["q","p"],"requests":{"p":["1"]},"same":["p"]}`, ErrChanges},
		"a project twice":                   {`{"workspace":{"projects":[{"id":"p"},{"id":"p"}]},"projects":["q","p"]}`, ErrChanges},
		"an id twice":                       {`{"workspace":{},"projects":["q","q"]}`, ErrChanges},
		"no id":                             {`{"workspace":{"projects":[{"requests":[]}]},"projects":["q",""]}`, ErrChanges},
		"no workspace":                      {`{"workspace":null,"projects":["q","p"]}`, ErrChanges},
		"a list as workspace":               {`{"workspace":[],"projects":["q","p"]}`, ErrChanges},
	} {
		if _, _, err := d.SaveChanges(patch(t, c.patch), nil, "bad"); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := d.SaveChanges(patch(t, `{"workspace":{},"projects":[]}`), []string{"v1", "v2"}, "bad"); !errors.Is(err, ErrOutdated) {
		t.Errorf("based on an old version: %v", err)
	}
	is(want)
	if got, _ := d.WorkspaceRev(); got != "v4" {
		t.Errorf("version %s after refused saves", got)
	}
}
