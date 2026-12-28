package mock

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

func answers(id, name, path, text string, port int) Config {
	return Config{ID: id, Name: name, Path: path, Port: port, Routes: []Route{{OpKey: "S/P/Add", InputName: "Add", Responses: []Response{{Name: "r", Body: "<r>" + text + "</r>"}}}}}
}

const addEnvelope = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Add/></s:Body></s:Envelope>`

// SoapUI's mock services usually share one port, each with its own path.
func TestMocksShareAPort(t *testing.T) {
	mg := NewManager()
	defer mg.StopAll()
	start := func(c Config) Status {
		t.Helper()
		st, err := mg.Start(c)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	want := func(url string, code int, text string) {
		t.Helper()
		if got, out := post(t, http.DefaultClient, url, "", addEnvelope); got != code || !strings.Contains(out, text) {
			t.Errorf("%s: %d %s, want %d %s", url, got, out, code, text)
		}
	}
	a := start(answers("a", "A", "/a", "from a", 0))
	port := mg.m["a"].cfg.Port
	host := strings.TrimSuffix(a.URL, "/a")
	b := start(answers("b", "B", "/b", "from b", port))
	want(a.URL, 200, "from a")
	want(b.URL, 200, "from b")
	want(host+"/c", 404, "use /a or /b")
	if len(mg.Log("a", false)) != 2 || len(mg.Log("b", false)) != 1 { // a got the one that was for nobody
		t.Errorf("logs: %v %v", mg.Log("a", false), mg.Log("b", false))
	}

	// one that answers at every path gets what is left
	start(answers("all", "All", "/", "from all", port))
	want(a.URL, 200, "from a")
	want(host+"/c", 200, "from all")
	mg.Stop("all")

	// what does not fit is refused, and what runs goes on
	if _, err := mg.Start(answers("c", "C", "/a", "", port)); err == nil || !strings.Contains(err.Error(), `"A" already answers`) {
		t.Errorf("same path: %v", err)
	}
	if _, err := mg.Start(answers("b", "B", "/a", "", port)); err == nil || !mg.Status("b").Running {
		t.Errorf("a running one moved to a path that is taken: %v", err)
	}
	secure := answers("d", "D", "/d", "", port)
	secure.TLS.Enabled = true
	if _, err := mg.Start(secure); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Errorf("other HTTPS settings: %v", err)
	}
	want(b.URL, 200, "from b")

	// a change applies while it runs, also of the path
	start(answers("b", "B", "/moved", "new b", port))
	want(host+"/moved", 200, "new b")
	want(host+"/b", 404, "use /a or /moved")

	// stopping one leaves the other, and the last one closes the port
	mg.Stop("a")
	want(host+"/moved", 200, "new b")
	want(host+"/a", 404, "use /moved")
	mg.Stop("b")
	if resp, err := http.Get(host); err == nil {
		resp.Body.Close()
		t.Error("the port is still open")
	}
	start(answers("a", "A", "/a", "again", port))
	want(a.URL, 200, "again")
}

func TestMocksOnOnePortStartAndStopAtTheSameTime(t *testing.T) {
	mg := NewManager()
	defer mg.StopAll()
	if _, err := mg.Start(answers("first", "First", "/first", "x", 0)); err != nil {
		t.Fatal(err)
	}
	port := mg.m["first"].cfg.Port
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprint("m", i)
			for range 5 {
				st, err := mg.Start(answers(id, id, "/"+id, "from "+id, port))
				if err != nil {
					t.Error(err)
					return
				}
				resp, err := http.Post(st.URL, "text/xml", strings.NewReader(addEnvelope))
				if err != nil {
					t.Error(err)
					return
				}
				out, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if !strings.Contains(string(out), "from "+id+"<") {
					t.Errorf("%s got %s", id, out)
				}
				mg.Stop(id)
			}
		}()
	}
	wg.Wait()
	if l := mg.m["first"].on; len(l.mocks) != 1 {
		t.Errorf("%d mocks are left on the port", len(l.mocks))
	}
}

func TestServicesOfAProject(t *testing.T) {
	raw := func(s ...string) (out []json.RawMessage) {
		for _, x := range s {
			out = append(out, json.RawMessage(x))
		}
		return
	}
	got, err := Services("p", nil, raw(`{"id":"x","name":"Two"}`, `{"id":"x"}`, `{"name":"No id"}`))
	if err != nil {
		t.Fatal(err)
	}
	var list []string
	for _, s := range got {
		list = append(list, s.ID+"="+s.Name)
	}
	if s := strings.Join(list, " "); s != "p=Mock service p/x=Two p/2=Mock service p/3=No id" {
		t.Error(s)
	}
	if _, err := Services("p", nil, raw(`5`)); err == nil {
		t.Error("a number was taken as a mock service")
	}
}
