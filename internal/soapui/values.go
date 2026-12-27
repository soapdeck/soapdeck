package soapui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/beevik/etree"
)

// In SoapUI, properties live in the project, suite, test case or step, and each reference names the place. SoapDeck has
// one set of variables per test case, so a property gets a variable of its own name, or one with the place in front
// when that name is taken by a property that can be read from the same place.

// scope maps the properties of one place, in lower case as SoapUI ignores it, to their variables.
type scope map[string]string

// variable is the variable of a property. One that is not in the project file may be set by a script.
func (s scope) variable(property string) string {
	if v := s[strings.ToLower(property)]; v != "" {
		return v
	}
	return property
}

func propertyNames(e *etree.Element) []string {
	var out []string
	for _, p := range kids(kid(e, "properties"), "property") {
		if n := text(p, "name"); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// declare gives the properties variables; seen are the places that can be read from the same place.
func (im *importer) declare(s scope, properties []string, prefix, where string, seen ...scope) {
	taken := map[string]bool{}
	for _, o := range append(seen, s) {
		for _, v := range o {
			taken[v] = true
		}
	}
	for _, n := range properties {
		if s[strings.ToLower(n)] != "" {
			continue
		}
		v := n
		if taken[v] {
			v = prefix + "_" + n
			for i := 2; taken[v]; i++ {
				v = fmt.Sprintf("%s_%s_%d", prefix, n, i)
			}
			im.warnf("property %q of %s has the name of another property: its variable is ${%s}", n, where, v)
		}
		s[strings.ToLower(n)], taken[v] = v, true
	}
}

// stepRef is a test step as other steps refer to it.
type stepRef struct {
	kind     string
	vars     scope             // of a Properties step
	req      map[string]any    // the request of a request step
	extracts []any             // what other steps read from its response
	byExpr   map[string]string // expression -> variable
}

// extract makes the step keep a value of its response, and gives the variable.
func (r *stepRef) extract(from, expr, name string) {
	r.extracts = append(r.extracts, map[string]any{"var": name, "from": from, "expr": expr})
}

const wholeBody = `(?s)^.*$`

// read is extract for a value that has no variable yet.
func (im *importer) read(step string, r *stepRef, expr string) string {
	from := "xpath"
	if expr = cleanXPath(expr); expr == "" {
		from, expr = "regex", wholeBody
	}
	if v := r.byExpr[expr]; v != "" {
		return v
	}
	last := "response"
	if from == "xpath" {
		last = "value"
		if names := reLastName.FindAllString(reCall.ReplaceAllString(expr, ""), -1); len(names) > 0 {
			last = names[len(names)-1]
		}
	}
	base := strings.Trim(reNotWord.ReplaceAllString(step, "_"), "_") + "_" + last
	v := base
	for i := 2; im.madeVars[v]; i++ {
		v = fmt.Sprintf("%s_%d", base, i)
	}
	im.madeVars[v] = true
	if r.byExpr == nil {
		r.byExpr = map[string]string{}
	}
	r.byExpr[expr] = v
	r.extract(from, expr, v)
	return v
}

var (
	reOuter    = regexp.MustCompile(`\$\{#(Global|Env|System)#([^}]+)\}`)
	reGroovy   = regexp.MustCompile(`\$\{=[^}]*\}`)
	reRef      = regexp.MustCompile(`\$\{(#?)([^#}=$][^#}]*)#([^#}]+)(?:#([^}]*))?\}`)
	reCall     = regexp.MustCompile(`[\w-]+\(|'[^']*'|"[^"]*"`)
	reLastName = regexp.MustCompile(`[A-Za-z_][\w-]*`)
	reNotWord  = regexp.MustCompile(`[^\pL\pN-]+`)
)

var outer = map[string]string{
	"Global": "SoapUI's global properties", "Env": "the environment variables of the computer", "System": "Java's system properties",
}

// groovyValues are the expressions people put in messages that SoapDeck has a value for.
var groovyValues = []struct {
	re    *regexp.Regexp
	value string
}{
	{regexp.MustCompile(`^\$\{=(?:uuid|now|date|epoch|random)\}$`), ""},
	{regexp.MustCompile(`^\$\{=\s*(?:java\.util\.)?UUID\.randomUUID\(\)(?:\.toString\(\))?\s*\}$`), "${=uuid}"},
	{regexp.MustCompile(`^\$\{=\s*(?:javax\.xml\.datatype\.)?DatatypeFactory\.newInstance\(\)\.newXMLGregorianCalendar\(\s*(?:new\s+)?(?:java\.util\.)?GregorianCalendar(?:\.getInstance)?\(\)\s*\)(?:\.to\w+\(\))?\s*\}$`), "${=now}"},
	{regexp.MustCompile(`^\$\{=\s*new\s+(?:java\.util\.)?Date\(\)\.format\(\s*["']yyyy-MM-dd["']\s*\)\s*\}$`), "${=date}"},
	{regexp.MustCompile(`^\$\{=\s*new\s+(?:java\.util\.)?Date\(\)\.format\(\s*"yyyy-MM-dd'T'HH:mm:ss(?:\.S+)?(?:'Z'|X+)"\s*\)\s*\}$`), "${=now}"},
}

func groovyValue(expr string) (string, bool) {
	for _, g := range groovyValues {
		if g.re.MatchString(expr) {
			if g.value == "" {
				return expr, true
			}
			return g.value, true
		}
	}
	return expr, false
}

// hasGroovy reports whether text still has an expression that SoapDeck cannot work out.
func hasGroovy(s string) bool {
	for _, m := range reGroovy.FindAllString(s, -1) {
		if _, ok := groovyValue(m); !ok {
			return true
		}
	}
	return false
}

// expand rewrites SoapUI property expansions: ${#Project#name} and the other places become ${name}, and a value of another
// step's response is extracted there. Values that SoapUI takes from outside the project are not in the file, so the
// warning says which to add.
func (im *importer) expand(s, where string) string {
	if !strings.Contains(s, "${") {
		return s
	}
	s = reOuter.ReplaceAllStringFunc(s, func(m string) string {
		x := reOuter.FindStringSubmatch(m)
		name := x[2]
		if im.names[name] { // the project has its own value under this name
			name = strings.ToLower(x[1]) + "_" + name
		}
		im.warnf("%s in %s comes from %s, which are not in the project file: add the variable ${%s} to an environment", m, where, outer[x[1]], name)
		return "${" + name + "}"
	})
	s = reGroovy.ReplaceAllStringFunc(s, func(m string) string {
		v, ok := groovyValue(m)
		if !ok {
			im.warnf("%s uses a Groovy expression ${=…}, which SoapDeck cannot run: left as text", where)
		}
		return v
	})
	return reRef.ReplaceAllStringFunc(s, func(m string) string {
		x := reRef.FindStringSubmatch(m)
		if v, ok := im.lookup(x[1] == "#", x[2], x[3], x[4]); ok {
			if r := im.steps[x[2]]; x[1] == "" && r != nil && r.kind == "groovy" {
				im.warnf("%s reads the result of the Groovy step %q: set vars[%q] in its JavaScript", where, x[2], v)
			}
			return "${" + v + "}"
		}
		if x[1] == "#" {
			im.warnf("%s reads %s, which SoapDeck does not have: left as text", where, m)
		} else {
			im.warnf("%s reads another step's value (${Step#Property}): use a property transfer or an extraction instead", where)
		}
		return m
	})
}

// lookup finds the variable for a property of a place (#Project#name) or of a step (Step#name), with a path into it.
func (im *importer) lookup(isPlace bool, place, property, path string) (string, bool) {
	if isPlace {
		s := im.place(place)
		if s == nil || path != "" {
			return "", false
		}
		return s.variable(property), true
	}
	r := im.steps[place]
	switch {
	case r == nil:
	case r.kind == "properties" && path == "":
		return r.vars.variable(property), true
	case r.kind == "request" && isResponse(property):
		im.reads++
		return im.read(place, r, path), true
	case r.kind == "groovy" && property == "result" && path == "":
		return strings.Trim(reNotWord.ReplaceAllString(place, "_"), "_") + "_result", true
	}
	return "", false
}

func isResponse(property string) bool { return property == "Response" || property == "ResponseAsXml" }

// place is the scope of a place that SoapUI writes as #Name#.
func (im *importer) place(name string) scope {
	switch name {
	case "Project":
		return im.project
	case "TestSuite":
		return im.suite
	case "TestCase":
		return im.tcase
	case "MockService", "MockResponse":
		return scope{}
	}
	return nil
}

// transfers imports a Property Transfer step. A value from a response becomes an extraction on that request step; the rest
// is a Set step in its place, which is nil when nothing is left for it.
func (im *importer) transfers(st, cfg *etree.Element, byName map[string]map[string]any, where string) []any {
	set := []any{}
	for _, t := range kids(cfg, "transfers") {
		name := text(t, "name")
		if name == "" {
			name = attr(t, "name")
		}
		if attr(st, "disabled") == "true" || attr(t, "disabled") == "true" {
			im.warnf("%s: transfer %q is off in SoapUI, so it was not imported (step %q)", where, name, attr(st, "name"))
			continue
		}
		from, what, path := text(t, "sourceStep"), text(t, "sourceType"), cleanXPath(text(t, "sourcePath"))
		to, target, targetPath := text(t, "targetStep"), text(t, "targetType"), text(t, "targetPath")
		src, dest := im.steps[from], im.steps[to]
		response := src != nil && src.kind == "request" && isResponse(what)
		if target == "" || !response && (path != "" || src != nil && src.kind != "properties" || src == nil && im.place(strings.Trim(from, "#")) == nil) {
			im.warnf("%s: transfer %q could not be imported (only a property, or XPath on a request's response, is supported)", where, name)
			continue
		}
		if attr(t, "transferToAll") == "true" {
			im.warnf("%s: transfer %q writes to every match in SoapUI, and to the first one here", where, name)
		}

		if dest != nil && dest.kind == "request" && target == "Request" && targetPath != "" {
			if !response || path == "" || byName[to] == nil {
				im.warnf("%s: transfer %q into a part of a request needs XPath on a request's response: not imported", where, name)
				continue
			}
			key := "transfer_" + newID()
			src.extract("xml", path, key)
			list, _ := byName[to]["insert"].([]any)
			byName[to]["insert"] = append(list, map[string]any{"var": key, "path": targetPath})
			im.warnf("%s: check XML transfer %q; both paths must select a single element", where, name)
			continue
		}

		var variable string // the one to write
		switch {
		case dest != nil && dest.kind == "properties":
			variable = dest.vars.variable(target)
		case dest != nil && dest.kind == "request" && dest.req != nil:
			variable = strings.Trim(reNotWord.ReplaceAllString(to, "_"), "_") + "_" + strings.ToLower(target)
			if !setField(dest.req, target, "${"+variable+"}") {
				im.warnf("%s: transfer %q writes %s of the request %q, which SoapDeck cannot do: not imported", where, name, target, to)
				continue
			}
		case dest != nil:
			im.warnf("%s: transfer %q writes to the step %q, which SoapDeck cannot do: not imported", where, name, to)
			continue
		default:
			place := strings.Trim(to, "#")
			variable = im.place(place).variable(target)
			if place == "TestSuite" || place == "Project" {
				im.warnf("%s: transfer %q writes to a property of the %s, which other test cases read in SoapUI: in SoapDeck, the value lasts for this test case", where, name, map[string]string{"TestSuite": "suite", "Project": "project"}[place])
			}
		}
		if targetPath != "" {
			im.warnf("%s: transfer %q writes into the XML of a property: the whole property gets the value", where, name)
		}
		if response {
			if attr(t, "transferTextContent") == "false" && path != "" && !reTextPath.MatchString(path) {
				im.warnf("%s: transfer %q copies the text of what it finds; choose XML subtree in the extraction if you need the element", where, name)
			}
			if path == "" {
				src.extract("regex", wholeBody, variable)
			} else {
				src.extract("xpath", path, variable)
			}
			continue
		}
		s := im.place(strings.Trim(from, "#"))
		if src != nil {
			s = src.vars
		}
		set = append(set, map[string]any{"k": variable, "v": "${" + s.variable(what) + "}"})
	}
	return set
}

var reTextPath = regexp.MustCompile(`(?:text\(\)|@[\w:.*-]+|\))\s*$`)

// setField puts a value in a request, for a transfer to one of the properties that SoapUI gives it.
func setField(r map[string]any, field, value string) bool {
	switch field {
	case "Endpoint":
		r["endpoint"] = value
	case "Request":
		r["body"] = value
	case "Username", "Password":
		key := strings.ToLower(field)
		if sec := r["security"].(map[string]any); sec["usernameToken"] == true {
			sec[key] = value
		} else if a := r["auth"].(map[string]any); a["type"] != "none" {
			a[key] = value
		} else {
			return false
		}
	default:
		return false
	}
	return true
}

var (
	reFragment = regexp.MustCompile(`(?s)^\s*<xml-fragment(?:\s[^>]*)?>(.*)</xml-fragment>\s*$`)
	reFlags    = regexp.MustCompile(`^\(\?([a-z]+)\)`)
)

// notContains is SoapUI's "Not Contains" with one of its options, as a script. A regular expression has to match the whole
// response there.
func notContains(token string, regex, ignoreCase bool) string {
	js := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	if !regex {
		return "assert(!response.body.toLowerCase().includes(" + js(strings.ToLower(token)) + "), 'text unexpectedly present');\n"
	}
	flags := ""
	if m := reFlags.FindStringSubmatch(token); m != nil {
		token = token[len(m[0]):]
		for _, f := range m[1] {
			if strings.ContainsRune("ims", f) {
				flags += string(f)
			}
		}
	}
	if ignoreCase && !strings.Contains(flags, "i") {
		flags += "i"
	}
	return "assert(!new RegExp(" + js("^(?:"+token+")$") + ", " + js(flags) + ").test(response.body), 'text unexpectedly present');\n"
}
