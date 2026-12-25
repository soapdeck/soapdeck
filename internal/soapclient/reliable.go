package soapclient

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/beevik/etree"
)

const rmNS = "http://docs.oasis-open.org/ws-rx/wsrm/200702"

// sendReliable uses a single application message and anonymous, synchronous
// acknowledgements. Never retry a business operation after an ambiguous failure.
func sendReliable(ctx context.Context, r Request) (*Response, error) {
	start := time.Now()
	if r.Action == "" && r.Security.WSAAction == "" {
		return nil, fmt.Errorf("WS-RM requires an action")
	}
	if r.Security.WSAVersion == "2004/08" || (r.Security.WSAReplyTo != "" && r.Security.WSAReplyTo != nsWSA+"/anonymous") {
		return nil, fmt.Errorf("WS-RM requires WS-Addressing 1.0 and anonymous replies")
	}
	r.Security.Reliable = false
	r.Security.Addressing = true
	no := false
	r.FollowRedirects = &no
	r.Transport.FollowRedirects = &no
	env := "http://schemas.xmlsoap.org/soap/envelope/"
	if r.SOAPVersion == "1.2" {
		env = "http://www.w3.org/2003/05/soap-envelope"
	}
	control := func(name, content string) (*etree.Element, error) {
		cr := r
		cr.Action = rmNS + "/" + name
		cr.Transport.SkipAction = false
		cr.Security.WSAAction, cr.Security.WSAMessageID, cr.Security.WSARelatesTo = "", "", ""
		cr.Attachments = nil
		cr.Packaging = ""
		cr.Headers = map[string]string{}
		for k, v := range r.Headers {
			if !strings.EqualFold(k, "SOAPAction") && !strings.EqualFold(k, "Content-Type") {
				cr.Headers[k] = v
			}
		}
		cr.Body = `<s:Envelope xmlns:s="` + env + `" xmlns:r="` + rmNS + `" xmlns:a="` + nsWSA + `"><s:Body><r:` + name + `>` + content + `</r:` + name + `></s:Body></s:Envelope>`
		reply, err := Send(ctx, cr)
		if err != nil {
			return nil, err
		}
		if reply.Fault != nil {
			return nil, fmt.Errorf("SOAP fault: %s", reply.Fault.Reason)
		}
		if reply.Status < 200 || reply.Status >= 300 {
			return nil, fmt.Errorf("HTTP %d", reply.Status)
		}
		if cr.Verify.Enabled && (reply.Signature == nil || !reply.Signature.Valid) {
			return nil, fmt.Errorf("control message signature invalid")
		}
		root, err := rmEnvelope(reply, env)
		if err != nil {
			return nil, err
		}
		result := rmChild(rmChild(root, env, "Body"), rmNS, name+"Response")
		if result == nil {
			return nil, fmt.Errorf("missing %sResponse", name)
		}
		return result, nil
	}
	if _, err := InjectHeader(r.Body, " "); err != nil { // before the server opens a sequence for it
		return nil, err
	}
	created, err := control("CreateSequence", `<r:AcksTo><a:Address>`+nsWSA+`/anonymous</a:Address></r:AcksTo>`)
	if err != nil {
		return nil, fmt.Errorf("WS-RM CreateSequence: %w", err)
	}
	id := rmID(created)
	if id == "" {
		return nil, fmt.Errorf("WS-RM CreateSequence: missing sequence identifier")
	}
	identifier := "<r:Identifier>" + xe(id) + "</r:Identifier>"
	application := r
	application.Body, err = InjectHeader(r.Body, `<r:Sequence xmlns:r="`+rmNS+`" xmlns:env="`+env+`" env:mustUnderstand="1">`+identifier+`<r:MessageNumber>1</r:MessageNumber></r:Sequence><r:AckRequested xmlns:r="`+rmNS+`">`+identifier+`</r:AckRequested>`)
	if err != nil {
		return nil, err
	}
	response, sendErr := Send(ctx, application)
	terminated, termErr := control("TerminateSequence", identifier+"<r:LastMsgNumber>1</r:LastMsgNumber>")
	if sendErr != nil {
		return nil, fmt.Errorf("WS-RM application send: %w", sendErr)
	}
	if response.Fault != nil {
		return response, nil
	}
	if termErr != nil {
		return nil, fmt.Errorf("WS-RM application sent, termination failed: %w", termErr)
	}
	if rmID(terminated) != id {
		return nil, fmt.Errorf("WS-RM termination identifier mismatch after send")
	}
	root, err := rmEnvelope(response, env)
	if err != nil || !acknowledged(root, env, id) {
		return nil, fmt.Errorf("WS-RM message sent but no matching synchronous acknowledgement; delivery uncertain")
	}
	response.DurationMs = time.Since(start).Milliseconds()
	return response, nil
}

func rmEnvelope(resp *Response, env string) (*etree.Element, error) {
	xml := resp.Body
	if resp.DecryptedBody != "" {
		xml = resp.DecryptedBody
	}
	doc := etree.NewDocument()
	if err := doc.ReadFromString(xml); err != nil {
		return nil, err
	}
	root := doc.Root()
	if root == nil || root.Tag != "Envelope" || root.NamespaceURI() != env {
		return nil, fmt.Errorf("invalid SOAP envelope")
	}
	return root, nil
}
func rmChild(parent *etree.Element, ns, tag string) *etree.Element {
	if parent != nil {
		for _, e := range parent.ChildElements() {
			if e.Tag == tag && e.NamespaceURI() == ns {
				return e
			}
		}
	}
	return nil
}
func rmID(el *etree.Element) string {
	if id := rmChild(el, rmNS, "Identifier"); id != nil {
		return strings.TrimSpace(id.Text())
	}
	return ""
}
func acknowledged(root *etree.Element, env, id string) bool {
	header := rmChild(root, env, "Header")
	if header == nil {
		return false
	}
	for _, ack := range header.ChildElements() {
		if ack.Tag != "SequenceAcknowledgement" || ack.NamespaceURI() != rmNS || rmID(ack) != id {
			continue
		}
		for _, r := range ack.ChildElements() {
			if r.Tag == "AcknowledgementRange" && r.NamespaceURI() == rmNS && r.SelectAttrValue("Lower", "") == "1" && r.SelectAttrValue("Upper", "") == "1" {
				return true
			}
		}
	}
	return false
}
