package wsdl

import (
	"sort"
	"strings"

	"github.com/soapdeck/soapdeck/internal/xmldom"
)

const (
	nsWSOAP = "http://www.w3.org/ns/wsdl/soap"
	nsWSAM  = "http://www.w3.org/2007/05/addressing/metadata"
	nsWSAW  = "http://www.w3.org/2006/05/addressing/wsdl"
)

// addWSDL2 registers the components of a WSDL 2.0 <description> document.
func (l *loader) addWSDL2(n *xmldom.Node, loc string) {
	tns := n.Attr("targetNamespace")
	for _, c := range n.Children {
		if c.Space != nsWSDL2 {
			continue
		}
		switch c.Local {
		case "import", "include":
			if lc := c.Attr("location"); lc != "" {
				if err := l.loadDoc(resolveLoc(loc, lc), false); err != nil {
					l.warn("%v", err)
				}
			}
		case "types":
			for _, s := range c.Children {
				switch s.Local {
				case "schema":
					l.addSchema(s, loc, "")
				case "import": // <xs:import namespace=".." schemaLocation=".."/> directly under <types>
					if sl := s.Attr("schemaLocation"); sl != "" {
						l.loadSchemaDoc(resolveLoc(loc, sl), s.Attr("namespace"))
					}
				}
			}
		case "interface":
			l.ifaces[qn{tns, c.Attr("name")}] = c
		case "binding":
			l.bindings2[qn{tns, c.Attr("name")}] = c
		case "service":
			l.services2 = append(l.services2, c)
		}
	}
}

func (l *loader) buildServices2() []Service {
	var out []Service
	for _, sn := range l.services2 {
		svc := Service{Name: sn.Attr("name")}
		for _, ep := range sn.Elems("endpoint") {
			svc.Ports = append(svc.Ports, l.buildEndpoint(ep))
		}
		out = append(out, svc)
	}
	if len(out) == 0 && len(l.bindings2) > 0 {
		svc := Service{Name: "(no service element)"}
		var keys []qn
		for k := range l.bindings2 {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i].local < keys[j].local })
		for _, k := range keys {
			svc.Ports = append(svc.Ports, l.portFor2(k.local, l.bindings2[k], ""))
		}
		out = append(out, svc)
	}
	return out
}

func (l *loader) buildEndpoint(ep *xmldom.Node) Port {
	name := ep.Attr("name")
	bq := qn{}
	bq.ns, bq.local = ep.QName(ep.Attr("binding"))
	b := l.bindings2[bq]
	if b == nil {
		l.warn("endpoint %s: binding %s not found", name, bq.local)
		return Port{Name: name, Binding: bq.local, Address: ep.Attr("address"), SOAPVersion: "1.2"}
	}
	return l.portFor2(name, b, ep.Attr("address"))
}

func (l *loader) portFor2(name string, b *xmldom.Node, addr string) Port {
	p := Port{Name: name, Binding: b.Attr("name"), Address: addr, SOAPVersion: "1.2"}
	if t := b.Attr("type"); t != nsWSOAP {
		l.warn("binding %s has type %q: only the SOAP binding (%s) is supported", b.Attr("name"), t, nsWSOAP)
		return p
	}
	if v := b.AttrNS(nsWSOAP, "version"); v == "1.1" {
		p.SOAPVersion = "1.1"
	} else if v != "" && v != "1.2" {
		l.warn("binding %s: unknown SOAP version %q, assuming 1.2", b.Attr("name"), v)
	}
	iq := qn{}
	iq.ns, iq.local = b.QName(b.Attr("interface"))
	iface := l.ifaces[iq]
	if iface == nil {
		l.warn("interface %s not found for binding %s", iq.local, b.Attr("name"))
		return p
	}
	bops := map[string]*xmldom.Node{}
	for _, bo := range b.Elems("operation") {
		_, local := bo.QName(bo.Attr("ref"))
		bops[local] = bo
	}
	seen := map[string]bool{}
	for _, io := range l.ifaceOps(iface, map[*xmldom.Node]bool{}) {
		if seen[io.Attr("name")] {
			continue
		}
		seen[io.Attr("name")] = true
		if op, ok := l.buildOperation2(p.SOAPVersion, io, bops[io.Attr("name")]); ok {
			p.Operations = append(p.Operations, op)
		}
	}
	return p
}

// ifaceOps returns the operations of an interface including those it extends.
func (l *loader) ifaceOps(iface *xmldom.Node, visiting map[*xmldom.Node]bool) []*xmldom.Node {
	if visiting[iface] {
		return nil
	}
	visiting[iface] = true
	ops := append([]*xmldom.Node(nil), iface.Elems("operation")...)
	for _, e := range strings.Fields(iface.Attr("extends")) {
		q := qn{}
		q.ns, q.local = iface.QName(e)
		if parent := l.ifaces[q]; parent != nil {
			ops = append(ops, l.ifaceOps(parent, visiting)...)
		} else {
			l.warn("interface %s extends unknown interface %s", iface.Attr("name"), q.local)
		}
	}
	return ops
}

func (l *loader) buildOperation2(ver string, io, bop *xmldom.Node) (Operation, bool) {
	op := Operation{Name: io.Attr("name"), Style: "document", Use: "literal"}
	if strings.HasSuffix(io.Attr("style"), "/rpc") {
		op.Style = "rpc" // the wrapper element is declared in the schema, so the sample is built the same way
	}
	pattern := io.Attr("pattern")
	if i := strings.LastIndex(pattern, "/"); i >= 0 {
		pattern = pattern[i+1:]
	}
	if pattern == "" {
		pattern = "in-out"
	}
	switch pattern {
	case "in-out", "in-opt-out", "robust-in-only", "in-only":
		op.OneWay = pattern == "in-only" || pattern == "robust-in-only"
	default:
		l.warn("operation %s: message exchange pattern %q is service-initiated and is not shown", op.Name, pattern)
		return op, false
	}
	if d := io.First("documentation"); d != nil {
		op.Documentation = d.TrimText()
	}
	if bop != nil {
		op.Action = bop.AttrNS(nsWSOAP, "action")
	}
	in, out := io.First("input"), io.First("output")
	if op.Action == "" && in != nil { // WS-Addressing metadata on the interface
		if a := in.AttrNS(nsWSAM, "Action"); a != "" {
			op.Action = a
		} else if a := in.AttrNS(nsWSAW, "Action"); a != "" {
			op.Action = a
		}
	}
	for _, f := range append(io.Elems("infault"), io.Elems("outfault")...) {
		_, local := f.QName(f.Attr("ref"))
		op.Faults = append(op.Faults, local)
	}
	op.Request = l.renderMessage2(ver, in)
	if !op.OneWay && out != nil {
		op.Response = l.renderMessage2(ver, out)
	} else if !op.OneWay {
		op.Response = l.renderMessage2(ver, nil)
	}
	op.InputNS, op.InputName = bodyRoot(op.Request)
	return op, true
}

// renderMessage2 builds a sample envelope from an <input>/<output> component whose element attribute
// is a QName, #any, #none or #other.
func (l *loader) renderMessage2(ver string, msg *xmldom.Node) string {
	g := &gen{l: l, prefixes: map[string]string{}, stack: map[string]int{}}
	var body strings.Builder
	if msg != nil {
		el := strings.TrimSpace(msg.Attr("element"))
		switch el {
		case "", "#none":
		case "#any", "#other":
			body.WriteString("    <!-- any element -->\n")
		default:
			q := qn{}
			q.ns, q.local = msg.QName(el)
			if it := l.elements[q]; it != nil {
				sp := g.declSpec(it.n, it.s, true)
				sp.min, sp.max = 1, "1"
				g.elem(&body, sp, 2)
			} else {
				l.warn("element %s not found in any schema", q.local)
				body.WriteString("    <!--element " + esc(q.local) + " not found-->\n")
			}
		}
	}
	return g.envelope(ver, "", body.String())
}
