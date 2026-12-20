package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const ws1 = `{"activeEnv":"e1","extra":{"keep":true},"projects":[{"id":"p1","name":"One","source":"x.wsdl","mock":{"port":9},"requests":[
 {"id":"r1","name":"A","body":"<a/>","custom":[1,2]},{"id":"r2","name":"B","body":"<b/>"}]},
 {"id":"p2","name":"Two","requests":[]}],"envs":[{"id":"e1","name":"Default","vars":{"k":"v"}}]}`

func canon(t *testing.T, b []byte) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	o, _ := json.Marshal(v)
	return string(o)
}

func TestWorkspaceRoundTripKeepsUnknownFields(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if b, _ := d.Workspace(); string(b) != "{}" {
		t.Fatalf("empty db should give {}, got %s", b)
	}
	if err := d.SaveWorkspace([]byte(ws1)); err != nil {
		t.Fatal(err)
	}
	got, err := d.Workspace()
	if err != nil {
		t.Fatal(err)
	}
	if canon(t, got) != canon(t, []byte(ws1)) {
		t.Fatalf("round trip changed the workspace:\n%s\n%s", canon(t, got), canon(t, []byte(ws1)))
	}
}

func TestSaveUpdatesReordersAndDeletesRequests(t *testing.T) {
	d, _ := Open(t.TempDir())
	defer d.Close()
	_ = d.SaveWorkspace([]byte(ws1))
	// reorder, edit r1, drop r2, add r3
	next := `{"projects":[{"id":"p1","name":"One","requests":[{"id":"r3","name":"C","body":"<c/>"},{"id":"r1","name":"A2","body":"<a2/>"}]},{"id":"p2","name":"Two","requests":[]}]}`
	if err := d.SaveWorkspace([]byte(next)); err != nil {
		t.Fatal(err)
	}
	ws, err := d.Suite()
	if err != nil {
		t.Fatal(err)
	}
	rs := ws.Projects[0].Requests
	if len(rs) != 2 || rs[0].ID != "r3" || rs[1].ID != "r1" || rs[1].Name != "A2" || rs[1].Body != "<a2/>" {
		t.Fatalf("unexpected requests: %+v", rs)
	}
	var n int
	_ = d.db.QueryRow(`SELECT COUNT(*) FROM requests`).Scan(&n)
	if n != 2 {
		t.Fatalf("deleted request still stored: %d rows", n)
	}
}

func TestUnchangedRequestsAreNotRewritten(t *testing.T) {
	d, _ := Open(t.TempDir())
	defer d.Close()
	_ = d.SaveWorkspace([]byte(ws1))
	var before string
	_ = d.db.QueryRow(`SELECT updated FROM requests WHERE id='r2'`).Scan(&before)
	if _, err := d.db.Exec(`UPDATE requests SET updated='old' WHERE id='r2'`); err != nil {
		t.Fatal(err)
	}
	_ = d.SaveWorkspace([]byte(ws1))
	var after string
	_ = d.db.QueryRow(`SELECT updated FROM requests WHERE id='r2'`).Scan(&after)
	if after != "old" {
		t.Fatalf("unchanged request was rewritten (updated %q)", after)
	}
}

func TestLegacyWorkspaceJSONIsImportedOnce(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "workspace.json"), []byte(ws1), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := d.Workspace()
	d.Close()
	if canon(t, b) != canon(t, []byte(ws1)) {
		t.Fatal("legacy workspace not imported")
	}
	if _, err := os.Stat(filepath.Join(dir, "workspace.json.migrated")); err != nil {
		t.Fatal("legacy file should be kept as a backup:", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "workspace.json")); err == nil {
		t.Fatal("legacy file should have been renamed")
	}
	// the CLI path still works once the file is gone
	ws, err := LoadWorkspace(filepath.Join(dir, "workspace.json"))
	if err != nil || len(ws.Projects) != 2 || len(ws.Projects[0].Requests) != 2 {
		t.Fatalf("LoadWorkspace from db: %v %+v", err, ws)
	}
}

func TestHistoryScrubsSecretsFiltersAndPrunes(t *testing.T) {
	d, _ := Open(t.TempDir())
	defer d.Close()
	err := d.AddHistory(Entry{ProjectID: "p1", RequestID: "r1", RequestName: "A", Endpoint: "https://h/x", Status: 200, DurationMs: 5,
		ReqBody: "<req/>", ReqHeaders: map[string]string{"Authorization": "Bearer s3cret", "X-Trace": "1"},
		RespBody: "<resp>needle</resp>", RespHeaders: map[string]string{"Set-Cookie": "sid=1", "Content-Type": "text/xml"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = d.AddHistory(Entry{ProjectID: "p1", RequestID: "r2", RequestName: "B", Endpoint: "https://h/y", Error: "boom"})
	all, _ := d.ListHistory(Query{})
	if len(all) != 2 || all[0].RequestID != "r2" {
		t.Fatalf("want newest first, got %+v", all)
	}
	if all[0].ReqBody != "" {
		t.Fatal("list must not carry bodies")
	}
	one, _ := d.ListHistory(Query{RequestID: "r1"})
	if len(one) != 1 {
		t.Fatalf("filter by request: %d", len(one))
	}
	full, err := d.GetHistory(one[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if full.ReqBody != "<req/>" || full.RespBody == "" || full.ReqHeaders["X-Trace"] != "1" {
		t.Fatalf("bad entry: %+v", full)
	}
	for k := range full.ReqHeaders {
		if strings.EqualFold(k, "authorization") {
			t.Fatal("Authorization header was stored")
		}
	}
	if _, bad := full.RespHeaders["Set-Cookie"]; bad {
		t.Fatal("Set-Cookie header was stored")
	}
	if hits, _ := d.ListHistory(Query{Text: "needle"}); len(hits) != 1 {
		t.Fatalf("text search in response body: %d", len(hits))
	}
	if hits, _ := d.ListHistory(Query{Text: "100%"}); len(hits) != 0 {
		t.Fatal("% must be literal in searches")
	}
	_ = d.DeleteHistory(0, "r1")
	if left, _ := d.ListHistory(Query{}); len(left) != 1 {
		t.Fatalf("delete by request: %d left", len(left))
	}
	big := strings.Repeat("x", maxBodyStored+10)
	_ = d.AddHistory(Entry{RequestID: "big", RespBody: big})
	hl, _ := d.ListHistory(Query{RequestID: "big"})
	e, _ := d.GetHistory(hl[0].ID)
	if !e.Truncated || len(e.RespBody) != maxBodyStored {
		t.Fatalf("large body should be truncated to %d, got %d (truncated=%v)", maxBodyStored, len(e.RespBody), e.Truncated)
	}
	_ = d.DeleteHistory(0, "")
	if left, _ := d.ListHistory(Query{}); len(left) != 0 {
		t.Fatal("clear failed")
	}
}

func TestHistoryKeepsTheConfiguredNumber(t *testing.T) {
	d, _ := Open(t.TempDir())
	defer d.Close()
	for i := 0; i < 7; i++ {
		if err := d.AddHistoryKeep(Entry{RequestID: "r", Status: 200 + i}, 3); err != nil {
			t.Fatal(err)
		}
	}
	l, _ := d.ListHistory(Query{})
	if len(l) != 3 || l[0].Status != 206 || l[2].Status != 204 {
		t.Fatalf("want the newest 3, got %+v", l)
	}
}

// rawDump is everything stored in the database file's tables, as text.
func rawDump(t *testing.T, d *DB) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{`SELECT v FROM meta`, `SELECT body FROM requests`, `SELECT req_body FROM history`} {
		rs, err := d.db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		for rs.Next() {
			var s string
			_ = rs.Scan(&s)
			b.WriteString(s + "\n")
		}
		rs.Close()
	}
	return b.String()
}

func TestSecretsAreEncryptedAtRest(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ws := `{"projects":[{"id":"p","name":"P","requests":[{"id":"r","name":"R","auth":{"type":"basic","password":"hunter2"},"body":"<x/>"}]}],
	  "envs":[{"id":"e","name":"Prod","vars":{"pass":"env-pw"}}],"profiles":[{"id":"pr","tls":{"clientKeyPem":"PRIVATE KEY DATA"}}]}`
	if err := d.SaveWorkspace([]byte(ws)); err != nil {
		t.Fatal(err)
	}
	_ = d.AddHistory(Entry{RequestName: "R", ReqBody: `<wsse:Password Type="...#PasswordText">plainpw</wsse:Password>`})
	dump := rawDump(t, d)
	for _, s := range []string{"hunter2", "env-pw", "PRIVATE KEY DATA", "plainpw"} {
		if strings.Contains(dump, s) {
			t.Errorf("%q stored in plain text", s)
		}
	}
	b, _ := d.Workspace()
	if !strings.Contains(string(b), "hunter2") || !strings.Contains(string(b), "env-pw") || d.LostSecrets() != 0 {
		t.Fatalf("workspace read back without its secrets: %s", b)
	}
	d.Close()

	// a database written before encryption is encrypted on the next open
	d, _ = Open(dir)
	_, _ = d.db.Exec(`UPDATE requests SET body=? WHERE id='r'`, `{"id":"r","name":"R","auth":{"type":"basic","password":"old-plain"}}`)
	_ = d.SetMeta("secrets", "")
	d.Close()
	d, _ = Open(dir)
	defer d.Close()
	if strings.Contains(rawDump(t, d), "old-plain") {
		t.Fatal("old plain-text secret not encrypted on open")
	}
	b, _ = d.Workspace()
	if !strings.Contains(string(b), "old-plain") {
		t.Fatal("migrated secret lost")
	}
}
