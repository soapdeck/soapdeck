package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every place where people type a password, token or key. All values that must not be readable contain "-SECRET".
const typedSecrets = `{"projects":[{"id":"p","name":"P","source":"https://ann:wsdl-SECRET@h.example/svc?wsdl","remoteSource":"https://h.example/svc?api_key=query-SECRET",
  "requests":[{"id":"r","name":"R","endpoint":"https://ann:url-SECRET@h.example/svc",
    "body":"<e:Envelope xmlns:e='x'><e:Header><wsse:Security><wsse:UsernameToken><wsse:Username>ann</wsse:Username><wsse:Password Type='t#PasswordText'>typed-SECRET</wsse:Password></wsse:UsernameToken></wsse:Security></e:Header><e:Body/></e:Envelope>",
    "headers":[{"k":"Ocp-Apim-Subscription-Key","v":"apim-SECRET"},{"k":"X-Client-Secret","v":"client-SECRET"},{"k":"Authorization","v":"Bearer mixed-SECRET${suffix}"},{"k":"X-Trace","v":"trace-1"}]},
   {"id":"r2","name":"R2","endpoint":"https://plain.example/svc","body":"<login><pwd>business-SECRET</pwd></login>"}],
  "suites":[{"id":"s","name":"S","vars":[{"k":"password","v":"suite-SECRET"},{"k":"city","v":"Ljubljana"}],
    "cases":[{"id":"c","name":"C","data":"user,password\nann,row-SECRET","steps":[{"id":"t","type":"set","set":[{"k":"accessToken","v":"set-SECRET"},{"k":"keyword","v":"plain-word"}]}]}]}]}],
  "profiles":[{"id":"f","name":"F","proxy":"http://ann:proxy-SECRET@proxy.example:3128"}],
  "settings":{"headers":[{"k":"X-Functions-Key","v":"default-SECRET"}]},"envs":[]}`

// fileDump is what someone sees who copies the database's files.
func fileDump(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	files, _ := filepath.Glob(filepath.Join(dir, DBFile+"*"))
	for _, f := range files {
		c, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(c)
	}
	return b.String()
}

func reportSecrets(t *testing.T, what, dump string) {
	t.Helper()
	for _, part := range strings.Split(dump, "-SECRET")[:strings.Count(dump, "-SECRET")] {
		t.Errorf("%s: %s-SECRET can be read", what, part[strings.LastIndexFunc(part, func(r rune) bool { return !('a' <= r && r <= 'z') })+1:])
	}
}

func TestTypedSecretsAreNotReadableInTheDatabase(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SaveWorkspace([]byte(typedSecrets)); err != nil {
		t.Fatal(err)
	}
	reportSecrets(t, "workspace", rawDump(t, d))
	b, _ := d.Workspace()
	if strings.Count(string(b), "-SECRET") != strings.Count(typedSecrets, "-SECRET") {
		t.Errorf("not everything comes back:\n%s", b)
	}
	d.Close()
	reportSecrets(t, "database file", fileDump(t, dir))
}

func TestSentSecretsAreNotReadableInTheHistory(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.AddHistory(Entry{RequestID: "r", Endpoint: "https://ann:url-SECRET@h.example/svc?token=query-SECRET&x=1", ReqBody: "<login><pwd>business-SECRET</pwd></login>",
		ReqHeaders:  map[string]string{"X-Api-Key": "a-SECRET", "Ocp-Apim-Subscription-Key": "b-SECRET", "X-Client-Secret": "c-SECRET", "X-Trace": "trace-1"},
		RespHeaders: map[string]string{"X-Auth-Token": "d-SECRET", "Set-Cookie": "e-SECRET", "Server": "x"}, RespBody: "<ok/>"}); err != nil {
		t.Fatal(err)
	}
	l, _ := d.ListHistory(Query{RequestID: "r"})
	e, err := d.GetHistory(l[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if e.ReqBody != "<login><pwd>business-SECRET</pwd></login>" || e.ReqHeaders["X-Trace"] != "trace-1" || e.RespHeaders["Server"] != "x" || !strings.Contains(e.Endpoint, "x=1") {
		t.Errorf("the entry is no longer useful: %+v", e)
	}
	e.ReqBody = ""
	reportSecrets(t, "entry", strings.Join([]string{e.Endpoint, l[0].Endpoint, mapText(e.ReqHeaders), mapText(e.RespHeaders)}, " "))
	d.Close()
	reportSecrets(t, "database file", fileDump(t, dir))
}

func mapText(m map[string]string) string {
	var b strings.Builder
	for k, v := range m {
		b.WriteString(k + "=" + v + " ")
	}
	return b.String()
}

// What earlier versions left in the database, also in its unused pages, is cleaned up when it is opened.
func TestOldDatabasesAreCleanedOnce(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`PRAGMA secure_delete=OFF`,
		`INSERT INTO meta(k,v) VALUES('workspace','{"projects":[{"id":"p","name":"P","source":"https://ann:wsdl-SECRET@h.example/svc","requests":[]}]}')`,
		`INSERT INTO requests(project_id,id,pos,name,body,hash,updated) VALUES('p','r',0,'R','{"id":"r","name":"R","headers":[{"k":"X-Client-Secret","v":"client-SECRET"}]}','','')`,
		`INSERT INTO history(ts,endpoint,req_body,req_headers,resp_headers) VALUES('2026-01-01','https://ann:url-SECRET@h.example/','<login><pwd>business-SECRET</pwd></login>','{"X-Api-Key":"a-SECRET","X-Trace":"trace-1"}','{"X-Auth-Token":"d-SECRET"}')`,
		`INSERT INTO meta(k,v) VALUES('junk','deleted-SECRET')`, `DELETE FROM meta WHERE k='junk'`,
	} {
		if _, err := d.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.SetMeta("secrets", "v1"); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if !strings.Contains(fileDump(t, dir), "-SECRET") {
		t.Fatal("the test database is not like an old one")
	}
	if d, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	reportSecrets(t, "tables", rawDump(t, d))
	b, _ := d.Workspace()
	if !strings.Contains(string(b), "wsdl-SECRET") || !strings.Contains(string(b), "client-SECRET") {
		t.Errorf("the workspace lost its secrets: %s", b)
	}
	l, _ := d.ListHistory(Query{})
	e, err := d.GetHistory(l[0].ID)
	if err != nil || !strings.Contains(e.ReqBody, "business-SECRET") || e.ReqHeaders["X-Trace"] != "trace-1" {
		t.Errorf("the history lost its messages: %v %+v", err, e)
	}
	d.Close()
	reportSecrets(t, "database file", fileDump(t, dir))
}
