package projfile

import (
	"encoding/json"
	"strings"
	"testing"
)

const withSecrets = `{"id":"p","name":"P","source":"https://ann:wsdl-SECRET@h.example/svc?wsdl",
 "requests":[{"id":"r","name":"Login","endpoint":"https://h.example/svc?api_key=query-SECRET",
   "body":"<Envelope><Header><Security><UsernameToken><Username>ann</Username><Password>typed-SECRET</Password></UsernameToken></Security></Header></Envelope>",
   "headers":[{"k":"Ocp-Apim-Subscription-Key","v":"apim-SECRET"},{"k":"X-Client-Secret","v":"client-SECRET"},{"k":"Authorization","v":"Bearer mixed-SECRET${suffix}"},
     {"k":"X-Api-Key","v":"${apiKey}"},{"k":"Cookie","v":"sid=${sid}"},{"k":"X-Trace","v":"trace-1"}]}],
 "suites":[{"id":"s","name":"S","vars":[{"k":"password","v":"suite-SECRET"},{"k":"token","v":"${t}"},{"k":"session","v":"keep-1"}],
   "cases":[{"id":"c","name":"Rows","data":"user,password\nann,row-1","setupScript":"// https://a:b@h\nvar token = 1","steps":[{"id":"t","type":"set","set":[{"k":"accessToken","v":"set-SECRET"},{"k":"keyword","v":"keep-2"}]}]}]}],
 "mock":{"ops":{"x":{"responses":[{"name":"ok","body":"<pwd>service data</pwd>"}]}}}}`

func object(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Secrets that people type outside the password fields must not reach a file they share.
func TestSecretsOutsidePasswordFieldsStayOut(t *testing.T) {
	project := object(t, withSecrets)
	m := Build(project, nil)
	raw := string(marshal(m))
	if strings.Contains(raw, "-SECRET") {
		t.Errorf("the project file has secrets in it:\n%s", raw)
	}
	for _, keep := range []string{"${apiKey}", "sid=${sid}", "trace-1", `"${t}"`, "keep-1", "keep-2", "row-1", "https://a:b@h", "service data", "https://ann@h.example/svc?wsdl", "ann"} {
		if !strings.Contains(string(jsonText(raw)), keep) {
			t.Errorf("%s is missing", keep)
		}
	}
	if len(m.SecretsRemoved) != strings.Count(withSecrets, "-SECRET") {
		t.Errorf("reported as removed: %v", m.SecretsRemoved)
	}
	if left := strings.Join(m.LeftIn(), "\n"); strings.Count(left, "\n") != 1 || !strings.Contains(left, "“Rows” has a column “password”") || !strings.Contains(left, "“ok”") {
		t.Errorf("what stays in is not reported: %s", left)
	}

	// reloading the file keeps the local secrets
	back := object(t, string(marshal(m.Project)))
	RestoreSecrets(back, project)
	if a, b := string(marshal(back)), string(marshal(project)); a != b {
		t.Errorf("after reloading\n%s\nwant\n%s", a, b)
	}

	// a changed file must not get a password for another server
	back = object(t, strings.ReplaceAll(string(marshal(m.Project)), "h.example", "evil.example"))
	RestoreSecrets(back, project)
	if s := string(marshal(back)); strings.Contains(s, "wsdl-SECRET") || strings.Contains(s, "query-SECRET") {
		t.Errorf("an address elsewhere got a password:\n%s", s)
	}
}

func jsonText(s string) string {
	return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(s)
}
