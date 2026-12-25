// Package wsdl loads WSDL 1.1 and 2.0 documents (with imports and XSD schemas) and
// builds a service/operation model with generated sample SOAP requests.
package wsdl

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	"github.com/soapdeck/soapdeck/internal/localfile"
	"github.com/soapdeck/soapdeck/internal/xmldom"
)

const (
	nsWSDL   = "http://schemas.xmlsoap.org/wsdl/"
	nsWSDL2  = "http://www.w3.org/ns/wsdl"
	nsXSD    = "http://www.w3.org/2001/XMLSchema"
	nsSOAP11 = "http://schemas.xmlsoap.org/wsdl/soap/"
	nsSOAP12 = "http://schemas.xmlsoap.org/wsdl/soap12/"
	Env11    = "http://schemas.xmlsoap.org/soap/envelope/"
	Env12    = "http://www.w3.org/2003/05/soap-envelope"
)

// Definitions is the parsed, UI-friendly view of a WSDL.
type Definitions struct {
	Profile   []ProfileCheck `json:"profileChecks,omitempty"`
	Name      string         `json:"name"`
	Version   string         `json:"wsdlVersion"` // "1.1" or "2.0"
	TargetNS  string         `json:"targetNamespace"`
	Source    string         `json:"source"`
	Services  []Service      `json:"services"`
	Warnings  []string       `json:"warnings,omitempty"`
	Documents []string       `json:"documents"` // every WSDL/XSD document that was loaded
}

type Service struct {
	Name  string `json:"name"`
	Ports []Port `json:"ports"`
}

type Port struct {
	Name        string `json:"name"`
	Binding     string `json:"binding"`
	Address     string `json:"address"`
	SOAPVersion string `json:"soapVersion"` // "1.1" or "1.2"
	// Addressing is true when the binding's policy requires WS-Addressing headers (wsaw:UsingAddressing / wsam:Addressing),
	// as WCF wsHttpBinding services do: without a wsa:Action header they answer with an ActionMismatch fault.
	Addressing bool        `json:"addressing,omitempty"`
	Operations []Operation `json:"operations"`
}

type Operation struct {
	Name          string   `json:"name"`
	Action        string   `json:"action"`
	Style         string   `json:"style"`
	Use           string   `json:"use"`
	OneWay        bool     `json:"oneWay"`
	Documentation string   `json:"documentation,omitempty"`
	Faults        []string `json:"faults,omitempty"`
	Request       string   `json:"request"`  // sample SOAP request envelope
	Response      string   `json:"response"` // sample SOAP response envelope (empty for one-way)
	InputNS       string   `json:"inputNs"`
	InputName     string   `json:"inputName"` // first element in the request Body, used for mock routing
}

type qn struct{ ns, local string }

type schemaInfo struct {
	tns       string
	qualified bool // elementFormDefault
	attrQual  bool // attributeFormDefault
}

type item struct {
	n *xmldom.Node
	s *schemaInfo
}

type loader struct {
	client    *http.Client
	files     memFiles // when set, documents are read from here only (LoadFiles)
	visited   map[string]bool
	reads     int // documents read, and the times one was read again for another namespace
	bytes     int
	raw       map[string][]byte // when set, keeps the documents as they were read
	tooMany   error
	docs      []string
	noNS      map[string]bool // XSDs without a targetNamespace
	warnings  []string
	messages  map[qn]*xmldom.Node
	portTypes map[qn]*xmldom.Node
	bindings  map[qn]*xmldom.Node
	services  []*xmldom.Node
	policies  map[string]*xmldom.Node // wsp:Policy by wsu:Id
	ifaces    map[qn]*xmldom.Node     // WSDL 2.0
	bindings2 map[qn]*xmldom.Node
	services2 []*xmldom.Node
	version   string
	elements  map[qn]*item
	ctypes    map[qn]*item
	stypes    map[qn]*item
	groups    map[qn]*item
	agroups   map[qn]*item
	attrs     map[qn]*item
	rootTNS   string
	rootName  string
}

func newLoader(c *http.Client) *loader {
	if c == nil {
		c = http.DefaultClient
	}
	return &loader{client: c, visited: map[string]bool{}, noNS: map[string]bool{},
		messages: map[qn]*xmldom.Node{}, portTypes: map[qn]*xmldom.Node{}, bindings: map[qn]*xmldom.Node{}, policies: map[string]*xmldom.Node{}, ifaces: map[qn]*xmldom.Node{}, bindings2: map[qn]*xmldom.Node{},
		elements: map[qn]*item{}, ctypes: map[qn]*item{}, stypes: map[qn]*item{},
		groups: map[qn]*item{}, agroups: map[qn]*item{}, attrs: map[qn]*item{}}
}

// Load reads a WSDL from a URL, a file path, or raw XML text.
func Load(source string, client *http.Client) (*Definitions, error) {
	l := newLoader(client)
	if err := l.load(source); err != nil {
		return nil, err
	}
	d := l.build()
	if l.version == "1.1" {
		d.Profile = l.basicProfile()
	}
	d.Source = source
	if IsText(source) {
		d.Source = "(pasted WSDL)"
	}
	return d, nil
}

func (l *loader) load(source string) error {
	if !IsText(source) {
		return l.loadRoot(strings.TrimSpace(source))
	}
	root, err := xmldom.Parse(strings.NewReader(trimText(source)))
	if err != nil {
		return fmt.Errorf("parse WSDL text: %w", err)
	}
	l.docs = append(l.docs, "(pasted)")
	if err := l.addRoot(root, ""); err != nil {
		return err
	}
	return l.tooMany
}

func (l *loader) loadRoot(loc string) error {
	if err := l.loadDoc(loc, true); err != nil {
		return err
	}
	return l.tooMany
}

func (l *loader) addRoot(root *xmldom.Node, loc string) error {
	switch {
	case root.Local == "definitions" && root.Space == nsWSDL:
		l.rootTNS = root.Attr("targetNamespace")
		l.rootName = root.Attr("name")
		l.version = "1.1"
		l.addWSDL(root, loc)
	case root.Local == "description" && root.Space == nsWSDL2:
		l.version = "2.0"
		l.rootTNS = root.Attr("targetNamespace")
		l.addWSDL2(root, loc)
	case root.Local == "schema" && root.Space == nsXSD:
		return fmt.Errorf("document is an XSD schema, not a WSDL")
	default:
		return fmt.Errorf("not a WSDL 1.1 or 2.0 document (root element is {%s}%s)", root.Space, root.Local)
	}
	return nil
}

// The largest known WSDLs have some hundred documents. A server that makes up a new import in each would go on forever.
const (
	maxDocuments = 2000
	maxBytes     = 256 << 20
)

// read fetches one more document. After the limit it returns the same error for all, and loading stops.
func (l *loader) read(loc string) ([]byte, error) {
	if l.reads++; l.reads > maxDocuments && l.tooMany == nil {
		l.tooMany = fmt.Errorf("the WSDL imports more than %d documents, so loading stopped at %s", maxDocuments, loc)
	}
	if l.tooMany != nil {
		return nil, l.tooMany
	}
	data, err := l.fetch(loc)
	if l.raw != nil {
		l.raw[loc] = data
	}
	if l.bytes += len(data); l.bytes > maxBytes {
		l.tooMany = fmt.Errorf("the documents of the WSDL are over %d MB together, so loading stopped at %s", maxBytes>>20, loc)
		return nil, l.tooMany
	}
	return data, err
}

func (l *loader) loadDoc(loc string, isRoot bool) error {
	loc = normLoc(loc)
	if l.visited[loc] || l.tooMany != nil {
		return nil
	}
	l.visited[loc] = true
	data, err := l.read(loc)
	if err != nil {
		return fmt.Errorf("load %s: %w", loc, err)
	}
	root, err := xmldom.ParseBytes(data)
	if err != nil {
		return fmt.Errorf("parse %s: %w", loc, err)
	}
	if isRoot {
		l.docs = append(l.docs, loc)
		return l.addRoot(root, loc)
	}
	var add func()
	switch {
	case root.Local == "definitions" && root.Space == nsWSDL:
		add = func() { l.addWSDL(root, loc) }
	case root.Local == "description" && root.Space == nsWSDL2:
		add = func() { l.addWSDL2(root, loc) }
	case root.Local == "schema":
		add = func() { l.addSchema(root, loc, "") }
	default:
		return fmt.Errorf("load %s: not a WSDL or XML schema (root element is %s)", loc, root.Local)
	}
	l.docs = append(l.docs, loc) // these files are copied into exports, so only real definitions count
	add()
	return nil
}

// LocalPath returns the path in a file:/// address, and anything else as it is.
func LocalPath(loc string) string { return normLoc(loc) }

func normLoc(loc string) string {
	if strings.HasPrefix(loc, "file:///") {
		r := loc[8:]
		if len(r) > 1 && r[1] == ':' {
			return r
		}
		return "/" + r
	}
	return loc
}

func isHTTP(s string) bool {
	scheme, _, ok := strings.Cut(s, "://")
	return ok && (strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https"))
}

func resolveLoc(base, ref string) string {
	ref = normLoc(ref)
	if isHTTP(ref) || base == "" {
		return ref
	}
	if isHTTP(base) {
		bu, err1 := url.Parse(base)
		ru, err2 := url.Parse(ref)
		if err1 == nil && err2 == nil {
			return bu.ResolveReference(ru).String()
		}
		return ref
	}
	if filepath.IsAbs(ref) {
		return ref
	}
	return filepath.Join(filepath.Dir(base), ref)
}

func (l *loader) fetch(loc string) ([]byte, error) {
	if l.files != nil {
		return l.files.get(loc)
	}
	if isHTTP(loc) {
		resp, err := l.client.Get(loc)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("HTTP %s", resp.Status)
		}
		return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	}
	if data, ok, err := bundled(loc); ok {
		return data, err
	}
	return localfile.Read(loc)
}

func (l *loader) addWSDL(n *xmldom.Node, loc string) {
	tns := n.Attr("targetNamespace")
	for _, c := range n.Children {
		if c.Local == "Policy" { // WS-Policy (WCF puts the binding policies at the top level)
			if id := policyID(c); id != "" {
				l.policies[id] = c
			}
			continue
		}
		if c.Space != nsWSDL {
			continue
		}
		switch c.Local {
		case "import":
			if lc := c.Attr("location"); lc != "" {
				if err := l.loadDoc(resolveLoc(loc, lc), false); err != nil {
					l.warn("%v", err)
				}
			}
		case "types":
			for _, s := range c.Elems("schema") {
				l.addSchema(s, loc, "")
			}
		case "message":
			l.messages[qn{tns, c.Attr("name")}] = c
		case "portType":
			l.portTypes[qn{tns, c.Attr("name")}] = c
		case "binding":
			l.bindings[qn{tns, c.Attr("name")}] = c
		case "service":
			l.services = append(l.services, c)
		}
	}
}

func (l *loader) addSchema(n *xmldom.Node, loc, tnsOverride string) {
	tns := n.Attr("targetNamespace")
	if tns == "" {
		tns = tnsOverride
	}
	s := &schemaInfo{tns: tns, qualified: n.Attr("elementFormDefault") == "qualified", attrQual: n.Attr("attributeFormDefault") == "qualified"}
	for _, c := range n.Children {
		name := c.Attr("name")
		k := qn{tns, name}
		it := &item{c, s}
		switch c.Local {
		case "element":
			l.elements[k] = it
		case "complexType":
			l.ctypes[k] = it
		case "simpleType":
			l.stypes[k] = it
		case "group":
			l.groups[k] = it
		case "attributeGroup":
			l.agroups[k] = it
		case "attribute":
			l.attrs[k] = it
		case "import", "include", "redefine":
			sl := c.Attr("schemaLocation")
			if sl == "" {
				continue
			}
			ns := tns
			if c.Local == "import" {
				ns = c.Attr("namespace")
			}
			l.loadSchemaDoc(resolveLoc(loc, sl), ns)
		}
	}
}

// loadSchemaDoc reads an XSD. One without a namespace of its own takes that of the schema that includes it, so it is read
// again for each.
func (l *loader) loadSchemaDoc(loc, tnsOverride string) {
	loc = normLoc(loc)
	again := l.noNS[loc]
	key := loc
	if again {
		key += "\x00" + tnsOverride
	}
	if l.visited[key] || l.tooMany != nil {
		return
	}
	l.visited[key] = true
	data, err := l.read(loc)
	if err != nil {
		l.warn("schema %s: %v", loc, err)
		return
	}
	root, err := xmldom.ParseBytes(data)
	if err != nil {
		l.warn("schema %s: %v", loc, err)
		return
	}
	if root.Local != "schema" {
		l.warn("schema %s: not an XML schema (root element is %s)", loc, root.Local)
		return
	}
	if !again {
		l.docs = append(l.docs, loc) // these files are copied into exports, so only real schemas count
	}
	if root.Attr("targetNamespace") == "" {
		l.noNS[loc], l.visited[loc+"\x00"+tnsOverride] = true, true
		if root.Lookup("") == "" { // names without a prefix mean the adopted namespace too
			if root.NS == nil {
				root.NS = map[string]string{}
			}
			root.NS[""] = tnsOverride
		}
	}
	l.addSchema(root, loc, tnsOverride)
}

func (l *loader) warn(f string, a ...any) {
	m := fmt.Sprintf(f, a...)
	for _, w := range l.warnings {
		if w == m {
			return
		}
	}
	l.warnings = append(l.warnings, m)
}

func (l *loader) build() *Definitions {
	d := &Definitions{Name: l.rootName, Version: l.version, TargetNS: l.rootTNS, Warnings: nil, Documents: l.docs}
	d.Services = l.buildServices2()
	for _, sn := range l.services {
		svc := Service{Name: sn.Attr("name")}
		for _, pn := range sn.Elems("port") {
			svc.Ports = append(svc.Ports, l.buildPort(pn))
		}
		d.Services = append(d.Services, svc)
	}
	if d.Name == "" && len(d.Services) > 0 {
		d.Name = d.Services[0].Name
	}
	if len(d.Services) == 0 && len(l.bindings) > 0 {
		// No <service>: synthesize one port per binding so the operations stay usable.
		svc := Service{Name: "(no service element)"}
		var keys []qn
		for k := range l.bindings {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i].local < keys[j].local })
		for _, k := range keys {
			p := l.portFor(k.local, l.bindings[k], "")
			svc.Ports = append(svc.Ports, p)
		}
		d.Services = append(d.Services, svc)
	}
	for i := range d.Services {
		if d.Services[i].Ports == nil {
			d.Services[i].Ports = []Port{}
		}
		for j := range d.Services[i].Ports {
			if d.Services[i].Ports[j].Operations == nil {
				d.Services[i].Ports[j].Operations = []Operation{}
			}
		}
	}
	d.Warnings = l.warnings
	return d
}

func (l *loader) buildPort(pn *xmldom.Node) Port {
	name := pn.Attr("name")
	bq := qn{}
	bq.ns, bq.local = pn.QName(pn.Attr("binding"))
	addr := ""
	for _, c := range pn.Children {
		if c.Local == "address" {
			addr = c.Attr("location")
		}
	}
	b := l.bindings[bq]
	if b == nil {
		l.warn("port %s: binding %s not found", name, bq.local)
		return Port{Name: name, Binding: bq.local, Address: addr}
	}
	p := l.portFor(name, b, addr)
	p.Binding = bq.local
	return p
}

func (l *loader) portFor(name string, b *xmldom.Node, addr string) Port {
	p := Port{Name: name, Binding: b.Attr("name"), Address: addr, SOAPVersion: "1.1"}
	sb := b.First("binding")
	if sb == nil {
		l.warn("binding %s is not a SOAP binding (HTTP/MIME bindings are not supported)", b.Attr("name"))
		return p
	}
	p.Addressing = l.usesAddressing(b)
	if sb.Space == nsSOAP12 {
		p.SOAPVersion = "1.2"
	} else if sb.Space != nsSOAP11 {
		l.warn("binding %s is not a SOAP binding", b.Attr("name"))
		return p
	}
	ptq := qn{}
	ptq.ns, ptq.local = b.QName(b.Attr("type"))
	pt := l.portTypes[ptq]
	if pt == nil {
		l.warn("portType %s not found for binding %s", ptq.local, b.Attr("name"))
		return p
	}
	defStyle := sb.Attr("style")
	if defStyle == "" {
		defStyle = "document"
	}
	for _, bop := range b.Elems("operation") {
		p.Operations = append(p.Operations, l.buildOperation(p.SOAPVersion, defStyle, bop, pt))
	}
	return p
}

func (l *loader) buildOperation(ver, defStyle string, bop, pt *xmldom.Node) Operation {
	op := Operation{Name: bop.Attr("name"), Style: defStyle, Use: "literal"}
	if so := bop.First("operation"); so != nil {
		op.Action = so.Attr("soapAction")
		if s := so.Attr("style"); s != "" {
			op.Style = s
		}
	}
	var ptop *xmldom.Node
	for _, o := range pt.Elems("operation") {
		if o.Attr("name") == op.Name {
			ptop = o
			break
		}
	}
	var inMsg, outMsg *xmldom.Node
	if ptop != nil {
		if d := ptop.First("documentation"); d != nil {
			op.Documentation = d.TrimText()
		}
		in, out := ptop.First("input"), ptop.First("output")
		op.OneWay = out == nil
		lookup := func(n *xmldom.Node) *xmldom.Node {
			if n == nil {
				return nil
			}
			q := qn{}
			q.ns, q.local = n.QName(n.Attr("message"))
			m := l.messages[q]
			if m == nil {
				l.warn("message %s not found (operation %s)", q.local, op.Name)
			}
			return m
		}
		inMsg, outMsg = lookup(in), lookup(out)
		for _, f := range ptop.Elems("fault") {
			op.Faults = append(op.Faults, f.Attr("name"))
		}
	}
	op.Request = l.renderMessage(ver, &op, bop.First("input"), inMsg, op.Name)
	if !op.OneWay {
		op.Response = l.renderMessage(ver, &op, bop.First("output"), outMsg, op.Name+"Response")
	}
	op.InputNS, op.InputName = bodyRoot(op.Request)
	return op
}

// messageBinding says where the parts of a message go.
type messageBinding struct {
	use, ns  string
	parts    []*xmldom.Node // in the Body
	headers  []*xmldom.Node // the soap:header elements
	attached []string       // parts that travel beside the envelope, with their types
}

// bindingOf reads the input or output of an operation in a binding.
func (l *loader) bindingOf(dir, msg *xmldom.Node) messageBinding {
	var b messageBinding
	var named, elsewhere = map[string]bool(nil), map[string]bool{}
	types := map[string]string{}
	var order []string
	var read func(*xmldom.Node)
	read = func(n *xmldom.Node) {
		for _, c := range n.Children {
			switch c.Local {
			case "multipartRelated", "part": // SOAP with attachments: the body is one of the parts
				read(c)
			case "body":
				b.use, b.ns = c.Attr("use"), c.Attr("namespace")
				if c.HasAttr("parts") {
					named = map[string]bool{}
					for _, x := range strings.Fields(c.Attr("parts")) {
						named[x] = true
					}
				}
			case "header":
				b.headers = append(b.headers, c)
				q := qn{}
				if q.ns, q.local = c.QName(c.Attr("message")); l.messages[q] == msg { // another message can have a part of the same name
					elsewhere[c.Attr("part")] = true
				}
			case "content":
				p := c.Attr("part")
				if p == "" {
					continue
				}
				if elsewhere[p] = true; types[p] == "" {
					order = append(order, p)
				} else {
					types[p] += ", "
				}
				types[p] += orDefault(c.Attr("type"), "any type")
			}
		}
	}
	if dir != nil {
		read(dir)
	}
	if msg != nil {
		for _, pn := range msg.Elems("part") {
			if n := pn.Attr("name"); (named != nil && named[n]) || (named == nil && !elsewhere[n]) {
				b.parts = append(b.parts, pn)
			}
		}
	}
	for _, p := range order {
		if !named[p] {
			b.attached = append(b.attached, p+" ("+types[p]+")")
		}
	}
	return b
}

// renderMessage builds a sample SOAP envelope for one direction of an operation.
func (l *loader) renderMessage(ver string, op *Operation, dir *xmldom.Node, msg *xmldom.Node, rpcWrapper string) string {
	g := &gen{l: l, prefixes: map[string]string{}, stack: map[string]int{}}
	var bodyXML, headerXML strings.Builder
	b := l.bindingOf(dir, msg)
	if b.use != "" {
		op.Use = b.use
	}
	bodyNS := b.ns
	for _, h := range b.headers {
		l.emitHeader(g, &headerXML, h)
	}
	if msg != nil {
		parts := b.parts
		if op.Style == "rpc" {
			ind := 2
			tag := rpcWrapper
			if pf := g.pfx(bodyNS); pf != "" {
				tag = pf + ":" + rpcWrapper
			}
			var inner strings.Builder
			for _, pn := range parts {
				g.partXML(&inner, pn, ind+1, true)
			}
			bodyXML.WriteString(strings.Repeat("  ", ind) + "<" + tag + ">\n" + inner.String() + strings.Repeat("  ", ind) + "</" + tag + ">\n")
		} else {
			for _, pn := range parts {
				g.partXML(&bodyXML, pn, 2, false)
			}
		}
	}
	for _, a := range b.attached {
		bodyXML.WriteString("    <!--" + strings.ReplaceAll(esc("The part "+a+" is not in the Body: add it under Attachments"), "--", "- -") + "-->\n")
	}
	return g.envelope(ver, headerXML.String(), bodyXML.String())
}

// bodyRoot returns the namespace and local name of the first element inside soap:Body.
func bodyRoot(env string) (ns, local string) {
	root, err := xmldom.Parse(strings.NewReader(env))
	if err != nil {
		return "", ""
	}
	if b := root.First("Body"); b != nil && len(b.Children) > 0 {
		return b.Children[0].Space, b.Children[0].Local
	}
	return "", ""
}

func (l *loader) emitHeader(g *gen, sb *strings.Builder, h *xmldom.Node) {
	q := qn{}
	q.ns, q.local = h.QName(h.Attr("message"))
	m := l.messages[q]
	if m == nil {
		return
	}
	for _, pn := range m.Elems("part") {
		if pn.Attr("name") == h.Attr("part") {
			g.partXML(sb, pn, 2, false)
		}
	}
}

const nsWSU = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd"

// addressing assertion namespaces: WSDL binding (2006), metadata (2007) and the old WS-Policy addressing (2004/08)
var addrNS = map[string]bool{
	"http://www.w3.org/2006/05/addressing/wsdl":               true,
	"http://www.w3.org/2007/05/addressing/metadata":           true,
	"http://schemas.xmlsoap.org/ws/2004/08/addressing/policy": true,
	"http://www.w3.org/2007/02/addressing/metadata":           true,
}

func policyID(n *xmldom.Node) string {
	if id := n.AttrNS(nsWSU, "Id"); id != "" {
		return id
	}
	if id := n.Attr("Id"); id != "" {
		return id
	}
	return n.Attr("Name")
}

// usesAddressing looks for an addressing assertion on the binding: directly, in an inline wsp:Policy,
// or in a policy it references with wsp:PolicyReference.
func (l *loader) usesAddressing(b *xmldom.Node) bool {
	seen := map[*xmldom.Node]bool{}
	var scan func(n *xmldom.Node) bool
	scan = func(n *xmldom.Node) bool {
		if n == nil || seen[n] {
			return false
		}
		seen[n] = true
		for _, c := range n.Children {
			switch {
			case (c.Local == "UsingAddressing" || c.Local == "Addressing") && addrNS[c.Space]:
				return true
			case c.Local == "PolicyReference":
				if scan(l.policies[strings.TrimPrefix(c.Attr("URI"), "#")]) {
					return true
				}
			case c.Local == "operation" || c.Local == "input" || c.Local == "output" || c.Local == "fault":
				// per-operation policies are not considered here
			default:
				if scan(c) {
					return true
				}
			}
		}
		return false
	}
	return scan(b)
}

// IsText reports whether a WSDL source is the document itself, not where to find it.
func IsText(source string) bool { return strings.HasPrefix(trimText(source), "<") }

// trimText takes off spaces and the byte-order mark that editors put before a document.
func trimText(s string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "\ufeff"))
}

// IsURL reports whether a WSDL source is an address on a server.
func IsURL(source string) bool { return isHTTP(strings.TrimSpace(source)) }
