package suite

import (
	"regexp"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

func TestApplyVarsShown(t *testing.T) {
	vars := map[string]string{"password": "p&<$1>", "apiKey": "k", "user": "ann", "empty_token": "", "note": "uses ${password}"}
	for _, escape := range []bool{false, true} {
		r := soapclient.Request{Endpoint: "https://h/${user}?k=${apiKey}", Action: "urn:${user}", Body: "<a>${user} ${password} ${note} ${empty_token}${missing} ${=uuid}</a>",
			Headers: map[string]string{"X-${user}": "${user}:${password}"}, Auth: soapclient.Auth{Password: "${password}"}}
		r.Transport.EscapeXML = escape
		plain := ApplyVars(r, vars)
		sent, shown := ApplyVarsShown(r, vars)
		id := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f-]{27}`)
		if id.ReplaceAllString(sent.Body, "") != id.ReplaceAllString(plain.Body, "") || sent.Endpoint != plain.Endpoint || sent.Headers["X-ann"] != "ann:p&<$1>" || sent.Auth.Password != "p&<$1>" || sent.Action != "urn:ann" {
			t.Errorf("escape %v: what is sent differs\n%+v\n%+v", escape, sent, plain)
		}
		if shown.Endpoint != "https://h/ann?k=${apiKey}" || shown.Headers["X-ann"] != "ann:${password}" || !strings.HasPrefix(shown.Body, "<a>ann ${password} uses ${password} ${missing} ") {
			t.Errorf("escape %v: shown: %+v", escape, shown)
		}
		if id.FindString(sent.Body) == "" || id.FindString(sent.Body) != id.FindString(shown.Body) {
			t.Error("the history shows another id than the one that was sent")
		}
	}
	if got := HideVars("dial https://h/?p=s%26cret: s&cret ann", map[string]string{"pwd": "s&cret", "user": "ann"}); got != "dial https://h/?p=${pwd}: ${pwd} ann" {
		t.Error(got)
	}
}
