package codegen

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/beevik/etree"
)

var pyIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var pyKeywords = map[string]bool{"False": true, "None": true, "True": true, "and": true, "as": true, "assert": true, "async": true, "await": true,
	"break": true, "class": true, "continue": true, "def": true, "del": true, "elif": true, "else": true, "except": true, "finally": true,
	"for": true, "from": true, "global": true, "if": true, "import": true, "in": true, "is": true, "lambda": true, "nonlocal": true,
	"not": true, "or": true, "pass": true, "raise": true, "return": true, "try": true, "while": true, "with": true, "yield": true}

// pyValue renders an element as a Python value for zeep: text for simple content, a dict for children and
// attributes, a list where an element repeats.
func pyValue(e *etree.Element, indent string) string {
	type field struct {
		name string
		vals []string
	}
	var fields []*field
	by := map[string]*field{}
	add := func(name, v string) {
		f := by[name]
		if f == nil {
			f = &field{name: name}
			by[name] = f
			fields = append(fields, f)
		}
		f.vals = append(f.vals, v)
	}
	for _, a := range e.Attr {
		if a.Space == "xmlns" || a.Key == "xmlns" || a.Space == "xsi" {
			continue
		}
		add(a.Key, pyq(a.Value))
	}
	kids := e.ChildElements()
	for _, c := range kids {
		add(c.Tag, pyValue(c, indent+"    "))
	}
	if len(kids) == 0 {
		if len(fields) == 0 {
			if nilAttr(e) {
				return "None"
			}
			return pyq(strings.TrimSpace(e.Text()))
		}
		if t := strings.TrimSpace(e.Text()); t != "" {
			add("_value_1", pyq(t))
		}
	}
	var b strings.Builder
	b.WriteString("{\n")
	for _, f := range fields {
		v := f.vals[0]
		if len(f.vals) > 1 {
			v = "[" + strings.Join(f.vals, ", ") + "]"
		}
		fmt.Fprintf(&b, "%s    %s: %s,\n", indent, pyq(f.name), v)
	}
	b.WriteString(indent + "}")
	return b.String()
}

func nilAttr(e *etree.Element) bool {
	for _, a := range e.Attr {
		if a.Key == "nil" && a.Value == "true" {
			return true
		}
	}
	return false
}

func localChild(e *etree.Element, name string) *etree.Element {
	if e == nil {
		return nil
	}
	for _, c := range e.ChildElements() {
		if c.Tag == name {
			return c
		}
	}
	return nil
}

// zeepArgs turns the request body into the keyword arguments of the operation call.
func (p *prep) zeepArgs() []string {
	doc := etree.NewDocument()
	if err := doc.ReadFromString(p.in.Request.Body); err != nil {
		p.note("The request body is not XML, so the call has no arguments.")
		return nil
	}
	body := localChild(localChild(doc.Root(), "Body"), "Body")
	if body == nil {
		body = localChild(doc.Root(), "Body")
	}
	if body == nil {
		p.note("The request has no SOAP Body, so the call has no arguments.")
		return nil
	}
	if h := localChild(doc.Root(), "Header"); h != nil {
		for _, c := range h.ChildElements() {
			if c.Tag != "Security" && c.Space != "wsa" && len(c.ChildElements())+len(strings.TrimSpace(c.Text())) > 0 {
				p.note("The request has SOAP headers (%s): pass them with _soapheaders={...} in the call.", c.Tag)
				break
			}
		}
	}
	parts := body.ChildElements()
	var src *etree.Element
	if len(parts) == 1 {
		src = parts[0] // document/literal wrapped and rpc: the wrapper's children are the arguments
	} else if len(parts) > 1 {
		p.note("The body holds several parts: check the argument names against the operation's message parts.")
	}
	var args []string
	if src != nil {
		for _, a := range src.Attr {
			if a.Space == "xmlns" || a.Key == "xmlns" {
				continue
			}
			args = append(args, kw(a.Key, pyq(a.Value)))
		}
		counts := map[string]int{}
		for _, c := range src.ChildElements() {
			counts[c.Tag]++
		}
		seen := map[string]bool{}
		for _, c := range src.ChildElements() {
			if seen[c.Tag] {
				continue
			}
			seen[c.Tag] = true
			if counts[c.Tag] > 1 {
				var vs []string
				for _, d := range src.ChildElements() {
					if d.Tag == c.Tag {
						vs = append(vs, pyValue(d, "    "))
					}
				}
				args = append(args, kw(c.Tag, "["+strings.Join(vs, ", ")+"]"))
				continue
			}
			args = append(args, kw(c.Tag, pyValue(c, "    ")))
		}
	} else {
		for _, c := range parts {
			args = append(args, kw(c.Tag, pyValue(c, "    ")))
		}
	}
	return args
}

func kw(name, v string) string {
	if pyIdent.MatchString(name) && !pyKeywords[name] {
		return name + "=" + v
	}
	return "**{" + pyq(name) + ": " + v + "}"
}

func (p *prep) pyZeep() (string, error) {
	if strings.TrimSpace(p.in.WSDL) == "" || p.in.Operation == "" {
		return "", fmt.Errorf("zeep needs the request's WSDL and operation: pick an operation of a WSDL project")
	}
	wsdl := p.in.WSDL
	if strings.HasPrefix(strings.TrimLeft(wsdl, "\ufeff \t\r\n"), "<") {
		p.note("The WSDL was pasted into SoapDeck: save it as service.wsdl next to the code.")
		wsdl = "service.wsdl"
	}
	imports := []string{"from requests import Session", "from zeep import Client", "from zeep.transports import Transport"}
	auth := p.pyAuth(&imports)
	cert, verify := p.pyTLS()
	sec := p.in.Request.Security
	wsse := ""
	if sec.UsernameToken {
		imports = append(imports, "from zeep.wsse.username import UsernameToken")
		pw := p.secret(sec.Password, "SOAP_WSS_PASSWORD")
		wsse = "UsernameToken(" + pyq(sec.Username) + ", " + pw.py()
		if sec.PasswordType == "digest" {
			wsse += ", use_digest=True"
		}
		wsse += ")"
	}
	if sec.Sign {
		if sec.SignCertFile != "" && sec.SignKeyFile != "" {
			imports = append(imports, "from zeep.wsse.signature import Signature  # pip install zeep[xmlsec]")
			sig := "Signature(" + pyq(sec.SignKeyFile) + ", " + pyq(sec.SignCertFile)
			if sec.SignKeyPassword != "" {
				sig += ", " + p.secret(sec.SignKeyPassword, "SOAP_SIGN_KEY_PASSWORD").py()
			}
			sig += ")"
			if wsse != "" {
				wsse = "[" + wsse + ", " + sig + "]"
			} else {
				wsse = sig
			}
		} else {
			p.note("zeep signs with PEM key and certificate files: set them on the Security tab (PKCS#12 and the mTLS identity are not carried over).")
		}
	}
	if sec.Encrypt {
		p.note("WS-Security encryption is not carried over to zeep.")
	}
	if sec.Addressing {
		imports = append(imports, "from zeep.wsa import WsAddressingPlugin")
	}
	var l lines
	if p.usesEnv() {
		l.add("import os")
		l.add("")
	}
	for _, i := range imports {
		l.add("%s", i)
	}
	l.add("")
	l.add("session = Session()")
	if auth != "" {
		l.add("session.auth = %s", auth)
	}
	if cert != "" {
		l.add("session.cert = %s", cert)
	}
	if verify != "" {
		l.add("session.verify = %s", verify)
	}
	if p.proxy != "" {
		l.add(`session.proxies = {"http": %s, "https": %s}`, pyq(p.proxy), pyq(p.proxy))
	}
	extra := map[string]string{}
	for _, h := range p.headers {
		if h[0] != "Content-Type" && h[0] != "SOAPAction" {
			extra[h[0]] = h[1]
		}
	}
	if p.authType == "bearer" {
		l.add(`session.headers["Authorization"] = "Bearer " + %s`, p.token.py())
	}
	for _, h := range p.headers {
		if _, ok := extra[h[0]]; ok {
			l.add("session.headers[%s] = %s", pyq(h[0]), pyHeader(h[1]))
		}
	}
	l.add("")
	l.add("client = Client(")
	l.add("    %s,", pyq(wsdl))
	l.add("    transport=Transport(session=session, timeout=%d),", p.timeout)
	if wsse != "" {
		l.add("    wsse=%s,", wsse)
	}
	if sec.Addressing {
		l.add("    plugins=[WsAddressingPlugin()],")
	}
	l.add(")")
	if p.in.Service != "" && p.in.Port != "" {
		l.add("service = client.bind(%s, %s)", pyq(p.in.Service), pyq(p.in.Port))
	} else {
		l.add("service = client.service")
	}
	l.add("# send to the endpoint SoapDeck uses, rather than the WSDL's address")
	l.add("service = client.create_service(service._binding.name, %s)", pyq(p.url))
	l.add("")
	args := p.zeepArgs()
	op := p.in.Operation
	call := "service." + op
	if !pyIdent.MatchString(op) || pyKeywords[op] {
		call = "service[" + pyq(op) + "]"
	}
	if len(args) == 0 {
		l.add("result = %s()", call)
	} else {
		l.add("result = %s(", call)
		for _, a := range args {
			l.add("    %s,", a)
		}
		l.add(")")
	}
	l.add("print(result)")
	p.note("Values come from the request body as text; zeep converts them to the schema's types. \"?\" placeholders are sent as they are.")
	return l.String(), nil
}
