package suite

import (
	"reflect"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

// Variables are filled in every field that a person types, so a new field cannot be forgotten.
func TestVariablesAreFilledInEverywhere(t *testing.T) {
	choices := map[string]bool{"SOAPVersion": true, "Packaging": true, "Auth.Type": true, "Security.PasswordType": true, "Security.DigestAlg": true, "Security.KeyRef": true,
		"Security.BlockAlg": true, "Security.KeyTransport": true, "Security.OAEPDigest": true, "Security.EncKeyRef": true, "Security.WSAVersion": true, "Transport.Encoding": true,
		"TLS.MinVersion": true, "TLS.MaxVersion": true}
	var r soapclient.Request
	r.Headers = map[string]string{"X-${v}": "${v}"}
	r.Attachments = []soapclient.Attachment{{File: "${v}", ContentID: "${v}"}}
	var fill func(v reflect.Value, name string, check func(name string, f reflect.Value))
	fill = func(v reflect.Value, name string, check func(string, reflect.Value)) {
		for i := range v.NumField() {
			f, n := v.Field(i), name+v.Type().Field(i).Name
			switch {
			case f.Kind() == reflect.Struct:
				fill(f, n+".", check)
			case f.Kind() == reflect.String && !choices[n] && !strings.HasSuffix(n, "PEM"):
				check(n, f)
			}
		}
	}
	fill(reflect.ValueOf(&r).Elem(), "", func(_ string, f reflect.Value) { f.SetString("a-${v}") })
	got := ApplyVars(r, map[string]string{"v": "1"})
	fill(reflect.ValueOf(&got).Elem(), "", func(n string, f reflect.Value) {
		if f.String() != "a-1" {
			t.Errorf("%s = %q", n, f.String())
		}
	})
	if got.Headers["X-1"] != "1" || got.Attachments[0].File != "1" || got.Attachments[0].ContentID != "1" {
		t.Errorf("%v %v", got.Headers, got.Attachments)
	}
}
