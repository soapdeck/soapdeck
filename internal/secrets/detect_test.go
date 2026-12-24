package secrets

import "testing"

func TestSecretNames(t *testing.T) {
	for _, c := range []struct {
		name             string
		variable, header bool
	}{
		{"password", true, true}, {"DB_PASSWORD", true, true}, {"userPwd", true, true}, {"clientSecret", true, true}, {"accessToken", true, true}, {"token", true, true},
		{"apiKey", true, true}, {"api_key", true, true}, {"pin", true, true}, {"card-pin", true, true},
		{"Authorization", true, true}, {"Proxy-Authorization", true, true}, {"Cookie", true, true}, {"Set-Cookie", true, true},
		{"Ocp-Apim-Subscription-Key", true, true}, {"X-Client-Secret", true, true}, {"X-Functions-Key", true, true}, {"X-Amz-Security-Token", true, true},
		{"X-Auth", false, true}, {"X-Session-Id", false, true}, {"X-Signature", false, true}, {"X-Auth-User", false, true},
		{"host", false, false}, {"keyword", false, false}, {"tokenCount", false, true}, {"spin", false, false}, {"author", false, false}, {"X-Author", false, false},
		{"SOAPAction", false, false}, {"X-Trace", false, false}, {"Content-Type", false, false}, {"Idempotency-Key", false, false}, {"monkeys", false, false},
	} {
		if got := IsSecretName(c.name); got != c.variable {
			t.Errorf("variable %s: %v", c.name, got)
		}
		if got := IsSecretHeader(c.name); got != c.header {
			t.Errorf("header %s: %v", c.name, got)
		}
	}
	for v, want := range map[string]bool{"": false, "${a}": false, "Bearer ${t}": false, "Basic ${u}:${p}": false, "Bearer x": true, "${a}x": true, "x${a}": true, "pw": true, "${open": true} {
		if Literal(v) != want {
			t.Errorf("Literal(%q) = %v", v, !want)
		}
	}
}

func token(pw string) string {
	return `<w:UsernameToken><w:Username>u</w:Username><w:Password Type="x#PasswordText">` + pw + `</w:Password></w:UsernameToken>`
}

func TestStripAndRestoreText(t *testing.T) {
	for _, c := range []struct{ field, full, stripped string }{
		{"source", "https://ann:pw@h/a?wsdl", "https://ann@h/a?wsdl"},
		{"endpoint", "https://ann:${pw}@h/a", "https://ann:${pw}@h/a"},
		{"endpoint", "https://h/a?x=1&api_key=k&y=2", "https://h/a?x=1&api_key=&y=2"},
		{"endpoint", "https://h/a?token=${t}", "https://h/a?token=${t}"},
		{"endpoint", "https://h/a:b@c", "https://h/a:b@c"},
		{"proxy", "ann:pw@proxy:3128", "ann@proxy:3128"},
		{"proxy", "http://proxy:3128", "http://proxy:3128"},
		{"body", "<a>" + token("pw") + token("${pw}") + "</a>", "<a>" + token("") + token("${pw}") + "</a>"},
		{"body", "<a><Password>field of the service</Password></a>", "<a><Password>field of the service</Password></a>"},
		{"body", `<w:UsernameToken><w:Password Type="x#PasswordDigest">hash=</w:Password></w:UsernameToken>`, `<w:UsernameToken><w:Password Type="x#PasswordDigest">hash=</w:Password></w:UsernameToken>`},
		{"name", "see https://ann:pw@h for more", "see https://ann:pw@h for more"},
	} {
		if got := StripText(c.field, c.full); got != c.stripped {
			t.Errorf("strip %s\n got %s\nwant %s", c.full, got, c.stripped)
		}
		if got := RestoreText(c.field, c.stripped, c.full); got != c.full {
			t.Errorf("restore %s\n got %s\nwant %s", c.stripped, got, c.full)
		}
	}
	// after a change on one side
	for _, c := range []struct{ field, now, old, want string }{
		{"endpoint", "https://ann@h/new?api_key=&n=1", "https://ann:pw@h/a?api_key=k", "https://ann:pw@h/new?api_key=k&n=1"},
		{"endpoint", "https://ann@evil/a?api_key=", "https://ann:pw@h/a?api_key=k", "https://ann@evil/a?api_key="},
		{"endpoint", "http://ann@h/a", "https://ann:pw@h/a", "http://ann@h/a"},
		{"endpoint", "https://bob@h/a", "https://ann:pw@h/a", "https://bob@h/a"},
		{"body", "<b>" + token("") + "</b>", "<a>" + token("pw") + "</a>", "<b>" + token("pw") + "</b>"},
		{"body", "<b>" + token(Hidden) + "</b>", "<a/>", "<b>" + token("") + "</b>"},
		{"body", "<b>" + token("other") + "</b>", "<a>" + token("pw") + "</a>", "<b>" + token("other") + "</b>"},
	} {
		if got := RestoreText(c.field, c.now, c.old); got != c.want {
			t.Errorf("restore %s from %s\n got %s\nwant %s", c.now, c.old, got, c.want)
		}
	}
}
