package codegen

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"text/template"
)

type Template struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Syntax      string `json:"syntax"`
	Extension   string `json:"extension"`
	Source      string `json:"template"`
	Enabled     bool   `json:"enabled"`
}

var extension = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,20}$`)

func (t Template) Validate() error {
	if strings.TrimSpace(t.Name) == "" {
		return fmt.Errorf("enter a template name")
	}
	if !extension.MatchString(t.Extension) {
		return fmt.Errorf("enter a file extension without a dot, for example rb")
	}
	_, err := t.parse()
	return err
}

func (t Template) parse() (*template.Template, error) {
	if strings.TrimSpace(t.Source) == "" || len(t.Source) > 256<<10 {
		return nil, fmt.Errorf("template must be nonempty and at most 256 KiB")
	}
	return template.New("code").Option("missingkey=error").Funcs(template.FuncMap{
		"upper": strings.ToUpper, "lower": strings.ToLower, "quote": strconv.Quote,
		"rubyQuote": func(s string) string { return strings.ReplaceAll(strconv.Quote(s), "#", `\#`) },
		"json":      func(v any) (string, error) { b, err := json.Marshal(v); return string(b), err },
		"base64":    func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) },
		"urlencode": url.QueryEscape, "xmlEscape": template.HTMLEscapeString,
		"replace": func(old, new, s string) (string, error) {
			if len(new) > len(old) && strings.Count(s, old) > (maxCode-len(s))/(len(new)-len(old)) {
				return "", fmt.Errorf("replacement too large")
			}
			return strings.ReplaceAll(s, old, new), nil
		},
		"indent": func(n int, s string) (string, error) {
			if n < 0 || n > 256 || (strings.Count(s, "\n")+1)*n > maxCode {
				return "", fmt.Errorf("invalid indentation")
			}
			pad := strings.Repeat(" ", n)
			return pad + strings.ReplaceAll(s, "\n", "\n"+pad), nil
		},
	}).Parse(t.Source)
}

const maxCode = 8 << 20

type codeBuffer struct{ b strings.Builder }

func (w *codeBuffer) Write(b []byte) (int, error) {
	if len(b) > maxCode-w.b.Len() {
		return 0, fmt.Errorf("generated code exceeds 8 MiB")
	}
	return w.b.Write(b)
}

func (s secret) reference() string {
	if s.env != "" {
		return "${" + s.env + "}"
	}
	return s.val
}

func (t Template) Render(in Input) (*Output, error) {
	tmpl, err := t.parse()
	if err != nil {
		return nil, err
	}
	in.Lang = t.ID
	p, err := newPrep(in)
	if err != nil {
		return nil, err
	}
	p.dropControls()
	type header struct{ Name, Value string }
	var headers []header
	for _, h := range p.headers {
		headers = append(headers, header{h[0], h[1]})
	}
	// Never expose prep or Input, even to template functions like printf and json.
	data := map[string]any{
		"Endpoint": p.url, "Method": "POST", "Headers": headers, "Body": p.body, "Action": in.Request.Action, "SOAPVersion": in.Request.SOAPVersion,
		"Operation": in.Operation, "Port": in.Port, "Service": in.Service, "WSDL": in.WSDL,
		"Timeout": p.timeout, "Proxy": p.proxy, "Variables": in.Variables,
		"Auth": map[string]string{"Type": p.authType, "Username": p.user, "Domain": p.domain, "Password": p.pass.reference(), "Token": p.token.reference()},
		"TLS":  map[string]any{"CertFile": p.certFile, "KeyFile": p.keyFile, "CAFile": p.caFile, "P12File": p.p12File, "Insecure": p.insecure, "KeyPassword": p.keyPass.reference(), "P12Password": p.p12Pass.reference()},
	}
	var w codeBuffer
	if err := tmpl.Execute(&w, data); err != nil {
		return nil, err
	}
	p.envNote()
	return &Output{Lang: t.ID, Syntax: t.Syntax, Code: w.b.String(), Notes: append([]string{}, p.notes...)}, nil
}
