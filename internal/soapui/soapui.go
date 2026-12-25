// Package soapui converts SoapUI projects (soapui-project.xml) into SoapDeck projects: interfaces and their
// WSDL (from SoapUI's cached copy when present, so no network is needed), requests with headers, Basic auth,
// WS-Security UsernameToken and WS-Addressing, test suites with request, delay, properties and property
// transfer steps, the common assertions, and project properties as an environment. Anything that has no
// SoapDeck equivalent (such as Groovy scripts) is listed in the warnings.
package soapui

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/beevik/etree"

	"github.com/soapdeck/soapdeck/internal/projfile"
	"github.com/soapdeck/soapdeck/internal/suite"
)

// Result is what an import produced. Each project is a manifest whose Files hold the WSDL/XSD documents
// (relative to the project) when SoapUI had them cached.
type Result struct {
	Projects []*projfile.Manifest `json:"projects"`
	Envs     []map[string]any     `json:"envs"`
	Warnings []string             `json:"warnings"`
}

// Is reports whether data looks like a SoapUI project.
func Is(data []byte) bool {
	head := data
	if len(head) > 4096 {
		head = head[:4096]
	}
	return regexp.MustCompile(`<([A-Za-z0-9_]+:)?soapui-project[\s>]`).Match(head)
}

func newID() string { b := make([]byte, 4); _, _ = rand.Read(b); return hex.EncodeToString(b) }

func kids(e *etree.Element, tag string) []*etree.Element {
	var out []*etree.Element
	if e == nil {
		return nil
	}
	for _, c := range e.ChildElements() {
		if c.Tag == tag {
			out = append(out, c)
		}
	}
	return out
}

func kid(e *etree.Element, tag string) *etree.Element {
	if k := kids(e, tag); len(k) > 0 {
		return k[0]
	}
	return nil
}

func text(e *etree.Element, tag string) string {
	if k := kid(e, tag); k != nil {
		return strings.TrimSpace(k.Text())
	}
	return ""
}

func rawText(e *etree.Element, tag string) string {
	if k := kid(e, tag); k != nil {
		return k.Text()
	}
	return ""
}

func attr(e *etree.Element, name string) string {
	if e == nil {
		return ""
	}
	for _, a := range e.Attr {
		if a.Key == name {
			return a.Value
		}
	}
	return ""
}

type importer struct {
	warn        map[string]bool
	warnings    []string
	pendingReqs []any                     // requests made for the test steps of the case being converted
	mockSteps   []*etree.Element          // Mock Response test steps, turned into mock services at the end
	names       map[string]bool           // names of the properties in the project
	logins      map[string]*etree.Element // the logins set per endpoint
}

func (im *importer) warnf(format string, a ...any) {
	s := fmt.Sprintf(format, a...)
	if !im.warn[s] {
		im.warn[s] = true
		im.warnings = append(im.warnings, s)
	}
}

var (
	reScoped = regexp.MustCompile(`\$\{#(?:Project|TestSuite|TestCase|MockService|MockResponse)#([^}]+)\}`)
	reOuter  = regexp.MustCompile(`\$\{#(Global|Env|System)#([^}]+)\}`)
	reScript = regexp.MustCompile(`\$\{=[^}]*\}`)
	reStep   = regexp.MustCompile(`\$\{[^#}=$][^}]*#[^}]+\}`)
)

var outer = map[string]string{
	"Global": "SoapUI's global properties", "Env": "the environment variables of the computer", "System": "Java's system properties",
}

// expand rewrites SoapUI property expansions: ${#Project#name} and the other scopes become ${name}. Values that SoapUI
// takes from outside the project are not in the file, so the warning says which to add.
func (im *importer) expand(s, where string) string {
	s = reOuter.ReplaceAllStringFunc(s, func(m string) string {
		x := reOuter.FindStringSubmatch(m)
		name := x[2]
		if im.names[name] { // the project has its own value under this name
			name = strings.ToLower(x[1]) + "_" + name
		}
		im.warnf("%s in %s comes from %s, which are not in the project file: add the variable ${%s} to an environment", m, where, outer[x[1]], name)
		return "${" + name + "}"
	})
	s = reScoped.ReplaceAllString(s, "$${$1}")
	if reScript.MatchString(s) {
		im.warnf("%s uses a Groovy expression ${=…}, which SoapDeck cannot run: left as text", where)
	}
	if reStep.MatchString(s) {
		im.warnf("%s reads another step's value (${Step#Property}): use a property transfer or an extraction instead", where)
	}
	return s
}

func (im *importer) properties(e *etree.Element, where string) []any {
	out := []any{}
	for _, p := range kids(kid(e, "properties"), "property") {
		if n := text(p, "name"); n != "" {
			out = append(out, map[string]any{"k": n, "v": im.expand(text(p, "value"), fmt.Sprintf("property %q of %s", n, where))})
		}
	}
	return out
}

type iface struct {
	name       string
	soapVer    string
	definition string
	endpoints  []string
	el         *etree.Element
}

type group struct {
	m       *projfile.Manifest
	ifaces  map[string]*iface
	actions map[string]string // interface/op -> SOAPAction
	names   map[string]bool   // request names taken
}

var reLineEnd = regexp.MustCompile(`(?:\\r)+\n`)

// lineEnds removes the \r that SoapUI on Windows spells out before each line break, everywhere in the project.
func lineEnds(e *etree.Element) {
	for _, c := range e.Child {
		switch c := c.(type) {
		case *etree.Element:
			lineEnds(c)
		case *etree.CharData:
			c.Data = reLineEnd.ReplaceAllString(c.Data, "\n")
		}
	}
}

// Convert reads a SoapUI project file.
func Convert(data []byte) (*Result, error) {
	doc := etree.NewDocument()
	if err := doc.ReadFromBytes(data); err != nil {
		return nil, fmt.Errorf("not a readable SoapUI project: %w", err)
	}
	root := doc.Root()
	if root == nil || root.Tag != "soapui-project" {
		return nil, errors.New("not a SoapUI project (no soapui-project element)")
	}
	lineEnds(root)
	if kid(root, "encryptedContent") != nil {
		return nil, errors.New("this SoapUI project is password-protected: remove the project password in SoapUI, save, and import again")
	}
	im := &importer{warn: map[string]bool{}, names: map[string]bool{}, logins: map[string]*etree.Element{}}
	for _, p := range root.FindElements("//properties/property") {
		im.names[text(p, "name")] = true
	}
	for _, ep := range kids(kid(root, "endpointStrategy"), "endpoint") {
		im.logins[strings.ToLower(strings.TrimSpace(ep.Text()))] = ep
	}
	res := &Result{}
	pname := attr(root, "name")
	if pname == "" {
		pname = "SoapUI project"
	}

	// interfaces, grouped by WSDL so a WSDL with SOAP 1.1 and 1.2 bindings stays one project
	var groups []*group
	byDef := map[string]*group{}
	byIface := map[string]*group{}
	for _, ie := range kids(root, "interface") {
		t := attr(ie, "type")
		if strings.Contains(t, "Rest") {
			im.warnf("REST interface %q skipped: SoapDeck is for SOAP", attr(ie, "name"))
			continue
		}
		in := &iface{name: attr(ie, "name"), soapVer: "1.1", definition: attr(ie, "definition"), el: ie}
		if attr(ie, "soapVersion") == "1_2" {
			in.soapVer = "1.2"
		}
		for _, ep := range kids(kid(ie, "endpoints"), "endpoint") {
			in.endpoints = append(in.endpoints, strings.TrimSpace(ep.Text()))
		}
		key := in.definition
		g := byDef[key]
		if g == nil {
			g = &group{ifaces: map[string]*iface{}, actions: map[string]string{}, names: map[string]bool{}, m: &projfile.Manifest{Format: projfile.Format, Version: projfile.Version,
				Project: map[string]any{"id": newID(), "name": pname, "profileId": "", "requests": []any{}, "suites": []any{}}}}
			g.m.Project["source"] = im.wsdlSource(g.m, ie, in.definition)
			byDef[key] = g
			groups = append(groups, g)
		} else if len(g.m.Files) == 0 { // SoapUI does not always save the WSDL with the first of its interfaces
			g.m.Project["source"] = im.wsdlSource(g.m, ie, in.definition)
		}
		g.ifaces[in.name] = in
		byIface[in.name] = g
		for _, op := range kids(ie, "operation") {
			opName := attr(op, "name")
			g.actions[in.name+"/"+opName] = attr(op, "action")
			for _, call := range kids(op, "call") {
				name := attr(call, "name")
				switch {
				case name == "" || name == "Request 1":
					name = opName // SoapUI's default name says nothing; the operation does
				case regexp.MustCompile(`^Request \d+$`).MatchString(name):
					name = opName + " (" + name + ")"
				}
				if g.names[name] {
					// the same operation under a second binding of the same WSDL (SOAP 1.1 and 1.2)
					if alt := name + " (SOAP " + in.soapVer + ")"; !g.names[alt] {
						name = alt
					} else {
						name += " (" + in.name + ")"
					}
				}
				g.names[name] = true
				r := im.request(call, in, opName, attr(op, "action"), name)
				g.m.Project["requests"] = append(g.m.Project["requests"].([]any), r)
			}
		}
	}
	if len(groups) > 1 {
		for _, g := range groups {
			names := make([]string, 0, len(g.ifaces))
			for n := range g.ifaces {
				names = append(names, n)
			}
			sort.Strings(names)
			g.m.Project["name"] = fmt.Sprintf("%s – %s", pname, strings.Join(names, ", "))
		}
	}

	// test suites go to the project of the first interface they call
	for _, ts := range kids(root, "testSuite") {
		suite := map[string]any{"id": newID(), "name": attr(ts, "name"), "vars": im.properties(ts, fmt.Sprintf("test suite %q", attr(ts, "name"))), "cases": []any{}}
		var owner *group
		caseIDs := map[string]string{}
		for _, tc := range kids(ts, "testCase") {
			c, g := im.testCase(tc, byIface)
			for _, key := range []string{attr(tc, "id"), attr(tc, "name")} {
				if key != "" {
					caseIDs[key] = c["id"].(string)
				}
			}
			if owner == nil {
				owner = g
			}
			suite["cases"] = append(suite["cases"].([]any), c)
			if g != nil && g != owner {
				im.warnf("test suite %q calls more than one WSDL: all of it was put in %q", attr(ts, "name"), owner.m.Project["name"])
			}
			for _, r := range im.pendingReqs {
				target := owner
				if target == nil {
					target = g
				}
				if target != nil {
					target.m.Project["requests"] = append(target.m.Project["requests"].([]any), r)
				}
			}
			im.pendingReqs = nil
		}
		for _, entry := range suite["cases"].([]any) {
			for _, step := range entry.(map[string]any)["steps"].([]any) {
				x := step.(map[string]any)
				if x["type"] != "call" {
					continue
				}
				if id := caseIDs[x["caseId"].(string)]; id != "" {
					x["caseId"] = id
				} else {
					im.warnf("%s: target case is not in this suite; select a local case", x["name"])
				}
			}
		}
		if attr(ts, "disabled") == "true" {
			for _, c := range suite["cases"].([]any) {
				c.(map[string]any)["disabled"] = true
			}
		}
		if owner == nil && len(groups) > 0 {
			owner = groups[0]
		}
		if owner != nil {
			owner.m.Project["suites"] = append(owner.m.Project["suites"].([]any), suite)
		}
	}

	ports := map[*group]map[string][]string{}
	for _, g := range groups {
		ports[g] = portsByBinding(g)
		resolveOps(g, ports[g])
	}
	for _, ms := range append(kids(root, "mockService"), im.mockSteps...) {
		var g *group
		for _, mo := range kids(ms, "mockOperation") {
			if g = byIface[attr(mo, "interface")]; g != nil {
				break
			}
		}
		switch {
		case g == nil:
			im.warnf("mock service %q has no operation of an imported interface: skipped", attr(ms, "name"))
		case ports[g] == nil:
			im.warnf("mock service %q not imported: its WSDL is not cached in the SoapUI project; create it on the Mock tab", attr(ms, "name"))
		default:
			im.mockService(ms, g, ports[g])
		}
	}
	if n := len(kids(root, "restMockService")); n > 0 {
		im.warnf("%d REST mock service(s) skipped: SoapDeck is for SOAP", n)
	}
	if wss := kid(root, "wssContainer"); wss != nil && len(wss.ChildElements()) > 0 {
		im.warnf("project-level WS-Security configurations (keystores, outgoing/incoming WSS) are not imported: set signing and encryption on each request's Security tab")
	}
	if props := im.properties(root, "the project"); len(props) > 0 {
		vars := map[string]any{}
		for _, p := range props {
			kv := p.(map[string]any)
			vars[kv["k"].(string)] = kv["v"]
		}
		res.Envs = append(res.Envs, map[string]any{"id": newID(), "name": "SoapUI: " + pname, "vars": vars})
	}
	for _, g := range groups {
		res.Projects = append(res.Projects, g.m)
	}
	if len(res.Projects) == 0 {
		return nil, errors.New("the SoapUI project has no SOAP interfaces")
	}
	res.Warnings = im.warnings
	return res, nil
}

// request converts a SoapUI call (or a test step's request) into a SoapDeck request.
func (im *importer) request(call *etree.Element, in *iface, op, action, name string) map[string]any {
	where := fmt.Sprintf("request %q", name)
	ep := text(call, "endpoint")
	if ep == "" && len(in.endpoints) > 0 {
		ep = in.endpoints[0]
	}
	r := map[string]any{
		"id": newID(), "name": name, "endpoint": im.expand(ep, where), "action": action, "soapVersion": in.soapVer,
		"body":       im.expand(rawText(call, "request"), where),
		"headers":    []any{},
		"auth":       map[string]any{"type": "none"},
		"security":   map[string]any{"usernameToken": false, "passwordType": "text", "nonce": false, "created": false, "timestamp": false, "mustUnderstand": false, "addressing": attr(call, "useWsAddressing") == "true"},
		"assertions": []any{},
		"opHint":     map[string]any{"binding": in.name, "operation": op},
	}
	for _, s := range kids(kid(call, "settings"), "setting") {
		if strings.HasSuffix(attr(s, "id"), "@request-headers") {
			r["headers"] = im.headers(s.Text(), where)
		}
	}
	im.login(r, im.loginOf(call, ep), where)
	if wsa := kid(call, "wsaConfig"); wsa != nil && attr(call, "useWsAddressing") == "true" {
		sec := r["security"].(map[string]any)
		set := func(k, v string) {
			if v = im.expand(strings.TrimSpace(v), where); v != "" {
				sec[k] = v
			}
		}
		if a := attr(wsa, "action"); a != action {
			set("wsaAction", a)
		}
		set("to", attr(wsa, "to"))
		if attr(wsa, "to") == "" && attr(wsa, "addDefaultTo") != "true" {
			sec["to"] = "none" // SoapUI adds wsa:To only when asked to
		}
		set("wsaFrom", attr(wsa, "from"))
		set("wsaReplyTo", attr(wsa, "replyTo"))
		set("wsaFaultTo", attr(wsa, "faultTo"))
		set("wsaRelatesTo", attr(wsa, "relatesTo"))
		set("wsaMessageId", attr(wsa, "messageID"))
		if attr(wsa, "messageID") == "" && attr(wsa, "generateMessageId") != "true" {
			sec["wsaMessageId"] = "none"
		}
		if attr(wsa, "version") == "200408" {
			sec["wsaVersion"] = "2004/08"
		}
		if attr(wsa, "mustUnderstand") == "TRUE" {
			sec["wsaMustUnderstand"] = true
		}
	}
	if len(kids(call, "attachment")) > 0 {
		im.warnf("%s has attachments: add the files again on its Attachments tab", where)
	}
	return r
}

// login is what SoapUI logs in with: over HTTP, or with a WS-Security UsernameToken when it has a password type.
type login struct{ user, pass, domain, wssType, ttl, authType string }

// loginOf reads the login of a request, and that of its endpoint (the Service Endpoints tab in SoapUI).
func (im *importer) loginOf(call *etree.Element, endpoint string) login {
	first := func(vals ...string) string {
		for _, v := range vals {
			if v != "" {
				return v
			}
		}
		return ""
	}
	cr := kid(call, "credentials")
	l := login{user: text(cr, "username"), pass: text(cr, "password"), domain: text(cr, "domain"), authType: text(cr, "authType"),
		wssType: first(attr(call, "wssPasswordType"), text(cr, "wssPasswordType"))}
	if l.wssType == "None" {
		l.wssType = ""
	}
	for _, s := range kids(kid(call, "settings"), "setting") {
		if strings.HasSuffix(attr(s, "id"), "@wss-time-to-live") {
			l.ttl = strings.TrimSpace(s.Text())
		}
	}
	ep := im.logins[strings.ToLower(endpoint)]
	if ep == nil {
		return l
	}
	of := login{user: attr(ep, "username"), pass: attr(ep, "password"), domain: attr(ep, "domain"), wssType: attr(ep, "wssType"), ttl: attr(ep, "wssTimeToLive"), authType: l.authType}
	if of.wssType == "None" {
		of.wssType = ""
	}
	switch attr(ep, "mode") {
	case "COPY":
		return of
	case "OVERRIDE":
		return login{user: first(of.user, l.user), pass: first(of.pass, l.pass), domain: first(of.domain, l.domain), wssType: first(of.wssType, l.wssType), ttl: first(of.ttl, l.ttl), authType: l.authType}
	}
	return login{user: first(l.user, of.user), pass: first(l.pass, of.pass), domain: first(l.domain, of.domain), wssType: first(l.wssType, of.wssType), ttl: first(l.ttl, of.ttl), authType: l.authType}
}

func (im *importer) login(r map[string]any, l login, where string) {
	sec := r["security"].(map[string]any)
	if n, err := strconv.Atoi(l.ttl); err == nil && n > 0 {
		sec["timestamp"], sec["ttlSeconds"] = true, n
	}
	user, pass := im.expand(l.user, where), im.expand(l.pass, where)
	switch {
	case l.wssType != "" && user != "":
		sec["usernameToken"], sec["username"], sec["password"], sec["nonce"], sec["created"] = true, user, pass, true, true
		if strings.Contains(l.wssType, "Digest") {
			sec["passwordType"] = "digest"
		}
	case strings.HasPrefix(l.authType, "OAuth"):
		im.warnf("%s logs in with %s, which SoapDeck does not have: add an Authorization header", where, l.authType)
	case user != "" || l.authType == "SPNEGO/Kerberos":
		a := map[string]any{"type": "basic", "username": user, "password": pass}
		switch l.authType {
		case "NTLM":
			a["type"] = "ntlm"
			if d := im.expand(l.domain, where); d != "" {
				a["domain"] = d
			}
		case "SPNEGO/Kerberos":
			a["type"], a["domain"] = "kerberos", im.expand(l.domain, where)
			im.warnf("%s: Kerberos requires username, password and local krb5.conf (KRB5_CONFIG)", where)
		}
		r["auth"] = a
	}
}

// headers parses SoapUI's request-headers setting (an escaped xml-fragment of entries).
func (im *importer) headers(fragment, where string) []any {
	out := []any{}
	// SoapUI writes several headers as <xml-fragment><con:entry …/>…</xml-fragment>, but a single one as a bare
	// <entry …/>: wrap both so either parses.
	d := etree.NewDocument()
	if err := d.ReadFromString("<x>" + fragment + "</x>"); err != nil || d.Root() == nil {
		return out
	}
	for _, e := range d.FindElements("//entry") {
		out = append(out, map[string]any{"k": attr(e, "key"), "v": im.expand(attr(e, "value"), where)})
	}
	return out
}

var reDeclare = regexp.MustCompile(`(?s)declare\s+namespace\s+[A-Za-z0-9_.-]+\s*=\s*(?:'[^']*'|"[^"]*")\s*;`)

func cleanXPath(p string) string { return strings.TrimSpace(reDeclare.ReplaceAllString(p, "")) }

// assertions maps SoapUI assertions onto SoapDeck's.
func (im *importer) assertions(req *etree.Element, where string) []any {
	out := []any{}
	add := func(t, v string) { out = append(out, map[string]any{"type": t, "value": v}) }
	for _, a := range kids(req, "assertion") {
		if attr(a, "disabled") == "true" {
			continue
		}
		cfg := kid(a, "configuration")
		switch t := attr(a, "type"); t {
		case "SOAP Response":
			add("soap", "")
		case "Schema Compliance":
			if d := text(cfg, "definition"); d != "" {
				im.warnf("%s: Schema Compliance against a custom definition (%s) checks the project's WSDL instead", where, d)
			}
			add("schema", "")
		case "WS-A Response Assertion":
			im.addressingCheck(cfg, where)
			add("wsa", "")
		case "XQuery Match", "XQuery Match Assertion":
			path := text(cfg, "path")
			if path == "" {
				path = text(cfg, "query")
			}
			out = append(out, map[string]any{"type": "xquery", "value": im.expand(path, where), "expected": im.expand(text(cfg, "content"), where)})
		case "Valid HTTP Status Codes", "Invalid HTTP Status Codes":
			codes := strings.FieldsFunc(text(cfg, "codes"), func(r rune) bool { return r == ',' || r == ' ' })
			if len(codes) > 0 {
				add(map[bool]string{true: "status", false: "notStatus"}[t == "Valid HTTP Status Codes"], strings.Join(codes, ","))
			}
		case "Simple Contains", "Simple NotContains":
			tok := im.expand(text(cfg, "token"), where)
			regex, icase := text(cfg, "useRegEx") == "true", text(cfg, "ignoreCase") == "true"
			if t == "Simple Contains" {
				switch {
				case regex || icase:
					if !regex {
						tok = regexp.QuoteMeta(tok)
					}
					if icase {
						tok = "(?i)" + tok
					}
					add("regex", tok)
				default:
					add("contains", tok)
				}
			} else {
				if regex || icase {
					im.warnf("%s: a NotContains assertion with regex or ignore-case was imported as plain text", where)
				}
				add("notContains", tok)
			}
		case "XPath Match":
			p, want := cleanXPath(text(cfg, "path")), im.expand(text(cfg, "content"), where)
			if text(cfg, "allowWildcards") == "true" && strings.Contains(want, "*") {
				im.warnf("%s: XPath Match with wildcards imported as an exact match", where)
			}
			switch {
			case want == "" || want == "true" && strings.HasPrefix(p, "exists("):
				add("xpath", p)
			case (want == "true" || want == "false") && suite.IsCondition(p):
				add("xpath", "boolean("+p+") = "+want)
			default:
				add("xpath", p+" = "+want)
			}
		case "SOAP Fault Assertion": // SoapUI labels it "Not SOAP Fault"
			add("noFault", "")
		case "Not SOAP Fault Assertion": // and this one "SOAP Fault"
			add("fault", "")
		case "Response SLA Assertion":
			add("maxTime", text(cfg, "SLA"))
		case "GroovyScriptAssertion", "Script Assertion":
			// fails until ported, so a missing check is visible instead of silently passing
			im.warnf("%s: Groovy script assertion imported as a failing Script assertion with the Groovy in a comment; rewrite it in JavaScript (see docs/scripting.md)", where)
			add("script", groovyComment(rawText(cfg, "scriptText"), "this Groovy assertion")+"fail('Not ported from Groovy yet');\n")
		default:
			im.warnf("%s: %q assertion not imported", where, t)
		}
	}
	return out
}

// addressingCheck says where SoapUI's check of the reply's WS-Addressing headers differs from SoapDeck's, which wants an
// action and the right RelatesTo. ("asert" is how SoapUI writes it.)
func (im *importer) addressingCheck(cfg *etree.Element, where string) {
	if text(cfg, "asertWsaAction") != "false" {
		im.warnf("%s: the WS-Addressing check accepts any reply action (SoapUI took the expected one from the WSDL): enter it to check it", where)
	}
	if text(cfg, "asertWsaTo") == "true" {
		im.warnf("%s: the WS-Addressing check does not look at wsa:To", where)
	}
	if text(cfg, "assertReplyToRefParams") == "true" || text(cfg, "assertFaultToRefParams") == "true" {
		im.warnf("%s: the WS-Addressing check does not look at reference parameters", where)
	}
}

func (im *importer) testCase(tc *etree.Element, byIface map[string]*group) (map[string]any, *group) {
	c := map[string]any{"id": newID(), "name": attr(tc, "name"), "disabled": attr(tc, "disabled") == "true",
		"continueOnFail": attr(tc, "failOnError") == "false", "data": "", "steps": []any{}, "keepSession": attr(tc, "keepSession") == "true", "discardOk": attr(tc, "discardOkResults") == "true"}
	if ms, err := strconv.Atoi(attr(tc, "timeout")); err == nil && ms > 0 {
		c["timeoutMs"] = ms
	}
	for key, tag := range map[string]string{"setupScript": "setupScript", "teardownScript": "tearDownScript"} {
		if code := rawText(tc, tag); strings.TrimSpace(code) != "" {
			im.warnf("test case %q has a Groovy %s: imported as a comment; rewrite it in JavaScript (see docs/scripting.md)", attr(tc, "name"), map[string]string{"setupScript": "setup script", "teardownScript": "teardown script"}[key])
			c[key] = groovyComment(code, "this Groovy "+map[string]string{"setupScript": "setup", "teardownScript": "teardown"}[key]+" script") + "log('TODO: port the SoapUI " + map[string]string{"setupScript": "setup", "teardownScript": "teardown"}[key] + " script');\n"
		}
	}
	for _, lt := range kids(tc, "loadTest") {
		im.warnf("load test %q of test case %q is not imported: use the request's Load test tab", attr(lt, "name"), attr(tc, "name"))
	}
	for _, st := range kids(tc, "securityTest") {
		im.warnf("security test %q of test case %q is not imported: SoapDeck has no security scans", attr(st, "name"), attr(tc, "name"))
	}
	var transfers []*etree.Element
	var g *group
	byName := map[string]map[string]any{}
	if props := im.properties(tc, fmt.Sprintf("test case %q", attr(tc, "name"))); len(props) > 0 {
		c["steps"] = append(c["steps"].([]any), map[string]any{"id": newID(), "name": "Test case properties", "type": "set", "set": props})
	}
	for _, st := range kids(tc, "testStep") {
		name := attr(st, "name")
		where := fmt.Sprintf("test step %q in %q", name, attr(tc, "name"))
		cfg := kid(st, "config")
		step := map[string]any{"id": newID(), "name": name, "disabled": attr(st, "disabled") == "true"}
		switch attr(st, "type") {
		case "request":
			ifName, opName := text(cfg, "interface"), text(cfg, "operation")
			grp := byIface[ifName]
			if grp == nil {
				im.warnf("%s calls interface %q, which is not in the project: skipped", where, ifName)
				continue
			}
			if g == nil {
				g = grp
			}
			req := kid(cfg, "request")
			r := im.request(req, grp.ifaces[ifName], opName, grp.actions[ifName+"/"+opName], attr(tc, "name")+" › "+name)
			im.pendingReqs = append(im.pendingReqs, r)
			step["type"], step["requestId"] = "request", r["id"]
			step["assertions"], step["extract"] = im.assertions(req, where), []any{}
		case "delay":
			ms, _ := strconv.Atoi(text(cfg, "delay"))
			step["type"], step["delayMs"] = "delay", ms
		case "properties":
			step["type"], step["set"] = "set", im.properties(cfg, where)
		case "goto", "conditionalgoto":
			branches := []any{}
			for _, cond := range kids(cfg, "condition") {
				target := text(cond, "targetStep")
				if target == "" {
					target = text(cond, "target")
				}
				xpath := text(cond, "xpath")
				if xpath == "" {
					xpath = text(cond, "expression")
				}
				if xpath == "" || target == "" {
					im.warnf("%s: incomplete conditional goto; check the target and XPath", where)
				}
				branches = append(branches, map[string]any{"mode": "xpath", "source": text(cond, "sourceStep"), "xpath": im.expand(xpath, where), "target": target})
			}
			step["type"], step["branches"] = "goto", branches
		case "calltestcase", "runTestCase", "runtestcase":
			id := text(cfg, "targetTestCase")
			if id == "" {
				id = attr(cfg, "targetTestCase")
			}
			step["type"], step["caseId"], step["set"] = "call", id, im.properties(cfg, where)
			if returns := kid(cfg, "returnProperties"); returns != nil && len(returns.ChildElements()) > 0 {
				im.warnf("%s: called cases use local variables; return properties are not copied", where)
			}
		case "transfer":
			transfers = append(transfers, cfg)
			continue
		case "groovy":
			// kept as a disabled JavaScript step, with the Groovy in a comment, so nothing is lost
			im.warnf("%s is a Groovy script: imported as a disabled Script step with the Groovy in a comment; rewrite it in JavaScript and enable it (see docs/scripting.md)", where)
			step["type"], step["disabled"] = "script", true
			step["script"] = groovyComment(rawText(cfg, "script"), "this Groovy step") + "fail('Not ported from Groovy yet');\n"
		case "mockresponse":
			// SoapUI waits for one call here; SoapDeck has no waiting step, but the answer fits the mock service
			im.warnf("%s waits for an incoming call, which SoapDeck test cases cannot do: its response was put on the project's Mock tab instead", where)
			im.mockSteps = append(im.mockSteps, mockStepService(name, cfg))
			continue
		default:
			im.warnf("%s (type %s) has no SoapDeck equivalent: skipped", where, attr(st, "type"))
			continue
		}
		byName[name] = step
		c["steps"] = append(c["steps"].([]any), step)
	}
	for _, cfg := range transfers {
		im.transfers(cfg, byName, attr(tc, "name"))
	}
	for _, s := range byName {
		if s["type"] == "goto" {
			for _, branch := range s["branches"].([]any) {
				b := branch.(map[string]any)
				for _, key := range []string{"target", "source"} {
					if ref := byName[b[key].(string)]; ref != nil {
						b[key] = ref["id"]
					}
				}
			}
		}
	}
	return c, g
}

// transfers turns property transfers that read a request step's response with XPath into extractions on that step.
func (im *importer) transfers(cfg *etree.Element, byName map[string]map[string]any, where string) {
	for _, t := range kids(cfg, "transfers") {
		src, srcType := text(t, "sourceStep"), text(t, "sourceType")
		target := text(t, "targetType")
		s := byName[src]
		if s == nil || s["type"] != "request" || srcType != "Response" || target == "" || text(t, "sourcePath") == "" {
			im.warnf("%s: transfer %q could not be imported (only XPath on an earlier request's response is supported)", where, attr(t, "name"))
			continue
		}
		if target == "Request" && text(t, "targetPath") != "" {
			dest := byName[text(t, "targetStep")]
			if dest == nil || dest["type"] != "request" {
				im.warnf("%s: missing transfer destination", where)
				continue
			}
			key := "transfer_" + newID()
			s["extract"] = append(s["extract"].([]any), map[string]any{"var": key, "from": "xml", "expr": text(t, "sourcePath")})
			list, _ := dest["insert"].([]any)
			dest["insert"] = append(list, map[string]any{"var": key, "path": text(t, "targetPath")})
			im.warnf("%s: check XML transfer %q; both paths must select a single element", where, attr(t, "name"))
			continue
		}
		s["extract"] = append(s["extract"].([]any), map[string]any{"var": target, "from": "xpath", "expr": cleanXPath(text(t, "sourcePath"))})
	}
}

// groovyComment keeps SoapUI Groovy as a JavaScript block comment above the code that replaces it.
func groovyComment(code, what string) string {
	code = strings.ReplaceAll(strings.TrimSpace(code), "*/", "* /")
	return "/* Imported from SoapUI. SoapDeck does not run Groovy: rewrite " + what + " in JavaScript below.\n" +
		"   Scripting guide: docs/scripting.md\n\n" + code + "\n*/\n"
}
