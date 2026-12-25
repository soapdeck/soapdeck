// Package codegen turns a SoapDeck request into code for other tools and languages: curl, PowerShell,
// Python (requests, or zeep driven by the WSDL), Node.js, Java, C#, Go and PHP. Secrets become environment
// variable lookups unless inlined on purpose.
package codegen

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/soapdeck/soapdeck/internal/secrets"
	"github.com/soapdeck/soapdeck/internal/soapclient"
)

type Lang struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Syntax string `json:"syntax"` // for highlighting and file extensions
}

var Langs = []Lang{
	{"curl", "curl", "shell"},
	{"powershell", "PowerShell", "powershell"},
	{"python-requests", "Python · requests", "python"},
	{"python-zeep", "Python · zeep (WSDL)", "python"},
	{"node", "JavaScript · Node.js fetch", "javascript"},
	{"java", "Java · HttpClient", "java"},
	{"csharp", "C# · HttpClient", "csharp"},
	{"go", "Go · net/http", "go"},
	{"php", "PHP · cURL", "php"},
}

type Input struct {
	Request       soapclient.Request `json:"request"` // ${vars} already filled in
	Lang          string             `json:"lang"`
	Variables     map[string]string  `json:"variables"`     // explicit template inputs, separate from environment substitutions
	WithSecurity  bool               `json:"withSecurity"`  // put the WS-Security header in the body, built now
	InlineSecrets bool               `json:"inlineSecrets"` // write passwords and tokens into the code
	// for zeep
	WSDL      string `json:"wsdl"`
	Service   string `json:"service"`
	Port      string `json:"port"`
	Operation string `json:"operation"`
}

type Output struct {
	Lang   string   `json:"lang"`
	Syntax string   `json:"syntax"`
	Code   string   `json:"code"`
	Notes  []string `json:"notes"`
}

// secret is a value that the generated code reads from an environment variable (unless inlined).
type secret struct{ val, env string }

type prep struct {
	in       Input
	url      string
	body     string
	headers  [][2]string
	authType string // "", basic, bearer, digest, ntlm
	user     string
	domain   string
	pass     secret
	token    secret
	certFile string
	keyFile  string
	keyPass  secret
	p12File  string
	p12Pass  secret
	caFile   string
	insecure bool
	proxy    string
	timeout  int
	notes    []string
	envs     map[string]bool
}

func (p *prep) note(f string, a ...any) { p.notes = append(p.notes, fmt.Sprintf(f, a...)) }

func (p *prep) secret(v, env string) secret {
	if v == "" {
		return secret{}
	}
	if p.in.InlineSecrets {
		return secret{val: v}
	}
	p.envs[env] = true
	return secret{val: v, env: env}
}

var templateVar = regexp.MustCompile(`\$\{[^}]*\}`)

// parseTemplate parses an address that may hold ${variables}, which are not valid in every part of one. Each is replaced
// by a number (a port must be one), or by a word where the address starts with it. restore puts them back.
func parseTemplate(s string) (u *url.URL, restore func(string) string, err error) {
	back, mark := []string{}, "90734"
	for strings.Contains(s, mark) {
		mark += "1"
	}
	plain := templateVar.ReplaceAllStringFunc(s, func(v string) string {
		stand := fmt.Sprintf("%s%04d", mark, len(back))
		if len(back) == 0 && strings.HasPrefix(s, v+"://") {
			stand = "v" + stand
		}
		back = append(back, stand, v)
		return stand
	})
	u, err = url.Parse(plain)
	return u, strings.NewReplacer(back...).Replace, err
}

func newPrep(in Input) (*prep, error) {
	in.Request.Proxy = soapclient.ProxyURL(in.Request.Proxy)
	if !in.InlineSecrets {
		for _, field := range []*string{&in.Request.Endpoint, &in.Request.Proxy, &in.WSDL} {
			if u, restore, err := parseTemplate(*field); err == nil && u.User != nil {
				u.User = nil
				*field = restore(u.String())
			}
		}
	}
	r := in.Request
	p := &prep{in: in, url: r.Endpoint, body: r.Body, timeout: r.TimeoutSec, proxy: r.Proxy, envs: map[string]bool{}}
	if p.timeout <= 0 {
		p.timeout = 60
	}
	if p.proxy == "none" {
		p.proxy = ""
	}
	if _, _, err := parseTemplate(p.url); err != nil || p.url == "" || strings.HasPrefix(strings.TrimSpace(p.url), "-") { // a dash would make it an option to curl
		return nil, fmt.Errorf("the request needs an http(s) endpoint")
	}
	if v := templateVar.FindString(p.url); v != "" {
		p.note("The address holds a variable (%s): put its value in before running the code.", v)
	}
	sec := r.Security
	if sec.Reliable {
		p.note("WS-ReliableMessaging sequence negotiation is not included in the generated code.")
	}
	hasSec := sec.UsernameToken || sec.Timestamp || sec.Sign || sec.Encrypt || sec.Addressing
	if in.WithSecurity && hasSec {
		if sec.UsernameToken && sec.PasswordType != "digest" && !in.InlineSecrets {
			return nil, fmt.Errorf("this WS-Security header contains a plaintext password. Enable Inline secrets to include it")
		}
		b, err := soapclient.SecureEnvelope(p.body, sec, r.TLS, r.Action, r.Endpoint)
		if err != nil {
			return nil, fmt.Errorf("WS-Security: %w", err)
		}
		p.body = b
		if sec.Timestamp || sec.Sign || sec.Encrypt || (sec.UsernameToken && (sec.Nonce || sec.Created)) {
			p.note("The WS-Security header was built now: its timestamp, nonce and signature go stale, so most servers reject it after a few minutes. Generate the code again, or build the header in your code.")
		}
	} else if hasSec && in.Lang != "python-zeep" {
		p.note("WS-Security and WS-Addressing headers are not included. Tick \"Include WS-Security header\" to add them as SoapDeck builds them.")
	}
	if r.Packaging != "" {
		p.note("Attachments (%s) are not included: the code sends the plain SOAP envelope.", strings.ToUpper(r.Packaging))
	}
	ct := "text/xml; charset=utf-8"
	if r.SOAPVersion == "1.2" {
		ct = "application/soap+xml; charset=utf-8"
		if r.Action != "" && !r.Transport.SkipAction {
			ct += `; action="` + r.Action + `"`
		}
	}
	custom := map[string]string{}
	var keys []string
	for k, v := range r.Headers {
		if r.Transport.SkipAction && strings.EqualFold(k, "SOAPAction") {
			continue
		}
		if strings.TrimSpace(k) == "" {
			continue
		}
		if strings.EqualFold(k, "Content-Type") {
			ct = v
			continue
		}
		if !in.InlineSecrets && secrets.IsSecretHeader(k) {
			v = "(hidden)"
			p.note("Replace the hidden %s header before running the code.", k)
		}
		custom[k] = v
		keys = append(keys, k)
	}
	sort.Strings(keys)
	p.headers = append(p.headers, [2]string{"Content-Type", ct})
	if r.Transport.Encoding != "" && r.Transport.Encoding != "utf-8" {
		p.note("Generated examples use UTF-8. Adapt the body encoding and Content-Type for %s.", r.Transport.Encoding)
	}
	if r.Transport.TimeoutSec > 0 {
		p.timeout = r.Transport.TimeoutSec
	}
	if r.SOAPVersion != "1.2" && !r.Transport.SkipAction {
		if _, own := custom["SOAPAction"]; !own {
			p.headers = append(p.headers, [2]string{"SOAPAction", `"` + r.Action + `"`})
		}
	}
	for _, k := range keys {
		if strings.EqualFold(k, "Authorization") && r.Auth.Type != "" && r.Auth.Type != "none" {
			continue
		}
		p.headers = append(p.headers, [2]string{k, custom[k]})
	}
	switch r.Auth.Type {
	case "kerberos":
		p.note("Configure HTTP Negotiate (Kerberos) in your client before running this example.")
	case "basic", "digest", "ntlm":
		p.authType, p.user, p.domain = r.Auth.Type, r.Auth.Username, r.Auth.Domain
		p.pass = p.secret(r.Auth.Password, "SOAP_PASSWORD")
	case "bearer":
		p.authType = "bearer"
		p.token = p.secret(r.Auth.Token, "SOAP_TOKEN")
	}
	t := r.TLS
	p.certFile, p.keyFile, p.p12File, p.caFile = t.ClientCertFile, t.ClientKeyFile, t.PKCS12File, t.CAFile
	p.keyPass = p.secret(t.ClientKeyPassword, "SOAP_KEY_PASSWORD")
	p.p12Pass = p.secret(t.PKCS12Password, "SOAP_P12_PASSWORD")
	p.insecure = t.InsecureSkipVerify
	if t.ClientCertPEM != "" || t.ClientKeyPEM != "" {
		p.note("The client certificate is stored inside SoapDeck: save it as client.crt and client.key next to the code.")
		if p.certFile == "" {
			p.certFile, p.keyFile = "client.crt", "client.key"
		}
	}
	if t.CAPEM != "" && p.caFile == "" {
		p.note("The trusted CA is stored inside SoapDeck: save it as ca.pem next to the code.")
		p.caFile = "ca.pem"
	}
	if t.SkipHostnameCheck {
		p.note("The connection profile skips the host name check; the generated code checks it.")
	}
	if t.ServerName != "" {
		p.note("The connection profile overrides the TLS server name (%s); the generated code does not.", t.ServerName)
	}
	return p, nil
}

// dropControls leaves out control characters, which XML 1.0 does not allow. In a terminal they can end the paste
// early, and the shell would run the rest.
func (p *prep) dropControls() {
	dropped := false
	fix := func(fields ...*string) {
		for _, f := range fields {
			s := strings.Map(func(r rune) rune {
				if unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' {
					return -1
				}
				return r
			}, *f)
			dropped = dropped || s != *f
			*f = s
		}
	}
	fix(&p.url, &p.body, &p.user, &p.domain, &p.pass.val, &p.token.val, &p.certFile, &p.keyFile, &p.keyPass.val, &p.p12File, &p.p12Pass.val, &p.caFile, &p.proxy)
	for i := range p.headers {
		fix(&p.headers[i][0], &p.headers[i][1])
	}
	if dropped {
		p.note("The request holds control characters, which are left out of the code.")
	}
}

func (p *prep) envNote() {
	if len(p.envs) == 0 {
		return
	}
	var e []string
	for k := range p.envs {
		e = append(e, k)
	}
	sort.Strings(e)
	p.note("Set %s in the environment before running it (or tick \"Inline secrets\").", strings.Join(e, ", "))
}

// Generate writes the request as code in the chosen language.
func Generate(in Input) (*Output, error) {
	var lang *Lang
	for i := range Langs {
		if Langs[i].ID == in.Lang {
			lang = &Langs[i]
		}
	}
	if lang == nil {
		return nil, fmt.Errorf("unknown language %q", in.Lang)
	}
	p, err := newPrep(in)
	if err != nil {
		return nil, err
	}
	p.dropControls()
	var code string
	switch in.Lang {
	case "curl":
		code = p.curl()
	case "powershell":
		code = p.powershell()
	case "python-requests":
		code = p.pyRequests()
	case "python-zeep":
		code, err = p.pyZeep()
	case "node":
		code = p.node()
	case "java":
		code = p.java()
	case "csharp":
		code = p.csharp()
	case "go":
		code = p.goCode()
	case "php":
		code = p.php()
	}
	if err != nil {
		return nil, err
	}
	p.envNote()
	if p.notes == nil {
		p.notes = []string{}
	}
	return &Output{Lang: lang.ID, Syntax: lang.Syntax, Code: code, Notes: p.notes}, nil
}

// lines joins code lines with newlines and ends with one.
type lines []string

func (l *lines) add(f string, a ...any) {
	if len(a) == 0 {
		*l = append(*l, f)
		return
	}
	*l = append(*l, fmt.Sprintf(f, a...))
}
func (l lines) String() string { return strings.Join(l, "\n") + "\n" }
