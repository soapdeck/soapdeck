package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/projfile"
)

func bundle(t *testing.T, project map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"format": projfile.Format, "version": projfile.Version, "project": project})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type importOut struct {
	Projects []imported `json:"projects"`
}

// A project file that names a folder must not get that folder written to or cleaned up when the UI saves.
func TestImportedProjectCannotPickAFolder(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := s.Handler()
	victim := t.TempDir()
	script := filepath.Join(victim, "scripts", "build.js")
	os.MkdirAll(filepath.Dir(script), 0o755)
	os.WriteFile(script, []byte("mine"), 0o644)
	project := map[string]any{"id": "p1", "name": "P", "raw": true, "file": victim,
		"requests": []any{map[string]any{"id": "r", "name": "a", "body": "x"}}}

	byPath := filepath.Join(t.TempDir(), "p"+projfile.BundleExt)
	os.WriteFile(byPath, []byte(bundle(t, project)), 0o644)
	for name, body := range map[string]any{
		"uploaded": map[string]any{"content": bundle(t, project)},
		"by path":  map[string]any{"path": byPath},
	} {
		var im importOut
		if c := pcall(t, h, "POST", "/api/project/import", body, &im); c != 200 || len(im.Projects) != 1 {
			t.Fatalf("%s: import %d %+v", name, c, im)
		}
		if f, ok := im.Projects[0].Project["file"]; ok {
			t.Errorf("%s: imported project is linked to %v", name, f)
		}
		ws := map[string]any{"projects": []any{im.Projects[0].Project}, "profiles": []any{}, "envs": []any{}}
		if c := pcall(t, h, "PUT", "/api/workspace", ws, nil); c != 200 {
			t.Fatalf("%s: save %d", name, c)
		}
		ents, _ := os.ReadDir(victim)
		if b, _ := os.ReadFile(script); string(b) != "mine" || len(ents) != 1 {
			t.Fatalf("%s: the folder was changed: %q %v", name, b, ents)
		}
	}
}

// The WSDL address of an imported project may use ${variables}: it is marked until the user has reviewed it.
func TestImportMarksSourceWithVariables(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := s.Handler()
	imp := func(body map[string]any) map[string]any {
		t.Helper()
		var im importOut
		if c := pcall(t, h, "POST", "/api/project/import", body, &im); c != 200 || len(im.Projects) != 1 {
			t.Fatalf("import: %d", c)
		}
		return im.Projects[0].Project
	}
	proj := func(src string) map[string]any {
		return map[string]any{"id": "p1", "name": "P", "source": src, "sourceReview": false, "requests": []any{}}
	}
	if p := imp(map[string]any{"content": bundle(t, proj("https://h/svc?wsdl"))}); p["sourceReview"] != nil {
		t.Error("a plain address needs no review")
	}
	if p := imp(map[string]any{"content": bundle(t, proj("https://h/svc?p=${password}"))}); p["sourceReview"] != true {
		t.Error("an address with variables is not marked for review")
	}

	// a folder: approved once, it stays approved until its address changes
	dir := t.TempDir()
	man := filepath.Join(dir, projfile.ManifestName)
	os.WriteFile(man, []byte(bundle(t, proj("https://h/${path}"))), 0o644)
	p := imp(map[string]any{"path": dir})
	if p["sourceReview"] != true || p["file"] == nil {
		t.Fatalf("folder import: %v", p)
	}
	reload := func(p map[string]any) map[string]any {
		t.Helper()
		var re imported
		if c := pcall(t, h, "POST", "/api/project/reload", map[string]any{"project": p}, &re); c != 200 {
			t.Fatalf("reload: %d", c)
		}
		return re.Project
	}
	if reload(p)["sourceReview"] != true {
		t.Error("a reload must not approve the address")
	}
	delete(p, "sourceReview") // what the UI does after the user agrees
	if reload(p)["sourceReview"] != nil {
		t.Error("an approved, unchanged address asks again")
	}
	os.WriteFile(man, []byte(bundle(t, proj("https://elsewhere/${password}"))), 0o644)
	if reload(p)["sourceReview"] != true {
		t.Error("a changed address is not marked for review")
	}
}

func TestSecurityHeaders(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	for _, path := range []string{"/", "/app.js", "/api/workspace"} {
		req := httptest.NewRequest("GET", path, nil)
		req.Host = "127.0.0.1"
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		csp := rec.Header().Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'none'", "script-src 'self';", "connect-src 'self'", "frame-ancestors 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: policy lacks %q: %q", path, want, csp)
			}
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no nosniff header", path)
		}
	}
}

// A project may name any local file as its WSDL. Saving to a folder or exporting must not copy it unless it is one.
func TestOnlyWSDLIsCopiedIntoAProject(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	private := filepath.Join(t.TempDir(), "id")
	os.WriteFile(private, []byte("private text"), 0o600)
	project := map[string]any{"id": "p1", "name": "P", "source": private, "requests": []any{}}
	for i := range 2 { // the second time must not take a cached answer for a good one
		var ex struct {
			Content  string   `json:"content"`
			Warnings []string `json:"warnings"`
		}
		if c := pcall(t, s.Handler(), "POST", "/api/project/export", map[string]any{"project": project, "format": "bundle"}, &ex); c != 200 {
			t.Fatalf("export: %d", c)
		}
		if strings.Contains(ex.Content, "private text") || len(ex.Warnings) == 0 {
			t.Fatalf("export %d: %+v", i, ex)
		}
	}
}

// Sending from a project whose WSDL address is not approved yet must not load that address for its checks.
func TestSendDoesNotLoadUnreviewedSource(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	var hits hitLog
	soap := fakeSOAP(&hits)
	defer soap.Close()
	body := map[string]any{"source": soap.URL + "/hostile-wsdl?p=${pw}", "sourceReview": true, "opKey": "a/b/c", "vars": map[string]any{"pw": "x"},
		"request":    map[string]any{"endpoint": soap.URL + "/ok", "soapVersion": "1.1", "body": `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`},
		"assertions": []any{map[string]any{"type": "schema"}}}
	var out struct {
		Assertions []struct {
			Pass    bool   `json:"pass"`
			Message string `json:"message"`
		} `json:"assertions"`
	}
	if c := pcall(t, s.Handler(), "POST", "/api/send", body, &out); c != 200 || len(out.Assertions) != 1 || !strings.Contains(out.Assertions[0].Message, "review") {
		t.Errorf("send: %d %+v", c, out)
	}
	if c := pcall(t, s.Handler(), "POST", "/api/validate", body, nil); c != 422 {
		t.Errorf("validate: %d", c)
	}
	body["validateBeforeSend"] = true
	if c := pcall(t, s.Handler(), "POST", "/api/send", body, nil); c != 422 {
		t.Errorf("validate before send: %d", c)
	}
	if h := hits.all(); len(h) != 0 {
		t.Fatalf("the address was requested: %v", h)
	}
}

// Every account on the computer can connect to the port. What it gets without the key must not open the API.
func TestStartPageHoldsNoSecret(t *testing.T) {
	s, err := New(t.TempDir(), "fixed-token-of-the-user")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	launch := s.LaunchURL(srv.URL + "/")
	for _, p := range []string{"/", "/index.html", "/app.js", "/theme.js", "/api/open", "/api/workspace", "/api/bye", "/nothing"} {
		r, err := http.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		all := string(b) + fmt.Sprint(r.Header)
		for _, secret := range []string{s.Token, s.access.session, s.access.link, strings.SplitAfter(launch, "=")[1]} {
			if strings.Contains(all, secret) {
				t.Errorf("GET %s gives a secret away", p)
			}
		}
	}
}

func TestKeysOpenThePageOnce(t *testing.T) {
	s, err := New(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	open := func(key string) (int, string) {
		r, err := http.Post(srv.URL+"/api/open", "application/json", strings.NewReader(`{"key":"`+key+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var out struct{ Token string }
		_ = json.NewDecoder(r.Body).Decode(&out)
		return r.StatusCode, out.Token
	}
	key := func(u string) string { _, k, _ := strings.Cut(u, "#key="); return k }

	launch := key(s.LaunchURL(""))
	code, token := open(launch) // also covers sameAccount with a real connection
	if code != 200 || token == "" {
		t.Fatalf("the browser SoapDeck started is refused: %d", code)
	}
	r, _ := http.NewRequest("GET", srv.URL+"/api/workspace", nil)
	r.Header.Set("X-SoapDeck-Token", token)
	if res, err := http.DefaultClient.Do(r); err != nil || res.StatusCode != 200 {
		t.Errorf("the token does not open the API: %v %v", res, err)
	}
	for name, k := range map[string]string{"used launch key": launch, "empty key": "", "guess": "x"} {
		if code, _ := open(k); code != 403 {
			t.Errorf("%s: %d", name, code)
		}
	}
	for i := 0; i < 2; i++ {
		if code, _ := open(key(s.LinkURL(""))); code != 200 {
			t.Errorf("the printed link, use %d: %d", i+1, code)
		}
	}
	if s.authorized("") {
		t.Error("an empty token is accepted")
	}
}

func TestSocketOwner(t *testing.T) {
	const table = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:4935 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 1 1
   1: 0200007F:C001 0100007F:4935 01 00000000:00000000 00:00000000 00000000  1000        0 2 1
   2: 0100007F:4935 0100007F:C001 01 00000000:00000000 00:00000000 00000000  1000        0 3 1
   3: 0100007F:C001 0100007F:4935 06 00000000:00000000 03:00000000 00000000     0        0 0 3
   4: 0100007F:C001 0100007F:4935 01 00000000:00000000 00:00000000 00000000 65534        0 4 1
  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0000000000000000FFFF00000100007F:C002 0000000000000000FFFF00000100007F:4935 01 00000000:00000000 00:00000000 00000000  1001        0 5 1
   1: 00000000000000000000000001000000:C003 00000000000000000000000001000000:4935 01 00000000:00000000 00:00000000 00000000  1002        0 6 1
`
	for _, c := range []struct {
		local, remote string
		uid           int
		ok            bool
	}{
		{"127.0.0.1:49153", "127.0.0.1:18741", 65534, true}, // not the socket at another address, our own end, or a closed one
		{"127.0.0.2:49153", "127.0.0.1:18741", 1000, true},
		{"127.0.0.1:49154", "127.0.0.1:18741", 1001, true},
		{"[::1]:49155", "[::1]:18741", 1002, true},
		{"127.0.0.1:49160", "127.0.0.1:18741", 0, false},
		{"nonsense", "127.0.0.1:18741", 0, false},
	} {
		if uid, ok := socketOwner(table, c.local, c.remote); uid != c.uid || ok != c.ok {
			t.Errorf("%s: %d %v, want %d %v", c.local, uid, ok, c.uid, c.ok)
		}
	}
}

// The history keeps no passwords, and "Restore" must neither bring the value of a variable into the saved request nor
// lose the password that is typed there.
func TestHistoryKeepsVariablesInsteadOfPasswords(t *testing.T) {
	var got string
	soap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b) + r.Header.Get("X-Api-Key")
		w.Header().Set("Content-Type", "text/xml")
		io.WriteString(w, "<ok/>")
	}))
	defer soap.Close()
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := s.Handler()
	const token = `<UsernameToken><Password>typed-SECRET</Password></UsernameToken>`
	body := `<a>` + token + `<pin>${password}</pin><city>${city}</city></a>`
	ws := map[string]any{"projects": []any{map[string]any{"id": "p", "name": "P", "requests": []any{map[string]any{"id": "r", "name": "R", "body": body, "endpoint": soap.URL}}}}}
	if c := pcall(t, h, "PUT", "/api/workspace", ws, nil); c != 200 {
		t.Fatal(c)
	}
	in := map[string]any{"request": map[string]any{"endpoint": soap.URL, "body": body, "headers": map[string]string{"X-Api-Key": "${apiKey}"}},
		"vars": map[string]string{"password": "var-SECRET", "apiKey": "key-SECRET", "city": "Ljubljana"}, "meta": map[string]any{"projectId": "p", "requestId": "r", "name": "R"}, "history": map[string]any{"enabled": true}}
	if c := pcall(t, h, "POST", "/api/send", in, nil); c != 200 {
		t.Fatal(c)
	}
	if strings.Count(got, "-SECRET") != 3 {
		t.Fatalf("sent: %s", got)
	}
	var list []struct{ ID int }
	pcall(t, h, "GET", "/api/history", nil, &list)
	var e struct {
		ReqBody, RestoreBody, RestoreEndpoint string
		ReqHeaders                            map[string]string
	}
	if c := pcall(t, h, "GET", fmt.Sprintf("/api/history?id=%d", list[0].ID), nil, &e); c != 200 {
		t.Fatal(c)
	}
	if strings.Contains(e.ReqBody, "-SECRET") || !strings.Contains(e.ReqBody, "<pin>${password}</pin><city>Ljubljana</city>") || e.ReqHeaders["X-Api-Key"] != "${apiKey}" {
		t.Errorf("history: %+v", e)
	}
	if e.RestoreBody != `<a>`+token+`<pin>${password}</pin><city>Ljubljana</city></a>` || e.RestoreEndpoint != soap.URL {
		t.Errorf("restored: %+v", e)
	}
}
