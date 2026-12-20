package wsdl

import (
	"encoding/base64"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/soapdeck/soapdeck/internal/xmldom"
)

const nsXSI = "http://www.w3.org/2001/XMLSchema-instance"

// Schema keeps a loaded WSDL's schemas so messages can be checked against them (SoapUI's "Schema Compliance").
type Schema struct{ l *loader }

var (
	schemaMu    sync.Mutex
	schemaCache = map[string]*Schema{}
)

// LoadSchema loads a WSDL for validation. Results are cached by source, so a suite that validates every step
// loads each WSDL once; pass fresh=true to reload (after the WSDL changed).
func LoadSchema(source string, client *http.Client, fresh bool) (*Schema, error) {
	schemaMu.Lock()
	defer schemaMu.Unlock()
	if s := schemaCache[source]; s != nil && !fresh {
		return s, nil
	}
	l := newLoader(client)
	src := strings.TrimSpace(source)
	var err error
	if strings.HasPrefix(src, "<") {
		var root *xmldom.Node
		if root, err = xmldom.Parse(strings.NewReader(src)); err == nil {
			err = l.addRoot(root, "")
		}
	} else {
		err = l.loadDoc(src, true)
	}
	if err != nil {
		return nil, err
	}
	s := &Schema{l: l}
	schemaCache[source] = s
	return s, nil
}

// Validate checks a SOAP response envelope against the output message of binding/operation (input
// message when request is true). It returns the problems found, at most 25; none means the message complies.
// A SOAP Fault is accepted: whether a fault is wanted is what the fault/noFault assertions are for.
func (s *Schema) Validate(binding, operation, envelope string, request bool) ([]string, error) {
	root, body, errs, err := envelopeParts(envelope)
	if err != nil || len(errs) > 0 {
		return errs, err
	}
	if !request && len(body.Children) == 1 && body.Children[0].Local == "Fault" && body.Children[0].Space == root.Space {
		return nil, nil
	}
	if s.l == nil {
		return nil, fmt.Errorf("no WSDL loaded")
	}

	b := s.binding(binding)
	if b == nil {
		return nil, fmt.Errorf("binding %s not found in the WSDL", binding)
	}
	var bop *xmldom.Node
	for _, o := range b.Elems("operation") {
		if o.Attr("name") == operation {
			bop = o
		}
	}
	if bop == nil {
		return nil, fmt.Errorf("operation %s not found in binding %s", operation, binding)
	}
	style := "document"
	if sb := b.First("binding"); sb != nil && sb.Attr("style") != "" {
		style = sb.Attr("style")
	}
	if so := bop.First("operation"); so != nil && so.Attr("style") != "" {
		style = so.Attr("style")
	}
	dirName := "output"
	if request {
		dirName = "input"
	}
	dir := bop.First(dirName)
	msg := s.message(b, operation, dirName)
	if msg == nil {
		return nil, fmt.Errorf("no %s message for operation %s", dirName, operation)
	}

	var bodyNS string
	var bodyParts map[string]bool
	headerBound := map[string]bool{}
	if dir != nil {
		for _, c := range dir.Children {
			switch c.Local {
			case "body":
				if c.Attr("use") == "encoded" {
					return nil, fmt.Errorf("operation %s uses SOAP encoding (rpc/encoded): schema compliance only covers literal messages", operation)
				}
				bodyNS = c.Attr("namespace")
				if ps := c.Attr("parts"); ps != "" {
					bodyParts = map[string]bool{}
					for _, x := range strings.Fields(ps) {
						bodyParts[x] = true
					}
				}
			case "header":
				headerBound[c.Attr("part")] = true
			}
		}
	}
	var parts []*xmldom.Node
	for _, pn := range msg.Elems("part") {
		if (bodyParts != nil && !bodyParts[pn.Attr("name")]) || (bodyParts == nil && headerBound[pn.Attr("name")]) {
			continue
		}
		parts = append(parts, pn)
	}

	v := &validator{l: s.l, depth: map[string]int{}}
	kids := body.Children
	if style == "rpc" {
		wrapper := operation
		if !request {
			wrapper += "Response"
		}
		if len(kids) != 1 {
			return []string{fmt.Sprintf("Body: expected one element (the rpc wrapper %s), found %d", wrapper, len(kids))}, nil
		}
		w := kids[0]
		// the wrapper's name is not fixed for responses (it is only a convention), its namespace is
		if bodyNS != "" && w.Space != bodyNS {
			v.errf("/"+w.Local, "rpc wrapper is in namespace %q, the binding says %q", w.Space, bodyNS)
		}
		byName := map[string]*xmldom.Node{}
		for _, pn := range parts {
			byName[pn.Attr("name")] = pn
		}
		seen := map[string]bool{}
		for _, c := range w.Children {
			pn := byName[c.Local]
			path := "/" + w.Local + "/" + c.Local
			if pn == nil {
				v.errf(path, "unexpected part element %s", c.Local)
				continue
			}
			seen[c.Local] = true
			v.part(pn, c, path)
		}
		for _, pn := range parts {
			if !seen[pn.Attr("name")] {
				v.errf("/"+w.Local, "missing part %s", pn.Attr("name"))
			}
		}
		return v.errs, nil
	}

	if len(kids) != len(parts) {
		var want []string
		for _, pn := range parts {
			want = append(want, pn.Attr("element")+pn.Attr("type"))
		}
		var got []string
		for _, c := range kids {
			got = append(got, c.Local)
		}
		v.errf("/Body", "expected %d element(s) %v, found %d %v", len(parts), want, len(kids), got)
		if len(kids) < len(parts) {
			parts = parts[:len(kids)]
		} else {
			kids = kids[:len(parts)]
		}
	}
	for i, pn := range parts {
		v.part(pn, kids[i], "/"+kids[i].Local)
	}
	return v.errs, nil
}

// Envelope checks only that a message is a well-formed SOAP envelope with a Body (needs no WSDL).
func (s *Schema) Envelope(envelope string) ([]string, error) {
	_, _, errs, err := envelopeParts(envelope)
	return errs, err
}

func envelopeParts(envelope string) (root, body *xmldom.Node, errs []string, err error) {
	root, err = xmldom.Parse(strings.NewReader(envelope))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("not well-formed XML: %w", err)
	}
	if root == nil {
		return nil, nil, nil, fmt.Errorf("empty response")
	}
	if root.Local != "Envelope" || (root.Space != Env11 && root.Space != Env12) {
		return root, nil, []string{fmt.Sprintf("root element is {%s}%s, not a SOAP Envelope", root.Space, root.Local)}, nil
	}
	for _, c := range root.Children {
		if c.Local == "Body" && c.Space == root.Space {
			body = c
		}
	}
	if body == nil {
		return root, nil, []string{"the Envelope has no Body"}, nil
	}
	return root, body, nil, nil
}

// ValidateOp is Validate with the operation given as SoapDeck's opKey (service/port/operation).
func (s *Schema) ValidateOp(opKey, envelope string, request bool) ([]string, error) {
	parts := strings.Split(opKey, "/")
	if len(parts) < 3 {
		return nil, fmt.Errorf("bad operation key %q", opKey)
	}
	svc, port, op := parts[0], strings.Join(parts[1:len(parts)-1], "/"), parts[len(parts)-1]
	if s.l != nil && s.l.version == "2.0" {
		return nil, fmt.Errorf("schema compliance covers WSDL 1.1 services; this is WSDL 2.0")
	}
	binding := port // services without a <service> element use the binding name as port name
	if s.l != nil {
		for _, sn := range s.l.services {
			if sn.Attr("name") != svc {
				continue
			}
			for _, pn := range sn.Elems("port") {
				if pn.Attr("name") == port {
					_, binding = pn.QName(pn.Attr("binding"))
				}
			}
		}
	}
	return s.Validate(binding, op, envelope, request)
}

func (s *Schema) binding(name string) *xmldom.Node {
	for q, b := range s.l.bindings {
		if q.local == name {
			return b
		}
	}
	return nil
}

func (s *Schema) message(b *xmldom.Node, op, dir string) *xmldom.Node {
	ptq := qn{}
	ptq.ns, ptq.local = b.QName(b.Attr("type"))
	pt := s.l.portTypes[ptq]
	if pt == nil {
		return nil
	}
	for _, o := range pt.Elems("operation") {
		if o.Attr("name") != op {
			continue
		}
		d := o.First(dir)
		if d == nil {
			return nil
		}
		q := qn{}
		q.ns, q.local = d.QName(d.Attr("message"))
		return s.l.messages[q]
	}
	return nil
}

type validator struct {
	l     *loader
	errs  []string
	depth map[string]int
}

func (v *validator) errf(path, f string, a ...any) {
	if len(v.errs) == 25 {
		v.errs = append(v.errs, "… more problems not shown")
	}
	if len(v.errs) > 25 {
		return
	}
	v.errs = append(v.errs, path+": "+fmt.Sprintf(f, a...))
}

func (v *validator) part(pn, n *xmldom.Node, path string) {
	if e := pn.Attr("element"); e != "" {
		q := qn{}
		q.ns, q.local = pn.QName(e)
		it := v.l.elements[q]
		if it == nil {
			v.errf(path, "element %s is not declared in any schema", q.local)
			return
		}
		if n.Space != q.ns || n.Local != q.local {
			v.errf(path, "expected element {%s}%s, found {%s}%s", q.ns, q.local, n.Space, n.Local)
			return
		}
		v.element(n, (&gen{l: v.l}).declSpec(it.n, it.s, true), path)
		return
	}
	if t := pn.Attr("type"); t != "" {
		q := qn{}
		q.ns, q.local = pn.QName(t)
		v.element(n, elemSpec{name: pn.Attr("name"), typ: q, hasType: true, sch: &schemaInfo{}, min: 1, max: "1"}, path)
	}
}

// element checks one instance element against its declaration (name already matched).
func (v *validator) element(n *xmldom.Node, sp elemSpec, path string) {
	if strings.Count(path, "/") > 60 {
		return
	}
	if nilv := n.AttrNS(nsXSI, "nil"); nilv == "true" || nilv == "1" {
		decl := v.declNode(sp)
		if decl != nil && decl.Attr("nillable") != "true" && decl.Attr("nillable") != "1" {
			v.errf(path, "xsi:nil is set but the element is not nillable")
		}
		if len(n.Children) > 0 || strings.TrimSpace(n.Text) != "" {
			v.errf(path, "a nil element must be empty")
		}
		return
	}
	// xsi:type picks a derived type
	if xt := n.AttrNS(nsXSI, "type"); xt != "" {
		q := qn{}
		q.ns, q.local = n.QName(xt)
		if q.ns == nsXSD || v.l.ctypes[q] != nil || v.l.stypes[q] != nil {
			sp.typ, sp.hasType, sp.ict, sp.ist = q, true, nil, nil
		} else {
			v.errf(path, "xsi:type %s is not declared", xt)
			return
		}
	}
	switch {
	case sp.ict != nil:
		v.complex(n, sp.ict, sp.sch, path)
	case sp.ist != nil:
		v.noChildren(n, path)
		v.simple(strings.TrimSpace(n.Text), sp.ist, path, 0)
	case sp.hasType:
		v.typed(n, sp.typ, path)
	default:
		// no type: anyType, anything goes
	}
}

func (v *validator) declNode(sp elemSpec) *xmldom.Node {
	if it := v.l.elements[qn{sp.ns, sp.name}]; it != nil {
		return it.n
	}
	return nil
}

func (v *validator) typed(n *xmldom.Node, q qn, path string) {
	if q.ns == nsXSD {
		if q.local == "anyType" {
			return
		}
		v.noChildren(n, path)
		v.builtin(strings.TrimSpace(n.Text), q.local, path)
		return
	}
	if it := v.l.ctypes[q]; it != nil {
		v.complex(n, it.n, it.s, path)
		return
	}
	if it := v.l.stypes[q]; it != nil {
		v.noChildren(n, path)
		v.simple(strings.TrimSpace(n.Text), it.n, path, 0)
		return
	}
	v.errf(path, "type %s is not declared", q.local)
}

func (v *validator) noChildren(n *xmldom.Node, path string) {
	if len(n.Children) > 0 {
		v.errf(path, "simple-typed element contains child element %s", n.Children[0].Local)
	}
}

// model is a complex type's content, resolved through extensions and group references.
type model struct {
	particles []*xmldom.Node // the effective content particles in order (base first)
	schemas   []*schemaInfo
	attrs     map[qn]*xmldom.Node
	attrSch   map[qn]*schemaInfo
	anyAttr   bool
	unsure    bool // an attribute declaration could not be resolved: skip the unexpected-attribute check
	mixed     bool
	simple    *xmldom.Node // simpleContent base or restriction (type QName as node attr) when text-only
	simpleQ   *qn
}

func (v *validator) complex(n *xmldom.Node, ct *xmldom.Node, s *schemaInfo, path string) {
	m := &model{attrs: map[qn]*xmldom.Node{}, attrSch: map[qn]*schemaInfo{}}
	m.mixed = ct.Attr("mixed") == "true"
	v.collect(ct, s, m, 0)

	// attributes
	for _, a := range n.Attrs {
		if a.Space == nsXSI || a.Space == xmldom.XMLNS || a.Space == "xmlns" {
			continue
		}
		decl := m.attrs[qn{a.Space, a.Local}]
		if decl == nil {
			if !m.anyAttr && !m.unsure {
				v.errf(path, "unexpected attribute %s", a.Local)
			}
			continue
		}
		v.attrValue(a.Value, decl, m.attrSch[qn{a.Space, a.Local}], path+"/@"+a.Local)
	}
	for q, decl := range m.attrs {
		if decl.Attr("use") == "required" && !hasAttr(n, q) {
			v.errf(path, "missing required attribute %s", q.local)
		}
	}

	if m.simpleQ != nil || m.simple != nil {
		v.noChildren(n, path)
		if m.simpleQ != nil {
			if m.simpleQ.ns == nsXSD {
				v.builtin(strings.TrimSpace(n.Text), m.simpleQ.local, path)
			} else if it := v.l.stypes[*m.simpleQ]; it != nil {
				v.simple(strings.TrimSpace(n.Text), it.n, path, 0)
			}
		}
		if m.simple != nil {
			v.facets(strings.TrimSpace(n.Text), m.simple, path)
		}
		return
	}
	if !m.mixed && strings.TrimSpace(n.Text) != "" && len(m.particles) > 0 {
		v.errf(path, "text is not allowed here (element-only content)")
	}

	kids := n.Children
	if len(m.particles) == 0 {
		if len(kids) > 0 {
			v.errf(path, "no child elements are allowed, found %s", kids[0].Local)
		}
		return
	}
	mt := &matcher{v: v, kids: kids, decls: map[int]elemSpec{}}
	pos := map[int]bool{0: true}
	for i, p := range m.particles {
		pos = mt.match(p, m.schemas[i], pos, 0)
		if len(pos) == 0 {
			break
		}
	}
	if !pos[len(kids)] {
		at := mt.furthest
		if at < len(kids) {
			if exp := mt.expectedAt[at]; len(exp) > 0 {
				v.errf(path, "unexpected element %s (expected %s)", kids[at].Local, strings.Join(uniq(exp), " or "))
			} else {
				v.errf(path, "unexpected element %s", kids[at].Local)
			}
		} else if exp := mt.expectedAt[len(kids)]; len(exp) > 0 {
			v.errf(path, "missing element %s", strings.Join(uniq(exp), " or "))
		} else {
			v.errf(path, "content does not match the schema")
		}
		// still check the children that did match a declaration
	}
	for i, c := range kids {
		sp, ok := mt.decls[i]
		if !ok {
			continue // matched by xsd:any
		}
		v.element(c, sp, path+"/"+c.Local)
	}
}

func hasAttr(n *xmldom.Node, q qn) bool {
	for _, a := range n.Attrs {
		if a.Space == q.ns && a.Local == q.local {
			return true
		}
	}
	return false
}

func uniq(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range s {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	if len(out) > 6 {
		out = append(out[:6], "…")
	}
	return out
}

// collect gathers content particles and attributes of a complexType, following complexContent/simpleContent.
func (v *validator) collect(ct *xmldom.Node, s *schemaInfo, m *model, depth int) {
	if depth > 12 {
		m.unsure = true
		return
	}
	for _, c := range ct.Children {
		switch c.Local {
		case "sequence", "choice", "all", "group":
			m.particles = append(m.particles, c)
			m.schemas = append(m.schemas, s)
		case "attribute":
			v.addAttr(c, s, m)
		case "attributeGroup":
			v.addAttrGroup(c, m, 0)
		case "anyAttribute":
			m.anyAttr = true
		case "complexContent", "simpleContent":
			if c.Attr("mixed") == "true" {
				m.mixed = true
			}
			for _, d := range c.Children {
				if d.Local != "extension" && d.Local != "restriction" {
					continue
				}
				base := qn{}
				if b := d.Attr("base"); b != "" {
					base.ns, base.local = d.QName(b)
				}
				if c.Local == "simpleContent" {
					if base.ns == nsXSD || v.l.stypes[base] != nil {
						bq := base
						m.simpleQ = &bq
					} else if it := v.l.ctypes[base]; it != nil {
						// simpleContent extending a complex type with simple content: take its base
						v.collect(it.n, it.s, m, depth+1)
						m.particles, m.schemas = nil, nil
					}
					if d.Local == "restriction" {
						m.simple = d
					}
					if m.simpleQ == nil && m.simple == nil {
						bq := qn{nsXSD, "string"}
						m.simpleQ = &bq
					}
				} else if d.Local == "extension" {
					if it := v.l.ctypes[base]; it != nil {
						v.collect(it.n, it.s, m, depth+1)
					} else if base.ns != nsXSD || base.local != "anyType" {
						if base.local != "" && v.l.stypes[base] == nil && base.ns != nsXSD {
							m.unsure = true
						}
					}
				} else {
					// restriction of complex content: the restriction restates the content; attributes are inherited
					if it := v.l.ctypes[base]; it != nil {
						sub := &model{attrs: m.attrs, attrSch: m.attrSch}
						v.collect(it.n, it.s, sub, depth+1)
						m.anyAttr = m.anyAttr || sub.anyAttr
						m.unsure = m.unsure || sub.unsure
					}
				}
				v.collect(d, s, m, depth+1)
			}
		}
	}
}

func (v *validator) addAttr(a *xmldom.Node, s *schemaInfo, m *model) {
	if a.Attr("use") == "prohibited" {
		return
	}
	if ref := a.Attr("ref"); ref != "" {
		q := qn{}
		q.ns, q.local = a.QName(ref)
		if q.ns == xmldom.XMLNS {
			return
		}
		it := v.l.attrs[q]
		if it == nil {
			m.unsure = true
			return
		}
		// use="required" lives on the reference
		decl := it.n
		if a.Attr("use") == "required" {
			decl = &xmldom.Node{Local: "attribute", Attrs: append(append([]xmldom.Attr{}, it.n.Attrs...), xmldom.Attr{Local: "use", Value: "required"}), Children: it.n.Children, NS: it.n.NS, Parent: it.n.Parent}
		}
		m.attrs[q], m.attrSch[q] = decl, it.s
		return
	}
	q := qn{local: a.Attr("name")}
	if a.Attr("form") == "qualified" || (a.Attr("form") == "" && s.attrQual) {
		q.ns = s.tns
	}
	m.attrs[q], m.attrSch[q] = a, s
}

func (v *validator) addAttrGroup(c *xmldom.Node, m *model, depth int) {
	ref := c.Attr("ref")
	if ref == "" || depth > 8 {
		return
	}
	q := qn{}
	q.ns, q.local = c.QName(ref)
	it := v.l.agroups[q]
	if it == nil {
		m.unsure = true
		return
	}
	for _, x := range it.n.Children {
		switch x.Local {
		case "attribute":
			v.addAttr(x, it.s, m)
		case "attributeGroup":
			v.addAttrGroup(x, m, depth+1)
		case "anyAttribute":
			m.anyAttr = true
		}
	}
}

func (v *validator) attrValue(val string, decl *xmldom.Node, s *schemaInfo, path string) {
	if f := decl.Attr("fixed"); f != "" && val != f {
		v.errf(path, "value %q must be %q (fixed)", val, f)
	}
	if t := decl.Attr("type"); t != "" {
		q := qn{}
		q.ns, q.local = decl.QName(t)
		if q.ns == nsXSD {
			v.builtin(val, q.local, path)
		} else if it := v.l.stypes[q]; it != nil {
			v.simple(val, it.n, path, 0)
		}
	} else if st := decl.First("simpleType"); st != nil {
		v.simple(val, st, path, 0)
	}
}

// matcher matches child elements against particles; positions are sets so optional and repeated particles
// need no backtracking.
type matcher struct {
	v          *validator
	kids       []*xmldom.Node
	decls      map[int]elemSpec
	furthest   int
	expectedAt map[int][]string
}

func (mt *matcher) expect(pos int, name string) {
	if mt.expectedAt == nil {
		mt.expectedAt = map[int][]string{}
	}
	mt.expectedAt[pos] = append(mt.expectedAt[pos], name)
}

func (mt *matcher) reach(pos int) {
	if pos > mt.furthest {
		mt.furthest = pos
	}
}

func occurs(p *xmldom.Node) (int, int) {
	min := atoiDefault(p.Attr("minOccurs"), 1)
	maxS := orDefault(p.Attr("maxOccurs"), "1")
	max := atoiDefault(maxS, 1)
	if maxS == "unbounded" {
		max = 1 << 30
	}
	return min, max
}

// match returns every position reachable after matching particle p (with its occurrence bounds) from any of start.
func (mt *matcher) match(p *xmldom.Node, s *schemaInfo, start map[int]bool, depth int) map[int]bool {
	if depth > 40 {
		return start
	}
	min, max := occurs(p)
	if p.Local == "group" && p.Attr("ref") != "" {
		q := qn{}
		q.ns, q.local = p.QName(p.Attr("ref"))
		it := mt.v.l.groups[q]
		if it == nil {
			return start
		}
		var inner *xmldom.Node
		for _, c := range it.n.Children {
			if c.Local == "sequence" || c.Local == "choice" || c.Local == "all" {
				inner = c
			}
		}
		if inner == nil {
			return start
		}
		return mt.repeat(start, min, max, func(from map[int]bool) map[int]bool { return mt.once(inner, it.s, from, depth+1) })
	}
	return mt.repeat(start, min, max, func(from map[int]bool) map[int]bool { return mt.once(p, s, from, depth+1) })
}

func (mt *matcher) repeat(start map[int]bool, min, max int, one func(map[int]bool) map[int]bool) map[int]bool {
	out := map[int]bool{}
	if min == 0 {
		for k := range start {
			out[k] = true
		}
	}
	cur := start
	for i := 1; i <= max && len(cur) > 0; i++ {
		next := one(cur)
		// stop when nothing advances (an empty-matching particle would loop forever)
		progressed := false
		for k := range next {
			if !cur[k] {
				progressed = true
			}
		}
		if i >= min {
			for k := range next {
				out[k] = true
			}
		}
		if !progressed {
			if i < min {
				for k := range next {
					out[k] = true
				}
			}
			break
		}
		cur = next
	}
	return out
}

// once matches a single occurrence of p's body.
func (mt *matcher) once(p *xmldom.Node, s *schemaInfo, start map[int]bool, depth int) map[int]bool {
	switch p.Local {
	case "element":
		sp := (&gen{l: mt.v.l}).declSpec(p, s, false)
		subs := mt.substitutes(sp)
		out := map[int]bool{}
		for pos := range start {
			if pos < len(mt.kids) {
				k := mt.kids[pos]
				for _, cand := range subs {
					if k.Local == cand.name && k.Space == cand.ns {
						out[pos+1] = true
						mt.decls[pos] = cand
						mt.reach(pos + 1)
						break
					}
				}
			}
			if !out[pos+1] {
				mt.expect(pos, sp.name)
			}
		}
		return out
	case "any":
		out := map[int]bool{}
		for pos := range start {
			if pos < len(mt.kids) && anyAllows(p, s, mt.kids[pos].Space) {
				out[pos+1] = true
				mt.reach(pos + 1)
			} else {
				mt.expect(pos, "any element")
			}
		}
		return out
	case "sequence":
		cur := start
		for _, c := range p.Children {
			if !isParticle(c) {
				continue
			}
			cur = mt.match(c, s, cur, depth+1)
			if len(cur) == 0 {
				break
			}
		}
		return cur
	case "choice":
		out := map[int]bool{}
		for _, c := range p.Children {
			if !isParticle(c) {
				continue
			}
			for k := range mt.match(c, s, start, depth+1) {
				out[k] = true
			}
		}
		return out
	case "all":
		// any order, each at most once: greedy
		out := map[int]bool{}
		for pos := range start {
			used := map[*xmldom.Node]bool{}
			cur := pos
			for {
				advanced := false
				for _, c := range p.Children {
					if c.Local != "element" || used[c] {
						continue
					}
					if r := mt.once(c, s, map[int]bool{cur: true}, depth+1); r[cur+1] {
						used[c], cur, advanced = true, cur+1, true
						break
					}
				}
				if !advanced {
					break
				}
			}
			ok := true
			for _, c := range p.Children {
				if c.Local == "element" && !used[c] && atoiDefault(c.Attr("minOccurs"), 1) > 0 {
					ok = false
					mt.expect(cur, c.Attr("name")+c.Attr("ref"))
				}
			}
			if ok {
				out[cur] = true
			}
		}
		return out
	case "group":
		return mt.match(p, s, start, depth+1)
	}
	return start
}

func isParticle(n *xmldom.Node) bool {
	switch n.Local {
	case "element", "sequence", "choice", "group", "any", "all":
		return true
	}
	return false
}

// substitutes lists the element and the members of its substitution group.
func (mt *matcher) substitutes(sp elemSpec) []elemSpec {
	out := []elemSpec{sp}
	if mt.v.l.elements[qn{sp.ns, sp.name}] == nil {
		return out
	}
	for q, it := range mt.v.l.elements {
		sg := it.n.Attr("substitutionGroup")
		if sg == "" {
			continue
		}
		h := qn{}
		h.ns, h.local = it.n.QName(sg)
		if h.ns == sp.ns && h.local == sp.name {
			s2 := (&gen{l: mt.v.l}).declSpec(it.n, it.s, true)
			s2.name, s2.ns = q.local, q.ns
			out = append(out, s2)
		}
	}
	return out
}

func anyAllows(p *xmldom.Node, s *schemaInfo, ns string) bool {
	spec := strings.Fields(orDefault(p.Attr("namespace"), "##any"))
	for _, x := range spec {
		switch x {
		case "##any":
			return true
		case "##other":
			if ns != s.tns && ns != "" {
				return true
			}
		case "##targetNamespace":
			if ns == s.tns {
				return true
			}
		case "##local":
			if ns == "" {
				return true
			}
		default:
			if ns == x {
				return true
			}
		}
	}
	return false
}

// simple checks a value against a simpleType declaration.
func (v *validator) simple(val string, st *xmldom.Node, path string, depth int) {
	if depth > 10 {
		return
	}
	for _, c := range st.Children {
		switch c.Local {
		case "restriction":
			if b := c.Attr("base"); b != "" {
				q := qn{}
				q.ns, q.local = c.QName(b)
				if q.ns == nsXSD {
					v.builtin(val, q.local, path)
				} else if it := v.l.stypes[q]; it != nil {
					v.simple(val, it.n, path, depth+1)
				}
			} else if in := c.First("simpleType"); in != nil {
				v.simple(val, in, path, depth+1)
			}
			v.facets(val, c, path)
		case "list":
			for _, item := range strings.Fields(val) {
				if t := c.Attr("itemType"); t != "" {
					q := qn{}
					q.ns, q.local = c.QName(t)
					if q.ns == nsXSD {
						v.builtin(item, q.local, path)
					} else if it := v.l.stypes[q]; it != nil {
						v.simple(item, it.n, path, depth+1)
					}
				}
			}
		case "union":
			// accept when any member type accepts
			saved := v.errs
			members := strings.Fields(c.Attr("memberTypes"))
			okAny := len(members) == 0 && c.First("simpleType") == nil
			for _, mtn := range members {
				v.errs = nil
				q := qn{}
				q.ns, q.local = c.QName(mtn)
				if q.ns == nsXSD {
					v.builtin(val, q.local, path)
				} else if it := v.l.stypes[q]; it != nil {
					v.simple(val, it.n, path, depth+1)
				}
				if len(v.errs) == 0 {
					okAny = true
				}
			}
			for _, in := range c.Elems("simpleType") {
				v.errs = nil
				v.simple(val, in, path, depth+1)
				if len(v.errs) == 0 {
					okAny = true
				}
			}
			v.errs = saved
			if !okAny {
				v.errf(path, "value %q matches none of the union's member types", val)
			}
		}
	}
}

var patternCache sync.Map

func (v *validator) facets(val string, r *xmldom.Node, path string) {
	var enums []string
	var patterns []string
	for _, f := range r.Children {
		fv := f.Attr("value")
		switch f.Local {
		case "enumeration":
			enums = append(enums, fv)
		case "pattern":
			patterns = append(patterns, fv)
		case "length":
			if n := atoiDefault(fv, -1); n >= 0 && runeLen(val) != n {
				v.errf(path, "value %q must be exactly %d characters", clip(val), n)
			}
		case "minLength":
			if n := atoiDefault(fv, -1); n >= 0 && runeLen(val) < n {
				v.errf(path, "value %q is shorter than %d characters", clip(val), n)
			}
		case "maxLength":
			if n := atoiDefault(fv, -1); n >= 0 && runeLen(val) > n {
				v.errf(path, "value %q is longer than %d characters", clip(val), n)
			}
		case "minInclusive", "maxInclusive", "minExclusive", "maxExclusive":
			a, ok1 := new(big.Float).SetString(val)
			b, ok2 := new(big.Float).SetString(fv)
			if !ok1 || !ok2 {
				continue
			}
			c := a.Cmp(b)
			bad := (f.Local == "minInclusive" && c < 0) || (f.Local == "maxInclusive" && c > 0) ||
				(f.Local == "minExclusive" && c <= 0) || (f.Local == "maxExclusive" && c >= 0)
			if bad {
				v.errf(path, "value %s violates %s %s", val, f.Local, fv)
			}
		}
	}
	if len(enums) > 0 {
		found := false
		for _, e := range enums {
			if e == val {
				found = true
			}
		}
		if !found {
			v.errf(path, "value %q is not one of %s", clip(val), strings.Join(uniq(enums), ", "))
		}
	}
	if len(patterns) > 0 {
		// several patterns in one restriction are alternatives
		matched, checked := false, false
		for _, p := range patterns {
			re := compileXSDPattern(p)
			if re == nil {
				continue
			}
			checked = true
			if re.MatchString(val) {
				matched = true
			}
		}
		if checked && !matched {
			v.errf(path, "value %q does not match pattern %s", clip(val), patterns[0])
		}
	}
}

// compileXSDPattern translates an XSD regular expression (implicitly anchored) to Go's; nil when it uses
// syntax Go cannot express (character class subtraction, \i \c), in which case the facet is not checked.
func compileXSDPattern(p string) *regexp.Regexp {
	if re, ok := patternCache.Load(p); ok {
		r, _ := re.(*regexp.Regexp)
		return r
	}
	var re *regexp.Regexp
	if !strings.Contains(p, "-[") && !strings.Contains(p, `\i`) && !strings.Contains(p, `\c`) && !strings.Contains(p, `\I`) && !strings.Contains(p, `\C`) {
		q := strings.NewReplacer(`\p{IsBasicLatin}`, `\x00-\x7F`).Replace(p)
		re, _ = regexp.Compile(`^(?:` + q + `)$`)
	}
	patternCache.Store(p, re)
	return re
}

func runeLen(s string) int { return len([]rune(s)) }

func clip(s string) string {
	if len(s) > 60 {
		return s[:57] + "…"
	}
	return s
}

var (
	reInt      = regexp.MustCompile(`^[+-]?\d+$`)
	reDecimal  = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)$`)
	reFloat    = regexp.MustCompile(`^([+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?|INF|-INF|\+INF|NaN)$`)
	tz         = `(Z|[+-]\d{2}:\d{2})?`
	reDateTime = regexp.MustCompile(`^-?\d{4,}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?` + tz + `$`)
	reDate     = regexp.MustCompile(`^-?\d{4,}-\d{2}-\d{2}` + tz + `$`)
	reTime     = regexp.MustCompile(`^\d{2}:\d{2}:\d{2}(\.\d+)?` + tz + `$`)
	reDuration = regexp.MustCompile(`^-?P(?:\d+Y)?(?:\d+M)?(?:\d+D)?(?:T(?:\d+H)?(?:\d+M)?(?:\d+(?:\.\d+)?S)?)?$`)
	reGYear    = regexp.MustCompile(`^-?\d{4,}` + tz + `$`)
	reGYM      = regexp.MustCompile(`^-?\d{4,}-\d{2}` + tz + `$`)
	reGMonth   = regexp.MustCompile(`^--\d{2}` + tz + `$`)
	reGDay     = regexp.MustCompile(`^---\d{2}` + tz + `$`)
	reGMD      = regexp.MustCompile(`^--\d{2}-\d{2}` + tz + `$`)
	reHex      = regexp.MustCompile(`^([0-9a-fA-F]{2})*$`)
	reNCName   = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}._\-]*$`)
	reQName    = regexp.MustCompile(`^([\p{L}_][\p{L}\p{N}._\-]*:)?[\p{L}_][\p{L}\p{N}._\-]*$`)
	reLanguage = regexp.MustCompile(`^[a-zA-Z]{1,8}(-[a-zA-Z0-9]{1,8})*$`)
)

var intRanges = map[string][2]string{
	"long": {"-9223372036854775808", "9223372036854775807"}, "int": {"-2147483648", "2147483647"},
	"short": {"-32768", "32767"}, "byte": {"-128", "127"},
	"unsignedLong": {"0", "18446744073709551615"}, "unsignedInt": {"0", "4294967295"},
	"unsignedShort": {"0", "65535"}, "unsignedByte": {"0", "255"},
	"nonNegativeInteger": {"0", ""}, "positiveInteger": {"1", ""}, "nonPositiveInteger": {"", "0"}, "negativeInteger": {"", "-1"},
	"integer": {"", ""},
}

// builtin checks a value's lexical form for an XSD built-in type.
func (v *validator) builtin(val, typ, path string) {
	bad := func() { v.errf(path, "value %q is not a valid xs:%s", clip(val), typ) }
	if r, ok := intRanges[typ]; ok {
		if !reInt.MatchString(val) {
			bad()
			return
		}
		n, _ := new(big.Int).SetString(strings.TrimPrefix(val, "+"), 10)
		if r[0] != "" {
			lo, _ := new(big.Int).SetString(r[0], 10)
			if n.Cmp(lo) < 0 {
				bad()
				return
			}
		}
		if r[1] != "" {
			hi, _ := new(big.Int).SetString(r[1], 10)
			if n.Cmp(hi) > 0 {
				bad()
			}
		}
		return
	}
	ok := true
	switch typ {
	case "decimal":
		ok = reDecimal.MatchString(val)
	case "float", "double":
		ok = reFloat.MatchString(val)
	case "boolean":
		ok = val == "true" || val == "false" || val == "1" || val == "0"
	case "dateTime":
		ok = reDateTime.MatchString(val)
	case "date":
		ok = reDate.MatchString(val)
	case "time":
		ok = reTime.MatchString(val)
	case "duration":
		ok = reDuration.MatchString(val) && val != "P" && val != "-P" && !strings.HasSuffix(val, "T")
	case "gYear":
		ok = reGYear.MatchString(val)
	case "gYearMonth":
		ok = reGYM.MatchString(val)
	case "gMonth":
		ok = reGMonth.MatchString(val)
	case "gDay":
		ok = reGDay.MatchString(val)
	case "gMonthDay":
		ok = reGMD.MatchString(val)
	case "hexBinary":
		ok = reHex.MatchString(val)
	case "base64Binary":
		compact := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
				return -1
			}
			return r
		}, val)
		_, err := base64.StdEncoding.DecodeString(compact)
		ok = err == nil
	case "NCName", "ID", "IDREF", "ENTITY":
		ok = reNCName.MatchString(val)
	case "QName":
		ok = reQName.MatchString(val)
	case "language":
		ok = reLanguage.MatchString(val)
	}
	if !ok {
		bad()
	}
}
