package suite

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/beevik/etree"
)

var rePrefix = regexp.MustCompile(`(^|[/\[(@])[A-Za-z_][\w.-]*:([A-Za-z_*])`)

// SelectText evaluates a small XPath subset on an XML document and returns the text of the first match
// (or an attribute value for a trailing /@name). Namespace prefixes are ignored: elements match by local name.
// Supported: //a/b, /Envelope/Body/*, [n], [@attr='v'], [child='text'], text() and /@attr.
func SelectText(xmlText, expr string) (string, bool, error) {
	doc := etree.NewDocument()
	if err := doc.ReadFromString(xmlText); err != nil {
		return "", false, fmt.Errorf("response is not XML: %w", err)
	}
	return selectIn(doc, expr)
}

func selectIn(doc *etree.Document, expr string) (string, bool, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return "", false, fmt.Errorf("empty XPath")
	}
	attr := ""
	if i := strings.LastIndex(expr, "/@"); i >= 0 && !strings.Contains(expr[i:], "[") {
		attr, expr = expr[i+2:], expr[:i]
	}
	expr = strings.TrimSuffix(expr, "/text()")
	for rePrefix.MatchString(expr) {
		expr = rePrefix.ReplaceAllString(expr, "$1$2")
	}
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
