package suite

import (
	"fmt"
	"strings"

	"github.com/beevik/etree"
	"github.com/soapdeck/soapdeck/internal/wsdl"
)

func addressingFields(body string) (string, map[string]string, error) {
	doc := etree.NewDocument()
	if err := doc.ReadFromString(body); err != nil {
		return "", nil, err
	}
	root := doc.Root()
	if root == nil || root.Tag != "Envelope" || (root.NamespaceURI() != wsdl.Env11 && root.NamespaceURI() != wsdl.Env12) {
		return "", nil, fmt.Errorf("expected SOAP envelope")
	}
	ns := ""
	fields := map[string]string{}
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
				return "", nil, fmt.Errorf("mixed WS-Addressing versions")
			}
			ns = u
			if n.Tag != "Action" && n.Tag != "MessageID" && n.Tag != "RelatesTo" {
				continue
			}
			if _, ok := fields[n.Tag]; ok {
				return "", nil, fmt.Errorf("duplicate WS-Addressing %s", n.Tag)
			}
			fields[n.Tag] = strings.TrimSpace(n.Text())
		}
	}
	return ns, fields, nil
}

func checkAddressing(sent, body, want string) (bool, string) {
	ns, resp, err := addressingFields(body)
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
		requestNS, req, err := addressingFields(sent)
		if err != nil {
			return false, err.Error()
		}
		if requestNS != "" && requestNS != ns {
			return false, "request and response use different WS-Addressing versions"
		}
		if id := req["MessageID"]; id != "" && resp["RelatesTo"] != id {
			return false, "RelatesTo does not match the request MessageID"
		}
	}
	return true, "WS-Addressing Action: " + resp["Action"]
}
