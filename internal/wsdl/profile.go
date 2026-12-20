package wsdl

import (
	"sort"
	"strings"
)

// ProfileCheck covers static WSDL constraints, not wire-level conformance.
type ProfileCheck struct {
	Rule   string `json:"rule"`
	Scope  string `json:"scope"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail"`
}

func (l *loader) basicProfile() []ProfileCheck {
	var report []ProfileCheck
	add := func(rule, scope, detail string, pass bool) {
		report = append(report, ProfileCheck{rule, scope, pass, detail})
	}
	for q, message := range l.messages {
		for _, part := range message.Elems("part") {
			add("R2306", q.local+" / "+part.Attr("name"), "Message part does not combine type and element", !(part.HasAttr("element") && part.HasAttr("type")))
		}
	}
	for q, pt := range l.portTypes {
		seen := map[string]bool{}
		for _, op := range pt.Elems("operation") {
			name := op.Attr("name")
			scope := q.local + " / " + name
			add("R2304", scope, "Operation name is unique within its port type", !seen[name])
			seen[name] = true
			for _, ch := range op.Children {
				if ch.Local == "input" || ch.Local == "output" {
					add("R2303", scope, "Operation is one-way or request-response", ch.Local == "input")
					break
				}
			}
		}
	}
	for q, b := range l.bindings {
		soap := b.First("binding")
		if soap == nil || soap.Space != nsSOAP11 {
			continue
		}
		add("R2701", q.local, "SOAP binding declares a transport", soap.HasAttr("transport"))
		add("R2702", q.local, "Transport is SOAP over HTTP", soap.Attr("transport") == "http://schemas.xmlsoap.org/soap/http")
		styles := map[string]bool{}
		for _, op := range b.Elems("operation") {
			style := soap.Attr("style")
			if x := op.First("operation"); x != nil && x.Attr("style") != "" {
				style = x.Attr("style")
			}
			if style == "" {
				style = "document"
			}
			styles[style] = true
			for _, msg := range op.Children {
				if msg.Space != nsWSDL {
					continue
				}
				for _, el := range msg.Children {
					if el.Space != nsSOAP11 {
						continue
					}
					scope := strings.Join([]string{q.local, op.Attr("name"), msg.Local, el.Local}, " / ")
					add("R2706", scope, "SOAP use is literal or omitted", !el.HasAttr("use") || el.Attr("use") == "literal")
					if el.Local == "body" && style == "document" {
						if el.HasAttr("parts") {
							add("R2201", scope, "Document body lists at most one part", len(strings.Fields(el.Attr("parts"))) <= 1)
						}
						add("R2716", scope, "Document body omits namespace attribute", !el.HasAttr("namespace"))
					}
				}
			}
		}
		add("R2705", q.local, "Binding uses one style: document or RPC", len(styles) == 1 && (styles["document"] || styles["rpc"]))
	}
	sort.SliceStable(report, func(i, j int) bool {
		a, b := report[i], report[j]
		if a.Pass != b.Pass {
			return !a.Pass
		}
		if a.Scope != b.Scope {
			return a.Scope < b.Scope
		}
		return a.Rule < b.Rule
	})
	return report
}
