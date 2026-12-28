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
	pendingReqs []caseRequest             // requests made for the test steps of the case being converted
	mockSteps   []*etree.Element          // Mock Response test steps, turned into mock services at the end
	names       map[string]bool           // names of the properties in the project
	logins      map[string]*etree.Element // the logins set per endpoint

	// the places that can be read at the moment, see values.go
	project, suite, tcase scope
	lifted                scope            // the variables of test cases whose defaults went to the suite, see caseScopes
	callees               map[string]scope // the test cases of the suite, by id and name
	steps                 map[string]*stepRef
	madeVars              map[string]bool // variables made for values of a response
	reads                 int             // how often a value of a response was read

	described map[*etree.Element]bool // the descriptions that were imported
}

type caseRequest struct {
	r map[string]any
	g *group
}

func (im *importer) warnf(format string, a ...any) {
	s := fmt.Sprintf(format, a...)
	if !im.warn[s] {
		im.warn[s] = true
		im.warnings = append(im.warnings, s)
	}
}

func (im *importer) properties(e *etree.Element, where string, names scope) []any {
	out := []any{}
	for _, p := range kids(kid(e, "properties"), "property") {
		if n := text(p, "name"); n != "" {
			out = append(out, map[string]any{"k": names.variable(n), "v": im.expand(rawText(p, "value"), fmt.Sprintf("property %q of %s", n, where))})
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
	im := &importer{described: map[*etree.Element]bool{}, warn: map[string]bool{}, names: map[string]bool{}, logins: map[string]*etree.Element{}, project: scope{}}
	im.declare(im.project, propertyNames(root), "project", "the project")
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

	// a test suite goes to the project that most of its requests belong to
	for _, ts := range kids(root, "testSuite") {
		im.suite = scope{}
		im.declare(im.suite, propertyNames(ts), "suite", fmt.Sprintf("test suite %q", attr(ts, "name")), im.project)
		suite := map[string]any{"id": newID(), "name": attr(ts, "name"), "vars": im.properties(ts, fmt.Sprintf("test suite %q", attr(ts, "name")), im.suite), "cases": []any{}}
		scopes, defaults := im.caseScopes(ts)
		suite["vars"] = append(suite["vars"].([]any), defaults...)
		caseIDs := map[string]string{}
		var reqs []caseRequest
		for i, tc := range kids(ts, "testCase") {
			im.tcase = scopes[i]
			c := im.testCase(tc, byIface)
			for _, key := range []string{attr(tc, "id"), attr(tc, "name")} {
				if key != "" {
					caseIDs[key] = c["id"].(string)
				}
			}
			suite["cases"] = append(suite["cases"].([]any), c)
			reqs = append(reqs, im.pendingReqs...)
			im.pendingReqs = nil
		}
		im.describe(suite, ts)
		im.suite, im.tcase, im.steps, im.callees, im.lifted = nil, nil, nil, nil, nil
		owner := ownerOf(reqs)
		var strangers []string
		for _, q := range reqs {
			owner.m.Project["requests"] = append(owner.m.Project["requests"].([]any), q.r)
			if q.g != owner {
				strangers = append(strangers, fmt.Sprintf("%q", q.r["name"]))
			}
		}
		if len(strangers) > 0 {
			im.warnf("test suite %q calls more than one WSDL: all of it was put in %q, whose WSDL does not have the operations of %s (they are sent as they are, but a schema check on them fails)", attr(ts, "name"), owner.m.Project["name"], strings.Join(strangers, ", "))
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
	for _, ms := range append(kids(root, "mockService"), mergeMockSteps(im.mockSteps)...) {
		im.mockServices(ms, byIface, ports)
	}
	if n := len(kids(root, "restMockService")); n > 0 {
		im.warnf("%d REST mock service(s) skipped: SoapDeck is for SOAP", n)
	}
	if wss := kid(root, "wssContainer"); wss != nil && len(wss.ChildElements()) > 0 {
		im.warnf("project-level WS-Security configurations (keystores, outgoing/incoming WSS) are not imported: set signing and encryption on each request's Security tab")
	}
	for _, g := range groups {
		im.describe(g.m.Project, root)
	}
	im.descriptions(root)
	if props := im.properties(root, "the project", im.project); len(props) > 0 {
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
	im.describe(r, call)
	for _, s := range kids(kid(call, "settings"), "setting") {
		if strings.HasSuffix(attr(s, "id"), "@request-headers") {
			r["headers"] = im.headers(s.Text(), where)
		}
	}
	if o := im.options(call, where); len(o) > 0 {
		r["transport"] = o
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
	if v := attr(call, "outgoingWss"); v != "" {
		im.warnf("%s uses the outgoing WS-Security configuration %q, which is not imported: set it up on its Security tab", where, v)
	}
	if v := attr(call, "sslKeystore"); v != "" {
		im.warnf("%s uses the keystore %q, which is not imported: choose the certificate in a connection profile", where, v)
	}
	if len(kids(call, "attachment")) > 0 {
		im.warnf("%s has attachments: add the files again on its Attachments tab", where)
	}
	return r
}

// options reads what SoapUI sets per request on how to send it.
func (im *importer) options(call *etree.Element, where string) map[string]any {
	o := map[string]any{}
	switch enc := strings.ToLower(text(call, "encoding")); enc {
	case "", "utf-8", "utf8", "<default>":
	case "iso-8859-1", "windows-1252", "utf-16":
		o["encoding"] = enc
	default:
		im.warnf("%s is sent as %s in SoapUI, which SoapDeck does not have: it uses UTF-8", where, enc)
	}
	if ms, err := strconv.Atoi(attr(call, "timeout")); err == nil && ms > 0 && ms < 24*3600*1000 {
		o["timeoutSec"] = (ms + 999) / 1000
	}
	for _, s := range kids(kid(call, "settings"), "setting") {
		_, key, _ := strings.Cut(attr(s, "id"), "@")
		on := strings.TrimSpace(s.Text()) == "true"
		switch strings.ReplaceAll(key, "_", "-") {
		case "follow-redirects":
			if !on {
				o["followRedirects"] = false
			}
		case "skip-soap-action":
			if on {
				o["skipAction"] = true
			}
		case "entitize-properties":
			if on {
				o["escapeXml"] = true
			}
		}
	}
	return o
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
			im.warnf("%s: the assertion %q is off in SoapUI, so it was not imported", where, attr(a, "type"))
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
			want := text(cfg, "content")
			if m := reFragment.FindStringSubmatch(want); m != nil {
				want = m[1] // SoapUI's way to write a result that is not an element
			}
			if text(cfg, "allowWildcards") == "true" && strings.Contains(want, "*") {
				im.warnf("%s: XQuery Match with wildcards imported as an exact match", where)
			}
			out = append(out, map[string]any{"type": "xquery", "value": im.expand(path, where), "expected": im.expand(want, where)})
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
					if strings.Contains(tok, "${") {
						im.warnf("%s: variables in a NotContains assertion with regex or ignore-case are not filled in: use vars in its script", where)
					}
					add("script", notContains(tok, regex, icase))
				} else {
					add("notContains", tok)
				}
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

// describe gives a part of the project the description that it had in SoapUI.
func (im *importer) describe(part map[string]any, e *etree.Element) {
	if d := kid(e, "description"); d != nil {
		im.described[d] = true
		addDescription(part, strings.TrimSpace(d.Text()))
	}
}

func addDescription(part map[string]any, text string) {
	if was, _ := part["description"].(string); was != "" && text != "" {
		text = was + "\n\n" + text
	}
	if text != "" {
		part["description"] = text
	}
}

// descriptions says how many of them stay behind.
func (im *importer) descriptions(root *etree.Element) {
	n := 0
	for _, d := range root.FindElements("//description") {
		if strings.TrimSpace(d.Text()) != "" && !im.described[d] {
			n++
		}
	}
	if n > 0 {
		im.warnf("%d description(s) are not imported: they belong to parts that SoapDeck does not have, or has without a description", n)
	}
}
