package suite

import (
	"fmt"
	"slices"
	"strings"

	"github.com/beevik/etree"
	"github.com/soapdeck/soapdeck/internal/wsdl"
)

// addressingFields reads the WS-Addressing headers. RelatesTo may appear more than once: replies holds those that say
// "this is the answer to", which is also what one without a RelationshipType says.
func addressingFields(body string) (ns string, fields map[string]string, replies []string, err error) {
	doc := etree.NewDocument()
	if err := doc.ReadFromString(body); err != nil {
		return "", nil, nil, err
	}
	root := doc.Root()
	if root == nil || root.Tag != "Envelope" || (root.NamespaceURI() != wsdl.Env11 && root.NamespaceURI() != wsdl.Env12) {
		return "", nil, nil, fmt.Errorf("expected SOAP envelope")
	}
	fields = map[string]string{}
	for _, h := range root.ChildElements() {
		if h.Tag != "Header" || h.NamespaceURI() != root.NamespaceURI() {
			continue
		}
		for _, n := range h.ChildElements() {
			u := n.NamespaceURI()
			if u != "http://www.w3.org/2005/08/addressing" && u != "http://schemas.xmlsoap.org/ws/2004/08/addressing" {
				continue
			}
			if ns != "" && u != ns {
				return "", nil, nil, fmt.Errorf("mixed WS-Addressing versions")
			}
			ns = u
			if n.Tag != "Action" && n.Tag != "MessageID" && n.Tag != "RelatesTo" {
				continue
			}
			if n.Tag == "RelatesTo" {
				if kind := strings.TrimSpace(n.SelectAttrValue("RelationshipType", "reply")); strings.HasSuffix(strings.ToLower(kind), "reply") {
					replies = append(replies, strings.TrimSpace(n.Text()))
				}
				continue
			}
			if _, ok := fields[n.Tag]; ok {
				return "", nil, nil, fmt.Errorf("duplicate WS-Addressing %s", n.Tag)
			}
			fields[n.Tag] = strings.TrimSpace(n.Text())
		}
	}
	return ns, fields, replies, nil
}

func checkAddressing(sent, body, want string) (bool, string) {
	ns, resp, replies, err := addressingFields(body)
	if err != nil {
		return false, err.Error()
	}
	if resp["Action"] == "" {
		return false, "missing WS-Addressing Action in SOAP Header"
	}
	if want != "" && resp["Action"] != want {
		return false, "unexpected response action: " + resp["Action"]
	}
	if sent != "" {
		requestNS, req, _, err := addressingFields(sent)
		if err != nil {
			return false, err.Error()
		}
		if requestNS != "" && requestNS != ns {
			return false, "request and response use different WS-Addressing versions"
		}
		if id := req["MessageID"]; id != "" && !slices.Contains(replies, id) {
			return false, "RelatesTo does not match the request MessageID"
		}
	}
	return true, "WS-Addressing Action: " + resp["Action"]
}
