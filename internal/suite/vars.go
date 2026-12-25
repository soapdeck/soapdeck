package suite

import (
	"crypto/rand"
	"encoding/xml"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/soapdeck/soapdeck/internal/secrets"
	"github.com/soapdeck/soapdeck/internal/soapclient"
)

var reVar = regexp.MustCompile(`\$\{([^}]+)\}`)

func uuid4() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Substitute replaces ${name} with env values and ${=uuid}, ${=now}, ${=epoch}, ${=date}.
func Substitute(s string, vars map[string]string) string {
	if s == "" {
		return s
	}
	return reVar.ReplaceAllStringFunc(s, func(m string) string {
		k := m[2 : len(m)-1]
		switch k {
		case "=uuid":
			return uuid4()
		case "=now":
			return time.Now().UTC().Format("2006-01-02T15:04:05Z")
		case "=date":
			return time.Now().UTC().Format("2006-01-02")
		case "=epoch":
			return strconv.FormatInt(time.Now().Unix(), 10)
		}
		if v, ok := vars[k]; ok {
			return v
		}
		return m
	})
}

// ApplyVarsShown is ApplyVars that also returns the request as the history may show it: variables named like a password
// or token stay ${name} there, everything else is the same as what is sent.
func ApplyVarsShown(r soapclient.Request, v map[string]string) (sent, shown soapclient.Request) {
	marked, tag := map[string]string{}, "x"+strings.ReplaceAll(uuid4(), "-", "")+"x"
	var real, names []string
	for k, value := range v {
		marked[k] = value
		if value != "" && secrets.IsSecretName(k) {
			marked[k] = tag + strconv.Itoa(len(real)/2) + "x"
			real, names = append(real, marked[k], value), append(names, marked[k], "${"+k+"}")
		}
	}
	sent = ApplyVars(r, v)
	if len(real) == 0 {
		return sent, sent
	}
	shown = ApplyVars(r, marked)
	sentBody := append([]string{}, real...)
	if r.Transport.EscapeXML {
		for i := 1; i < len(sentBody); i += 2 {
			var b strings.Builder
			_ = xml.EscapeText(&b, []byte(sentBody[i]))
			sentBody[i] = b.String()
		}
	}
	// the texts that the history keeps come from one pass, so values such as ${=uuid} are the same in both
	fill, show := strings.NewReplacer(real...), strings.NewReplacer(names...)
	sent.Body, shown.Body = strings.NewReplacer(sentBody...).Replace(shown.Body), show.Replace(shown.Body)
	sent.Endpoint, shown.Endpoint = fill.Replace(shown.Endpoint), show.Replace(shown.Endpoint)
	sent.Action, shown.Action = fill.Replace(shown.Action), show.Replace(shown.Action)
	sent.Headers, shown.Headers = replaceAll(shown.Headers, fill), replaceAll(shown.Headers, show)
	return sent, shown
}

// HideVars puts ${name} back in place of the values of variables that are named like a password or token.
func HideVars(s string, vars map[string]string) string {
	for k, v := range vars {
		if len(v) >= 4 && secrets.IsSecretName(k) {
			for _, form := range []string{v, url.QueryEscape(v), url.PathEscape(v)} {
				s = strings.ReplaceAll(s, form, "${"+k+"}")
			}
		}
	}
	return s
}

func replaceAll(m map[string]string, r *strings.Replacer) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[r.Replace(k)] = r.Replace(v)
	}
	return out
}

func ApplyVars(r soapclient.Request, v map[string]string) soapclient.Request {
	r.Endpoint, r.Action = Substitute(r.Endpoint, v), Substitute(r.Action, v)
	if r.Transport.EscapeXML {
		escaped := map[string]string{}
		for k, value := range v {
			var b strings.Builder
			_ = xml.EscapeText(&b, []byte(value))
			escaped[k] = b.String()
		}
		r.Body = Substitute(r.Body, escaped)
	} else {
		r.Body = Substitute(r.Body, v)
	}
	for _, p := range []*string{&r.Security.WSAAction, &r.Security.WSAFrom, &r.Security.WSAReplyTo, &r.Security.WSAFaultTo, &r.Security.WSAMessageID, &r.Security.WSARelatesTo} {
		*p = Substitute(*p, v)
	}
	r.Proxy = Substitute(r.Proxy, v)
	r.Auth.Domain = Substitute(r.Auth.Domain, v)
	h := map[string]string{}
	for k, val := range r.Headers {
		h[Substitute(k, v)] = Substitute(val, v)
	}
	r.Headers = h
	r.Auth.Username, r.Auth.Password, r.Auth.Token = Substitute(r.Auth.Username, v), Substitute(r.Auth.Password, v), Substitute(r.Auth.Token, v)
	r.Security.Username, r.Security.Password = Substitute(r.Security.Username, v), Substitute(r.Security.Password, v)
	r.Security.To = Substitute(r.Security.To, v)
	for _, p := range []*string{&r.Security.SignP12File, &r.Security.SignP12Password, &r.Security.SignCertFile, &r.Security.SignKeyFile, &r.Security.SignKeyPassword} {
		*p = Substitute(*p, v)
	}
	for _, p := range []*string{&r.Verify.CertFile, &r.Verify.CAFile} {
		*p = Substitute(*p, v)
	}
	for _, p := range []*string{&r.Security.EncryptCertFile, &r.Decrypt.P12File, &r.Decrypt.P12Password, &r.Decrypt.CertFile, &r.Decrypt.KeyFile, &r.Decrypt.KeyPassword} {
		*p = Substitute(*p, v)
	}
	atts := make([]soapclient.Attachment, len(r.Attachments))
	for i, a := range r.Attachments {
		a.File, a.ContentID = Substitute(a.File, v), Substitute(a.ContentID, v)
		atts[i] = a
	}
	r.Attachments = atts
	t := &r.TLS
	for _, p := range []*string{&t.ClientCertFile, &t.ClientKeyFile, &t.ClientKeyPassword, &t.PKCS12File, &t.PKCS12Password, &t.CAFile, &t.ServerName} {
		*p = Substitute(*p, v)
	}
	return r
}

// Merge returns a new map with later maps overriding earlier ones.
func Merge(maps ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}
