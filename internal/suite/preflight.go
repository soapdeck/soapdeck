package suite

import (
	"context"
	"fmt"
	"strings"

	"github.com/beevik/etree"
	"github.com/soapdeck/soapdeck/internal/soapclient"
	"github.com/soapdeck/soapdeck/internal/wsdl"
)

// ValidateRequest checks the resolved plaintext message before security and packaging.
func ValidateRequest(ctx context.Context, r soapclient.Request, target *Target, vars map[string]string, fresh bool) error {
	body := r.Body
	if r.Packaging != "" {
		var err error
		body, err = soapclient.ExpandAttachments(body, r.Packaging, r.Attachments)
		if err != nil {
			return err
		}
	}
	doc := etree.NewDocument()
	if err := doc.ReadFromString(body); err != nil {
		return err
	}
	root := doc.Root()
	if root == nil || root.Tag != "Envelope" {
		return fmt.Errorf("expected SOAP Envelope")
	}
	ns := wsdl.Env11
	if r.SOAPVersion == "1.2" {
		ns = wsdl.Env12
	}
	if root.NamespaceURI() != ns {
		return fmt.Errorf("envelope namespace does not match the selected SOAP version")
	}
	var issues []string
	var err error
	if target == nil || target.Source == "" || target.OpKey == "" && target.Operation == "" {
		issues, err = (&wsdl.Schema{}).Envelope(body)
	} else if target.Review {
		return ErrSourceReview
	} else {
		t := *target
		if t.Conn == nil {
			t.Conn = &Connection{TLS: r.TLS, Proxy: r.Proxy}
		}
		schema, e := t.schema(ctx, vars, fresh)
		if e != nil {
			return e
		}
		if target.OpKey != "" {
			issues, err = schema.ValidateOp(target.OpKey, body, true)
		} else {
			issues, err = schema.Validate(target.Binding, target.Operation, body, true)
		}
	}
	if err != nil {
		return err
	}
	if len(issues) > 0 {
		return fmt.Errorf("request validation: %s", strings.Join(issues, "\n"))
	}
	return ctx.Err()
}
