package projfile

import (
	"strings"
	"testing"
)

// A password that is only a ${variable} is not a secret: without it, nothing can fill the password in when the
// project runs from its folder, for example in CI. Anything around the variable may be one, so it still goes.
func TestPlaceholderPasswordsStay(t *testing.T) {
	project := map[string]any{"id": "p", "name": "P", "profileId": "c", "requests": []any{
		map[string]any{"id": "1", "name": "placeholder", "body": "<x/>",
			"auth":     map[string]any{"type": "basic", "username": "u", "password": "${basic.pw}"},
			"security": map[string]any{"password": "${password}", "signP12Password": "real-p12"}},
		map[string]any{"id": "2", "name": "mixed", "body": "<x/>",
			"auth":     map[string]any{"type": "bearer", "token": "real-token${suffix}"},
			"security": map[string]any{"password": "${a}real-pw${b}"}},
		map[string]any{"id": "3", "name": "odd", "body": "<x/>",
			"auth": map[string]any{"password": "${unclosed-pw", "token": "${}"}, "security": map[string]any{"password": "${two\nlines-pw}"}},
	}}
	profiles := []map[string]any{{"id": "c", "name": "Certs", "tls": map[string]any{"p12Password": "${p12}", "keyPem": "BEGIN KEY"}}}
	dir := t.TempDir()
	m := Build(project, profiles)
	if err := WriteDir(dir, m); err != nil {
		t.Fatal(err)
	}
	back, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(marshal(back))
	for _, keep := range []string{`"${basic.pw}"`, `"${password}"`, `"${p12}"`} {
		if !strings.Contains(raw, keep) {
			t.Errorf("placeholder %s was removed", keep)
		}
	}
	for _, secret := range []string{"real-", "-pw", "BEGIN KEY"} {
		if strings.Contains(raw, secret) {
			t.Errorf("project folder contains %q:\n%s", secret, raw)
		}
	}
	if len(m.SecretsRemoved) != 7 {
		t.Errorf("reported as removed: %v", m.SecretsRemoved)
	}
}
