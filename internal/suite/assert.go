package suite

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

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
	Client             *http.Client // to fetch a remote WSDL (nil: default)
}

// ErrSourceReview stops anything but the user from loading an imported WSDL address that uses ${variables}:
// loading sends their values, which may be passwords, to that address.
var ErrSourceReview = errors.New("the WSDL address of this imported project uses variables: open SoapDeck and choose Reload WSDL on the project to review it first")

// TargetFor ties a saved request of p to its WSDL operation.
func TargetFor(p *Project, r *SavedRequest) *Target {
	t := &Target{Source: p.Source, Review: p.SourceReview, OpKey: r.OpKey}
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
			var ms int64
			fmt.Sscan(a.Value, &ms)
			res.Pass = resp.DurationMs <= ms
			res.Message = fmt.Sprintf("took %d ms", resp.DurationMs)
		case "element":
			res.Pass = regexp.MustCompile(`<(\w+:)?` + regexp.QuoteMeta(a.Value) + `[\s>/]`).MatchString(body)
			res.Message = yn(res.Pass, "element present", "element missing")
		case "xpath":
			res.Pass, res.Message = evalXPath(body, a.Value)
		case "xquery":
			got, err := query.Eval(body, a.Value, "xquery")
			if err != nil {
				res.Message = err.Error()
			} else {
				res.Pass = got == a.Expected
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
	sch, err := wsdl.LoadSchema(Substitute(t.Source, vars), t.Client, false)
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

// evalXPath understands "path" (exists), "path = value" and "path != value".
func evalXPath(body, v string) (bool, string) {
	op, i := "", -1
	if j := strings.Index(v, "!="); j >= 0 {
		op, i = "!=", j
	} else if j := strings.Index(v, "="); j >= 0 {
		op, i = "=", j
	}
	path, want := v, ""
	if i >= 0 {
		path, want = strings.TrimSpace(v[:i]), strings.Trim(strings.TrimSpace(v[i+len(op):]), `"'`)
	}
	got, found, err := SelectText(body, path)
	switch {
	case err != nil:
		return false, err.Error()
	case !found:
		return op == "!=", "no node matches " + path
	case op == "":
		return true, "node exists"
	case op == "=":
		return got == want, fmt.Sprintf("value is %q", got)
	default:
		return got != want, fmt.Sprintf("value is %q", got)
	}
}
