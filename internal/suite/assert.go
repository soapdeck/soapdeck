package suite

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/beevik/etree"

	"github.com/soapdeck/soapdeck/internal/query"
	"github.com/soapdeck/soapdeck/internal/soapclient"
	"github.com/soapdeck/soapdeck/internal/wsdl"
)

type Assertion struct {
	// status | notStatus | noFault | fault | soap | schema | sigValid | contains | notContains | regex | maxTime | element | xpath
	// | xquery | wsa | script (Value holds JavaScript; see docs/scripting.md)
	Type     string `json:"type"`
	Value    string `json:"value"`
	Expected string `json:"expected,omitempty"`
}

type AssertionResult struct {
	Assertion
	Pass    bool   `json:"pass"`
	Message string `json:"message"`
}

// PlainBody is the response text assertions and extractions operate on (decrypted when the response was encrypted).
func PlainBody(resp *soapclient.Response) string {
	if resp.DecryptedBody != "" {
		return resp.DecryptedBody
	}
	return resp.Body
}

func yn(b bool, y, n string) string {
	if b {
		return y
	}
	return n
}

// Target names the WSDL operation a response answers, for the schema assertion.
type Target struct {
	Source string // the project's WSDL (path, URL or XML); ${vars} are substituted
	Review bool   // the source is not approved yet (Project.SourceReview): do not load it
	OpKey  string // service/port/operation
	// Binding and Operation stand in for OpKey for imported requests not yet matched to the WSDL
	Binding, Operation string
	// Conn is how to reach a remote WSDL (nil: a direct connection with the system's trust)
	Conn *Connection
}

// Connection is the part of a connection profile that fetching a WSDL needs. ${vars} are substituted.
type Connection struct {
	TLS   soapclient.TLSConfig `json:"tls"`
	Proxy string               `json:"proxy"`
}

// Client returns a client for the connection, or nil without one.
func (c *Connection) Client(vars map[string]string) (*http.Client, error) {
	if c == nil {
		return nil, nil
	}
	r := ApplyVars(soapclient.Request{TLS: c.TLS, Proxy: c.Proxy}, vars)
	return soapclient.HTTPClient(r.TLS, r.Proxy)
}

func (t *Target) schema(ctx context.Context, vars map[string]string, fresh bool) (*wsdl.Schema, error) {
	return wsdl.LoadSchemaWith(Substitute(t.Source, vars), func() (*http.Client, error) {
		c, err := t.Conn.Client(vars)
		if c == nil || err != nil {
			return nil, err
		}
		if deadline, ok := ctx.Deadline(); ok {
			left := time.Until(deadline)
			if left <= 0 {
				return nil, context.DeadlineExceeded
			}
			c.Timeout = min(c.Timeout, left)
		}
		return c, nil
	}, fresh)
}

// ErrSourceReview stops anything but the user from loading an imported WSDL address that uses ${variables}:
// loading sends their values, which may be passwords, to that address.
var ErrSourceReview = errors.New("the WSDL address of this imported project uses variables: open SoapDeck and choose Reload WSDL on the project to review it first")

// TargetFor ties a saved request of p to its WSDL operation. The WSDL is loaded with the project's connection
// profile, as the interface does, or else with the request's.
func TargetFor(w *Workspace, p *Project, r *SavedRequest) *Target {
	t := &Target{Source: p.Source, Review: p.SourceReview, OpKey: r.OpKey}
	for _, id := range []string{r.ProfileID, p.ProfileID} {
		for i := range w.Profiles {
			if id != "" && w.Profiles[i].ID == id {
				t.Conn = &Connection{TLS: w.Profiles[i].TLS, Proxy: w.Profiles[i].Proxy}
			}
		}
	}
	if r.OpHint != nil {
		t.Binding, t.Operation = r.OpHint.Binding, r.OpHint.Operation
	}
	return t
}

// EvalAssertions checks every assertion against a response.
func EvalAssertions(as []Assertion, resp *soapclient.Response, vars map[string]string) []AssertionResult {
	return EvalAssertionsFor(as, resp, vars, nil)
}

// EvalAssertionsFor is EvalAssertions with the request's WSDL operation known, which the schema assertion needs.
func EvalAssertionsFor(as []Assertion, resp *soapclient.Response, vars map[string]string, t *Target) []AssertionResult {
	var out []AssertionResult
	body := PlainBody(resp)
	for _, a := range as {
		if a.Type == "script" { // scripts read variables through vars, so ${...} in the code is left alone
			res := AssertionResult{Assertion: a}
			res.Pass, res.Message = scriptAssertion(a.Value, resp, vars)
			out = append(out, res)
			continue
		}
		a.Value = Substitute(a.Value, vars)
		a.Expected = Substitute(a.Expected, vars)
		res := AssertionResult{Assertion: a}
		switch a.Type {
		case "status": // one code or a comma-separated list
			res.Pass = inList(resp.Status, a.Value)
			res.Message = fmt.Sprintf("HTTP status is %d", resp.Status)
		case "notStatus":
			res.Pass = !inList(resp.Status, a.Value)
			res.Message = fmt.Sprintf("HTTP status is %d", resp.Status)
		case "soap":
			res.Pass, res.Message = isSOAP(body)
		case "schema":
			res.Pass, res.Message = checkSchema(t, body, vars)
		case "noFault":
			res.Pass = resp.Fault == nil
			res.Message = yn(res.Pass, "no SOAP Fault", "SOAP Fault present: "+faultText(resp))
		case "fault":
			res.Pass = resp.Fault != nil
			res.Message = yn(res.Pass, "SOAP Fault present", "no SOAP Fault in response")
		case "sigValid":
			res.Pass = resp.Signature != nil && resp.Signature.Valid
			res.Message = yn(res.Pass, "response signature is valid", "response signature is missing or invalid")
		case "contains":
			res.Pass = strings.Contains(body, a.Value)
			res.Message = yn(res.Pass, "text found", "text not found")
		case "notContains":
			res.Pass = !strings.Contains(body, a.Value)
			res.Message = yn(res.Pass, "text absent", "text unexpectedly present")
		case "regex":
			re, err := regexp.Compile(a.Value)
			if err != nil {
				res.Message = "bad regex: " + err.Error()
			} else {
				res.Pass = re.MatchString(body)
				res.Message = yn(res.Pass, "regex matched", "regex did not match")
			}
		case "maxTime":
			ms, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64)
			if err != nil || math.IsNaN(ms) {
				res.Message = fmt.Sprintf("the time limit %q is not a number of milliseconds", a.Value)
			} else {
				res.Pass = float64(resp.DurationMs) <= ms
				res.Message = fmt.Sprintf("took %d ms", resp.DurationMs)
			}
		case "element":
			res.Pass = hasElement(body, strings.TrimSpace(a.Value))
			res.Message = yn(res.Pass, "element present", "element missing")
		case "xpath":
			res.Pass, res.Message = evalXPath(body, a.Value)
		case "xquery":
			got, err := query.Eval(body, a.Value, "xquery")
			if err != nil {
				res.Message = err.Error()
			} else {
				res.Pass = got == a.Expected || sameXML(got, a.Expected)
				res.Message = fmt.Sprintf("got %.500q, expected %.500q", got, a.Expected)
			}
		case "wsa":
			res.Pass, res.Message = checkAddressing(resp.SentBody, body, a.Value)
		default:
			res.Message = "unknown assertion type"
		}
		out = append(out, res)
	}
	return out
}

// sameXML compares two pieces of XML by their elements, attributes and text. Prefixes, declarations of namespaces that are
// not used and the white space around text make no difference.
func sameXML(a, b string) bool {
	if !strings.Contains(a, "<") || !strings.Contains(b, "<") {
		return false
	}
	x, y := etree.NewDocument(), etree.NewDocument()
	if x.ReadFromString("<r>"+a+"</r>") != nil || y.ReadFromString("<r>"+b+"</r>") != nil {
		return false
	}
	return x.Root() != nil && y.Root() != nil && sameElement(x.Root(), y.Root())
}

func sameElement(x, y *etree.Element) bool {
	if x.Tag != y.Tag || x.NamespaceURI() != y.NamespaceURI() {
		return false
	}
	attrs := func(e *etree.Element) map[string]string {
		m := map[string]string{}
		for _, a := range e.Attr {
			if a.Space != "xmlns" && (a.Space != "" || a.Key != "xmlns") {
				m[a.NamespaceURI()+" "+a.Key] = a.Value
			}
		}
		return m
	}
	if !maps.Equal(attrs(x), attrs(y)) {
		return false
	}
	// text and elements in order; comments do not count
	parts := func(e *etree.Element) (texts []string, elements []*etree.Element) {
		texts = []string{""}
		for _, c := range e.Child {
			switch c := c.(type) {
			case *etree.CharData:
				texts[len(texts)-1] += c.Data
			case *etree.Element:
				texts, elements = append(texts, ""), append(elements, c)
			}
		}
		for i := range texts {
			texts[i] = strings.TrimSpace(texts[i])
		}
		return texts, elements
	}
	tx, ex := parts(x)
	ty, ey := parts(y)
	if !slices.Equal(tx, ty) {
		return false
	}
	for i := range ex { // as many as in ey, since there is one text more than there are elements
		if !sameElement(ex[i], ey[i]) {
			return false
		}
	}
	return true
}

// hasElement looks for a start tag with this local name, or this prefix:name. Comments, CDATA and attribute values do not
// count. Where the text stops being XML (an HTML error page), the rest is searched as text.
func hasElement(body, name string) bool {
	if name == "" {
		return false
	}
	d := xml.NewDecoder(strings.NewReader(body))
	d.Strict = false
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil } // body is text already
	for {
		from := d.InputOffset()
		tok, err := d.RawToken()
		if err == io.EOF {
			return false
		}
		if err != nil {
			re, err := regexp.Compile(`<([^\s<>/:!?"'=]+:)?` + regexp.QuoteMeta(name) + `[\s>/]`)
			return err == nil && re.MatchString(body[from:])
		}
		if e, ok := tok.(xml.StartElement); ok && (e.Name.Local == name || e.Name.Space+":"+e.Name.Local == name) {
			return true
		}
	}
}

func inList(status int, list string) bool {
	for _, c := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if c == fmt.Sprint(status) {
			return true
		}
	}
	return false
}

// isSOAP reports whether the body is a SOAP 1.1 or 1.2 envelope with a Body (SoapUI's "SOAP Response").
func isSOAP(body string) (bool, string) {
	errs, err := (&wsdl.Schema{}).Envelope(body)
	if err != nil {
		return false, err.Error()
	}
	if len(errs) > 0 {
		return false, errs[0]
	}
	return true, "valid SOAP envelope"
}

// checkSchema validates the response against the output message of the request's WSDL operation.
func checkSchema(t *Target, body string, vars map[string]string) (bool, string) {
	if t == nil || t.Source == "" || (t.OpKey == "" && t.Operation == "") {
		return false, "this request is not tied to a WSDL operation, so there is no schema to check against"
	}
	if t.Review {
		return false, ErrSourceReview.Error()
	}
	sch, err := t.schema(context.Background(), vars, false)
	if err != nil {
		return false, "could not load the WSDL: " + err.Error()
	}
	var errs []string
	if t.OpKey != "" {
		errs, err = sch.ValidateOp(t.OpKey, body, false)
	} else {
		errs, err = sch.Validate(t.Binding, t.Operation, body, false)
	}
	if err != nil {
		return false, err.Error()
	}
	if len(errs) == 0 {
		return true, "response complies with the WSDL schema"
	}
	msg := strings.Join(errs[:min(3, len(errs))], "; ")
	if len(errs) > 3 {
		msg += fmt.Sprintf(" (and %d more)", len(errs)-3)
	}
	return false, msg
}

func faultText(r *soapclient.Response) string {
	if r.Fault == nil {
		return ""
	}
	return strings.TrimSpace(r.Fault.Code + " " + r.Fault.Reason)
}
