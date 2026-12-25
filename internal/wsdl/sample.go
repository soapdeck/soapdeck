package wsdl

import (
	"encoding/xml"
	"fmt"
	"sort"
	"strings"

	"github.com/soapdeck/soapdeck/internal/xmldom"
)

// gen builds sample XML from XSD declarations.
type gen struct {
	l        *loader
	prefixes map[string]string // ns -> prefix
	order    []string
	stack    map[string]int
	open     map[*xmldom.Node]bool // types without a name that are being written
	elems    int                   // elements written so far
	short    bool                  // and some were left out
}

// maxElems is where a sample stops growing: a small type that contains itself in several places would give megabytes.
const maxElems = 3000

func (g *gen) pfx(ns string) string {
	if ns == "" {
		return ""
	}
	if p, ok := g.prefixes[ns]; ok {
		return p
	}
	p := fmt.Sprintf("ns%d", len(g.prefixes)+1)
	g.prefixes[ns] = p
	g.order = append(g.order, ns)
	return p
}

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (g *gen) envelope(ver, header, body string) string {
	env := Env11
	if ver == "1.2" {
		env = Env12
	}
	var sb strings.Builder
	sb.WriteString(`<soapenv:Envelope xmlns:soapenv="` + env + `"`)
	for _, ns := range g.order {
		sb.WriteString(` xmlns:` + g.prefixes[ns] + `="` + esc(ns) + `"`)
	}
	sb.WriteString(">\n")
	if strings.TrimSpace(header) == "" {
		sb.WriteString("  <soapenv:Header/>\n")
	} else {
		sb.WriteString("  <soapenv:Header>\n" + header + "  </soapenv:Header>\n")
	}
	if g.short {
		sb.WriteString("  <!--This sample is shortened: the whole message would be very long-->\n")
	}
	sb.WriteString("  <soapenv:Body>\n" + body + "  </soapenv:Body>\n")
	sb.WriteString("</soapenv:Envelope>")
	return sb.String()
}

type elemSpec struct {
	name, ns string
	typ      qn
	hasType  bool
	ict, ist *xmldom.Node
	sch      *schemaInfo
	min      int
	max      string
}

func (g *gen) partXML(sb *strings.Builder, part *xmldom.Node, ind int, rpc bool) {
	if e := part.Attr("element"); e != "" {
		q := qn{}
		q.ns, q.local = part.QName(e)
		if it := g.l.elements[q]; it != nil {
			sp := g.declSpec(it.n, it.s, true)
			sp.min, sp.max = 1, "1"
			g.elem(sb, sp, ind)
			return
		}
		g.l.warn("element %s not found in any schema", q.local)
		sb.WriteString(strings.Repeat("  ", ind) + "<!--element " + esc(q.local) + " not found-->\n")
		return
	}
	if t := part.Attr("type"); t != "" {
		q := qn{}
		q.ns, q.local = part.QName(t)
		sp := elemSpec{name: part.Attr("name"), typ: q, hasType: true, sch: &schemaInfo{}, min: 1, max: "1"}
		g.elem(sb, sp, ind)
	}
}

func atoiDefault(s string, d int) int {
	if s == "" {
		return d
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return d
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func (g *gen) declSpec(el *xmldom.Node, s *schemaInfo, global bool) elemSpec {
	if ref := el.Attr("ref"); ref != "" {
		q := qn{}
		q.ns, q.local = el.QName(ref)
		var sp elemSpec
		if it := g.l.elements[q]; it != nil {
			sp = g.declSpec(it.n, it.s, true)
		} else {
			sp = elemSpec{name: q.local, ns: q.ns, sch: s}
		}
		sp.min = atoiDefault(el.Attr("minOccurs"), 1)
		sp.max = orDefault(el.Attr("maxOccurs"), "1")
		return sp
	}
	sp := elemSpec{name: el.Attr("name"), sch: s,
		min: atoiDefault(el.Attr("minOccurs"), 1), max: orDefault(el.Attr("maxOccurs"), "1")}
	if global || el.Attr("form") == "qualified" || (el.Attr("form") == "" && s.qualified) {
		sp.ns = s.tns
	}
	if t := el.Attr("type"); t != "" {
		sp.typ.ns, sp.typ.local = el.QName(t)
		sp.hasType = true
	} else if c := el.First("complexType"); c != nil {
		sp.ict = c
	} else if c := el.First("simpleType"); c != nil {
		sp.ist = c
	}
	return sp
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (g *gen) elem(sb *strings.Builder, e elemSpec, ind int) {
	if e.max == "0" || ind > 28 {
		return
	}
	if e.min == 0 && e.hasType && g.l.ctypes[e.typ] != nil && g.stack[e.typ.ns+"|"+e.typ.local] >= 1 {
		return // optional recursive element: leave it out rather than emit an invalid empty one
	}
	if e.min == 0 && e.ict != nil && g.open[e.ict] {
		return
	}
	if g.elems++; g.elems > maxElems {
		g.short = true
		return
	}
	pad := strings.Repeat("  ", ind)
	repeats := e.max == "unbounded" || atoiDefault(e.max, 1) > 1
	if e.min == 0 && !repeats {
		sb.WriteString(pad + "<!--Optional:-->\n")
	}
	if repeats {
		if e.min == 0 {
			sb.WriteString(pad + "<!--Zero or more repetitions:-->\n")
		} else {
			sb.WriteString(pad + "<!--1 or more repetitions:-->\n")
		}
	}
	tag := e.name
	if p := g.pfx(e.ns); p != "" {
		tag = p + ":" + e.name
	}
	attrs, inner, text := g.content(e, ind+1)
	switch {
	case inner != "":
		sb.WriteString(pad + "<" + tag + attrs + ">\n" + inner + pad + "</" + tag + ">\n")
	case text != "":
		sb.WriteString(pad + "<" + tag + attrs + ">" + text + "</" + tag + ">\n")
	default:
		sb.WriteString(pad + "<" + tag + attrs + "/>\n")
	}
}

func (g *gen) content(e elemSpec, ind int) (attrs, inner, text string) {
	switch {
	case e.ict != nil:
		if g.open[e.ict] {
			return "", "", ""
		}
		if g.open == nil {
			g.open = map[*xmldom.Node]bool{}
		}
		g.open[e.ict] = true
		defer delete(g.open, e.ict)
		return g.complexContent(e.ict, e.sch, ind)
	case e.ist != nil:
		return "", "", esc(g.simpleSample(e.ist, e.sch, 0))
	case e.hasType:
		return g.typeContent(e.typ, ind)
	}
	return "", "", "?"
}

func (g *gen) typeContent(q qn, ind int) (attrs, inner, text string) {
	if q.ns == nsXSD {
		if q.local == "anyType" {
			return "", "", "?"
		}
		return "", "", esc(builtin(q.local))
	}
	key := q.ns + "|" + q.local
	if it := g.l.ctypes[q]; it != nil {
		if g.stack[key] >= 1 {
			return "", "", "" // recursive reference: emit an empty element
		}
		g.stack[key]++
		defer func() { g.stack[key]-- }()
		return g.complexContent(it.n, it.s, ind)
	}
	if it := g.l.stypes[q]; it != nil {
		return "", "", esc(g.simpleSample(it.n, it.s, 0))
	}
	return "", "", "?"
}

// complexContent renders attributes, child elements and text of a complexType.
func (g *gen) complexContent(ct *xmldom.Node, s *schemaInfo, ind int) (attrs, inner, text string) {
	var ib strings.Builder
	var ab strings.Builder
	g.children(ct, s, ind, &ab, &ib, &text)
	return ab.String(), ib.String(), text
}

func (g *gen) children(parent *xmldom.Node, s *schemaInfo, ind int, ab, ib *strings.Builder, text *string) {
	for _, c := range parent.Children {
		switch c.Local {
		case "sequence", "choice", "all":
			g.particle(c, s, ind, ib)
		case "group":
			g.groupRef(c, s, ind, ib)
		case "attribute":
			ab.WriteString(g.attribute(c, s))
		case "attributeGroup":
			g.attrGroup(c, ab)
		case "complexContent", "simpleContent":
			for _, d := range c.Children {
				if d.Local != "extension" && d.Local != "restriction" {
					continue
				}
				if base := d.Attr("base"); base != "" {
					q := qn{}
					q.ns, q.local = d.QName(base)
					if d.Local == "extension" || c.Local == "simpleContent" {
						g.baseInto(q, ind, ab, ib, text)
					}
				}
				g.children(d, s, ind, ab, ib, text)
			}
		}
	}
}

func (g *gen) baseInto(q qn, ind int, ab, ib *strings.Builder, text *string) {
	if q.ns == nsXSD {
		if q.local != "anyType" {
			*text = esc(builtin(q.local))
		}
		return
	}
	key := q.ns + "|" + q.local
	if it := g.l.ctypes[q]; it != nil {
		if g.stack[key] >= 2 {
			return
		}
		g.stack[key]++
		g.children(it.n, it.s, ind, ab, ib, text)
		g.stack[key]--
		return
	}
	if it := g.l.stypes[q]; it != nil {
		*text = esc(g.simpleSample(it.n, it.s, 0))
	}
}

func (g *gen) particle(p *xmldom.Node, s *schemaInfo, ind int, ib *strings.Builder) {
	if p.Attr("maxOccurs") == "0" {
		return
	}
	pad := strings.Repeat("  ", ind)
	switch p.Local {
	case "sequence", "all":
		for _, c := range p.Children {
			g.particle(c, s, ind, ib)
		}
	case "choice":
		var opts []*xmldom.Node
		for _, c := range p.Children {
			switch c.Local {
			case "element", "sequence", "choice", "group", "any":
				opts = append(opts, c)
			}
		}
		if len(opts) == 0 {
			return
		}
		ib.WriteString(fmt.Sprintf("%s<!--You have a CHOICE of the next %d items at this level (showing the first)-->\n", pad, len(opts)))
		g.particle(opts[0], s, ind, ib)
	case "element":
		g.elem(ib, g.declSpec(p, s, false), ind)
	case "group":
		g.groupRef(p, s, ind, ib)
	case "any":
		ib.WriteString(pad + "<!--You may enter ANY elements at this point-->\n")
	}
}

func (g *gen) groupRef(c *xmldom.Node, s *schemaInfo, ind int, ib *strings.Builder) {
	ref := c.Attr("ref")
	if ref == "" {
		return
	}
	q := qn{}
	q.ns, q.local = c.QName(ref)
	it := g.l.groups[q]
	if it == nil {
		return
	}
	key := "group|" + q.ns + "|" + q.local
	if g.stack[key] >= 2 {
		return
	}
	g.stack[key]++
	defer func() { g.stack[key]-- }()
	for _, x := range it.n.Children {
		g.particle(x, it.s, ind, ib)
	}
}

func (g *gen) attrGroup(c *xmldom.Node, ab *strings.Builder) {
	if ref := c.Attr("ref"); ref != "" {
		q := qn{}
		q.ns, q.local = c.QName(ref)
		key := "ag|" + q.ns + "|" + q.local
		if it := g.l.agroups[q]; it != nil && g.stack[key] < 2 {
			g.stack[key]++
			for _, x := range it.n.Children {
				switch x.Local {
				case "attribute":
					ab.WriteString(g.attribute(x, it.s))
				case "attributeGroup":
					g.attrGroup(x, ab)
				}
			}
			g.stack[key]--
		}
	}
}

// attribute renders only required (or fixed) attributes to keep samples valid.
func (g *gen) attribute(a *xmldom.Node, s *schemaInfo) string {
	name, ns := a.Attr("name"), ""
	decl, ds := a, s
	if ref := a.Attr("ref"); ref != "" {
		q := qn{}
		q.ns, q.local = a.QName(ref)
		if q.ns == xmldom.XMLNS {
			return ""
		}
		it := g.l.attrs[q]
		if it == nil {
			return ""
		}
		decl, ds, name, ns = it.n, it.s, q.local, q.ns
	} else if a.Attr("form") == "qualified" || (a.Attr("form") == "" && s.attrQual) {
		ns = s.tns
	}
	required := a.Attr("use") == "required"
	val := orDefault(a.Attr("fixed"), decl.Attr("fixed"))
	if val == "" && !required {
		return ""
	}
	if val == "" {
		val = orDefault(a.Attr("default"), decl.Attr("default"))
	}
	if val == "" {
		switch {
		case decl.Attr("type") != "":
			q := qn{}
			q.ns, q.local = decl.QName(decl.Attr("type"))
			val = g.typeSample(q, 0)
		case decl.First("simpleType") != nil:
			val = g.simpleSample(decl.First("simpleType"), ds, 0)
		default:
			val = "?"
		}
	}
	if p := g.pfx(ns); p != "" {
		name = p + ":" + name
	}
	return " " + name + `="` + esc(val) + `"`
}

func (g *gen) typeSample(q qn, depth int) string {
	if depth > 8 {
		return "?"
	}
	if q.ns == nsXSD {
		return builtin(q.local)
	}
	if it := g.l.stypes[q]; it != nil {
		return g.simpleSample(it.n, it.s, depth+1)
	}
	return "?"
}

func (g *gen) simpleSample(st *xmldom.Node, s *schemaInfo, depth int) string {
	if depth > 8 {
		return "?"
	}
	for _, c := range st.Children {
		switch c.Local {
		case "restriction":
			if en := c.First("enumeration"); en != nil {
				return en.Attr("value")
			}
			if b := c.Attr("base"); b != "" {
				q := qn{}
				q.ns, q.local = c.QName(b)
				return g.typeSample(q, depth+1)
			}
			if in := c.First("simpleType"); in != nil {
				return g.simpleSample(in, s, depth+1)
			}
		case "list":
			if t := c.Attr("itemType"); t != "" {
				q := qn{}
				q.ns, q.local = c.QName(t)
				return g.typeSample(q, depth+1)
			}
			if in := c.First("simpleType"); in != nil {
				return g.simpleSample(in, s, depth+1)
			}
		case "union":
			if mt := strings.Fields(c.Attr("memberTypes")); len(mt) > 0 {
				q := qn{}
				q.ns, q.local = c.QName(mt[0])
				return g.typeSample(q, depth+1)
			}
			if in := c.First("simpleType"); in != nil {
				return g.simpleSample(in, s, depth+1)
			}
		}
	}
	return "?"
}

var builtinSamples = map[string]string{
	"string": "?", "normalizedString": "?", "token": "?", "anyURI": "http://example.com", "language": "en",
	"boolean": "false", "decimal": "0.0", "float": "0.0", "double": "0.0",
	"integer": "0", "int": "0", "long": "0", "short": "0", "byte": "0",
	"nonNegativeInteger": "0", "positiveInteger": "1", "nonPositiveInteger": "0", "negativeInteger": "-1",
	"unsignedInt": "0", "unsignedLong": "0", "unsignedShort": "0", "unsignedByte": "0",
	"dateTime": "2024-01-01T00:00:00Z", "date": "2024-01-01", "time": "00:00:00Z",
	"duration": "P1D", "gYear": "2024", "gYearMonth": "2024-01", "gMonth": "--01", "gDay": "---01", "gMonthDay": "--01-01",
	"base64Binary": "AA==", "hexBinary": "00", "QName": "xs:string", "ID": "id1", "IDREF": "id1", "NCName": "name", "Name": "name",
}

func builtin(local string) string {
	if v, ok := builtinSamples[local]; ok {
		return v
	}
	return "?"
}

// sortedKeys is a small helper used by tests/debug output.
func sortedKeys(m map[string]string) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}
