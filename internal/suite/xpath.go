package suite

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/beevik/etree"

	"github.com/soapdeck/soapdeck/internal/query"
)

// Checks and extractions use two XPath engines. Plain paths (names, positions and simple conditions) go through etree,
// which is quick enough for load tests. It finds nothing, without an error, in anything it does not understand, so all
// other expressions go to the XPath 3.1 engine that scripts use. In both, names match in every namespace, with or
// without a prefix.

const (
	xName   = `[\p{L}_][\p{L}\p{N}_.\-]*`
	xString = `(?:'[^']*'|"[^"]*")`
	xStep   = `(?:` + xName + `|\*|\.\.?)(?:\[(?:-?\d+|@` + xName + `(?:=` + xString + `)?|(?:` + xName + `|(?:text|name|local-name|namespace-prefix|namespace-uri)\(\))(?:=` + xString + `)?)\])*`
)

var (
	rePlainPath = regexp.MustCompile(`^(?:\.?//?)?` + xStep + `(?://?` + xStep + `)*(?:/@` + xName + `|/text\(\))?$`)
	reXToken    = regexp.MustCompile(xString + `|(?:` + xName + `|\*):(?:` + xName + `|\*)|` + xName + `|\s+|::|:=|!=|<=|>=|=>|<<|>>|//|.`)
	reXName     = regexp.MustCompile(`^(?:(` + xName + `|\*):)?(` + xName + `|\*)$`)
	reXDeclare  = regexp.MustCompile(`^(?:\s*declare\s+(?:namespace\s+` + xName + `\s*=|default\s+element\s+namespace)\s*` + xString + `\s*;)+`)
	reXWhole    = regexp.MustCompile(`^\s*(?:(?:some|every|for|let)\s+\$|if\s*\()`)
	// functions that ask for the namespace or prefix of a name need the document as it is
	reXNamespace = regexp.MustCompile(`(?:^|[^\w-])(?:namespace-uri|name|node-name|namespace-uri-for-prefix|in-scope-prefixes|resolve-QName)\s*\(`)
	reXError     = regexp.MustCompile(`([A-Z]{4}\d{4}): ([^\n]+?)\.?(?: at [^\n]*)?(?:\n|$)`)
	reXBarePath  = regexp.MustCompile(`^` + xName + `\s*[/\[]`)
	reXString    = regexp.MustCompile(xString)
	reNumber     = regexp.MustCompile(`^-?\d+(?:\.\d+)?$`)
)

// SelectText evaluates an XPath expression on an XML document and returns the text of the first match.
func SelectText(xmlText, expr string) (string, bool, error) {
	expr = cleanXPath(expr)
	if expr == "" {
		return "", false, errors.New("empty XPath")
	}
	if p := anyNamespace(expr, false); rePlainPath.MatchString(p) {
		return selectPlain(xmlText, p)
	}
	r, err := evalExpr(xmlText, expr)
	return r.text, r.found, err
}

// cleanXPath removes the namespace declarations SoapUI puts in front of an expression: names match in every namespace.
func cleanXPath(expr string) string {
	return strings.TrimSpace(reXDeclare.ReplaceAllString(expr, ""))
}

func isPlainPath(expr string) bool { return rePlainPath.MatchString(anyNamespace(expr, false)) }

func readXML(xmlText string) (*etree.Document, error) {
	doc := etree.NewDocument()
	if err := doc.ReadFromString(xmlText); err != nil {
		return nil, fmt.Errorf("response is not XML: %w", err)
	}
	return doc, nil
}

// selectPlain finds the first match of a plain path without prefixes.
func selectPlain(xmlText, expr string) (string, bool, error) {
	doc, err := readXML(xmlText)
	if err != nil {
		return "", false, err
	}
	attr := ""
	if i := strings.LastIndex(expr, "/@"); i >= 0 && !strings.Contains(expr[i:], "[") {
		attr, expr = expr[i+2:], expr[:i]
	}
	expr = strings.TrimSuffix(expr, "/text()")
	if !strings.HasPrefix(expr, "/") && !strings.HasPrefix(expr, ".") {
		expr = "//" + expr
	}
	path, err := etree.CompilePath(expr)
	if err != nil {
		return "", false, fmt.Errorf("unsupported XPath %q: %v", expr, err)
	}
	el := doc.FindElementPath(path)
	if el == nil {
		return "", false, nil
	}
	if attr != "" {
		for _, a := range el.Attr {
			if a.Key == attr {
				return a.Value, true, nil
			}
		}
		return "", false, nil
	}
	return strings.TrimSpace(el.Text()), true, nil
}

// anyNamespace rewrites the names in an expression so that they match in every namespace: "o:item" becomes "item", for a
// document without namespaces, or "*:item" for one that has them. Function and type names stay as they are.
func anyNamespace(expr string, hasNamespaces bool) string {
	if !hasNamespaces && !strings.Contains(expr, ":") {
		return expr
	}
	toks := reXToken.FindAllString(expr, -1)
	word := func(i, step int) string { // the token before or after i that is not a space
		for i += step; i >= 0 && i < len(toks); i += step {
			if strings.TrimSpace(toks[i]) != "" {
				return toks[i]
			}
		}
		return ""
	}
	out := make([]string, len(toks))
	for i, t := range toks {
		out[i] = t
		m := reXName.FindStringSubmatch(t)
		if m == nil || word(i, 1) == "(" {
			continue
		}
		before := word(i, -1)
		switch prefix, name := m[1], m[2]; {
		case name == "*":
			out[i] = name
		case prefix == "xs" && (before == "as" || before == "of"): // cast as xs:decimal
		case prefix != "" && !hasNamespaces:
			out[i] = name
		case prefix != "" || hasNamespaces && strings.Contains("/ // [", before) && before != "" && word(i, 1) != "::":
			out[i] = "*:" + name
		}
	}
	return strings.Join(out, "")
}

type exprResult struct {
	found bool   // it selected or returned something
	truth bool   // what XPath makes of it as a condition
	text  string // the first item as text
}

// evalExpr runs an expression in the XPath 3.1 engine.
func evalExpr(xmlText, expr string) (r exprResult, err error) {
	doc, err := readXML(xmlText)
	if err != nil {
		return r, err
	}
	if reXNamespace.MatchString(expr) {
		expr = anyNamespace(expr, true)
	} else {
		dropNamespaces(&doc.Element)
		if xmlText, err = doc.WriteToString(); err != nil {
			return r, err
		}
		expr = anyNamespace(expr, false)
	}
	if reXBarePath.MatchString(expr) {
		expr = "//" + expr
	}
	out, err := query.Eval(xmlText, `let $result := (`+expr+`) return if (empty($result)) then '' else concat(`+
		`if (not(head($result) instance of node()) and count($result) > 1 or boolean($result)) then 'true ' else 'false ', string(head($result)))`, "xpath")
	if err != nil {
		if m := reXError.FindStringSubmatch(err.Error()); m != nil {
			err = fmt.Errorf("XPath error %s: %s", m[1], m[2])
		}
		return r, err
	}
	truth, text, found := strings.Cut(out, " ")
	return exprResult{found: found, truth: truth == "true", text: strings.TrimSpace(text)}, nil
}

func dropNamespaces(e *etree.Element) {
	e.Space = ""
	seen := map[string]bool{}
	for _, a := range e.Attr {
		if a.Space == "" {
			seen[a.Key] = true
		}
	}
	attrs := e.Attr[:0]
	for _, a := range e.Attr {
		if a.Space == "xmlns" || a.Space == "" && a.Key == "xmlns" || a.Space != "" && seen[a.Key] {
			continue
		}
		a.Space, seen[a.Key] = "", true
		attrs = append(attrs, a)
	}
	e.Attr = attrs
	for _, c := range e.ChildElements() {
		dropNamespaces(c)
	}
}

// IsCondition reports whether an XPath expression compares or combines values, so that its result is true or false.
func IsCondition(expr string) bool {
	_, op, _ := splitCondition(expr)
	return op != "" && op != "," || reXWhole.MatchString(expr)
}

// splitCondition cuts "left op right" at the first comparison, "and", "or" or comma outside of brackets and quotes. op
// is empty when there is none.
func splitCondition(v string) (left, op, right string) {
	if reXWhole.MatchString(v) {
		return v, "", ""
	}
	depth, pos := 0, 0
	value := false // the last token ended a value: a name or "*" after one is an operator, everywhere else it is a name
	for _, t := range reXToken.FindAllString(v, -1) {
		switch {
		case t == "[" || t == "(":
			depth++
		case t == "]" || t == ")":
			depth--
		case depth > 0:
		case t == "=" || t == "!=" || t == "<" || t == "<=" || t == ">" || t == ">=" || t == "," || value && (t == "and" || t == "or"):
			return strings.TrimSpace(v[:pos]), t, strings.TrimSpace(v[pos+len(t):])
		}
		switch {
		case strings.TrimSpace(t) == "":
		case reXName.MatchString(t):
			value = !value
		default:
			value = strings.ContainsAny(t[:1], `])'".0123456789`)
		}
		pos += len(t)
	}
	return v, "", ""
}

// isExpression reports whether the right side of a comparison may be XPath. Words and numbers are text.
func isExpression(v string) bool {
	return strings.ContainsAny(reXString.ReplaceAllString(v, ""), "/([@$<>=|")
}

// evalXPath checks a response against an XPath assertion. It passes when
//   - a path finds something:             //item[@id='5']
//   - its first match is or is not a text: //status = ready, //status != 'failed'
//   - a condition is true:                count(//item) > 2, //a = 'x' and not(//error)
func evalXPath(body, v string) (bool, string) {
	v = cleanXPath(v)
	left, op, right := splitCondition(v)
	if op != "=" && op != "!=" {
		return evalCondition(body, v, left, op)
	}
	got, found, err := SelectText(body, left)
	if err != nil {
		return false, err.Error()
	}
	text := strings.Trim(right, `"'`)
	if op == "=" && found && got == text {
		return true, fmt.Sprintf("value is %q", got)
	}
	// The right side can also be another path, a function, or the rest of a longer condition. A URL is not: it is an
	// error as XPath, or selects nothing.
	if isExpression(right) || !isPlainPath(left) && reNumber.MatchString(right) {
		if r, err := evalExpr(body, right); err == nil && (r.found || strings.HasPrefix(right, "//")) {
			return evalCondition(body, v, left, op)
		}
	}
	if !found {
		return false, "no node matches " + left
	}
	return op == "!=" && got != text, fmt.Sprintf("value is %q", got)
}

func evalCondition(body, v, left, op string) (bool, string) {
	if v == "" {
		return false, "empty XPath"
	}
	if isPlainPath(v) {
		_, found, err := SelectText(body, v)
		if err != nil {
			return false, err.Error()
		}
		return found, yn(found, "node exists", "no node matches "+v)
	}
	r, err := evalExpr(body, v)
	switch {
	case err != nil:
		return false, err.Error()
	case !r.found:
		return false, "no node matches " + v
	case op == "":
		return r.truth, fmt.Sprintf("value is %.500q", r.text)
	case r.truth:
		return true, "the condition is true"
	}
	msg := "the condition is false"
	if got, found, err := SelectText(body, left); err == nil {
		msg += ": " + yn(found, fmt.Sprintf("%s is %.500q", left, got), "no node matches "+left)
	}
	return false, msg
}
