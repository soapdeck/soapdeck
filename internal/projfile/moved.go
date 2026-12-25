package projfile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/soapdeck/soapdeck/internal/secrets"
	"golang.org/x/net/idna"
)

// Moved is a request that a changed project sends to another server than before, or in a less protected way.
type Moved struct {
	Request string `json:"request"`
	From    string `json:"from"` // "" = a new request
	To      string `json:"to"`
	Why     string `json:"why,omitempty"` // what else decides about it now, one reason per line
	detail  string // what exactly decides, for Agreement
}

// Agreement identifies a list of moved requests, so that agreeing to one list says nothing about another one.
func Agreement(list []Moved) string {
	h := sha256.New()
	for _, m := range list {
		b, _ := json.Marshal([]string{m.Request, m.From, m.To, m.Why, m.detail})
		h.Write(append(b, '\n'))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// checked are the keys that decide where a request goes. Go reads JSON keys in any letter case, so another spelling in
// a project file would be used by the test runner without being seen here.
var checked = []string{"headers", "requests", "suites", "cases", "steps", "id", "name", "endpoint", "profileId", "vars", "set", "k", "v",
	"extract", "var", "from", "expr", "data", "type", "script", "setupScript", "teardownScript"}

func dropSpellings(v any) {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			if slices.ContainsFunc(checked, func(c string) bool { return c != k && strings.EqualFold(c, k) }) {
				delete(t, k)
				continue
			}
			dropSpellings(e)
		}
	case []any:
		for _, e := range t {
			dropSpellings(e)
		}
	}
}

// DropSpellings removes keys of a project that differ only in letter case from those that MovedRequests looks at.
func DropSpellings(project map[string]any) {
	for k, v := range project {
		if slices.ContainsFunc(checked, func(c string) bool { return c != k && strings.EqualFold(c, k) }) {
			delete(project, k)
		} else if k == "requests" || k == "suites" {
			dropSpellings(v)
		}
	}
}

var anyVar = regexp.MustCompile(`\$\{([^}]+)\}`)

func varNames(s string) (names []string) {
	for _, m := range anyVar.FindAllStringSubmatch(s, -1) {
		names = append(names, m[1])
	}
	return names
}

// server is the part of an address that decides which computer gets the message and whether it travels encrypted, and
// the names of the variables in that part. An address it cannot take apart counts as a whole.
func server(address string) (string, []string) {
	s := strings.TrimSpace(address)
	masked := anyVar.ReplaceAllStringFunc(s, func(m string) string { return strings.Repeat("_", len(m)) })
	cut := strings.IndexAny(masked, "/?#")
	if cut < 0 {
		return s, varNames(s)
	}
	if cut > 0 && masked[cut-1] == ':' && strings.HasPrefix(masked[cut:], "//") {
		end := len(s)
		if i := strings.IndexAny(masked[cut+2:], "/?#"); i >= 0 {
			end = cut + 2 + i
		}
		names := varNames(s[:end])
		if strings.Contains(s[:end], `\`) {
			return s[:end], names
		}
		start := cut + 2
		if i := strings.LastIndex(masked[start:end], "@"); i >= 0 {
			start += i + 1
		}
		return lowerHost(s[:cut+2] + s[start:end]), names
	}
	names := varNames(s[:cut])
	if len(names) == 0 || masked[cut-1] == ':' || strings.HasPrefix(masked[cut:], "//") {
		return s, varNames(s)
	}
	return s[:cut], names
}

// destination is the server of a request, with the site it names in a Host header: a shared server passes the message on
// to that. The second value is the way to show it.
func destination(request map[string]any) (to, shown string, names []string) {
	to, names = server(str(request, "endpoint"))
	shown = readable(to)
	if to == "" {
		return
	}
	for _, h := range list(request, "headers") {
		m, _ := h.(map[string]any)
		host := lowerHost(strings.TrimSpace(str(m, "v")))
		if _, own, _ := strings.Cut(to, "://"); !strings.EqualFold(strings.TrimSpace(str(m, "k")), "Host") || host == "" || host == own {
			continue
		}
		to += "\nHost: " + host
		shown += " as " + strings.TrimPrefix(readable("http://"+host), "http://")
		names = append(names, varNames(host)...)
	}
	return
}

// lowerHost lowers the letters outside ${variables}: hosts have no letter case, names of variables do.
func lowerHost(s string) string {
	var out strings.Builder
	last := 0
	for _, m := range anyVar.FindAllStringIndex(s, -1) {
		out.WriteString(strings.ToLower(s[last:m[0]]) + s[m[0]:m[1]])
		last = m[1]
	}
	return out.String() + strings.ToLower(s[last:])
}

// readable shows a server to the user: no invisible characters, look-alike letters in their xn-- form, and a long name
// cut at the start, because its end says whose server it is.
func readable(s string) string {
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, secrets.StripText("endpoint", s))
	if scheme, host, ok := strings.Cut(s, "://"); ok && strings.IndexFunc(host, func(r rune) bool { return r > 127 }) >= 0 {
		if a, err := idna.Punycode.ToASCII(host); err == nil {
			s = scheme + "://" + a
		}
	}
	if r := []rune(s); len(r) > 120 {
		s = "…" + string(r[len(r)-120:])
	}
	return s
}

// steering collects what a project itself puts into variables: values by name, and its scripts.
type steering struct {
	values  map[string][]source
	scripts []string
}

// source is where the value of a variable comes from: text is what the user gets to read, all is everything in it.
type source struct{ text, all string }

func steeringOf(project map[string]any) steering {
	st := steering{values: map[string][]source{}}
	add := func(name, text, all string) { st.values[name] = append(st.values[name], source{text, all}) }
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			for _, k := range []string{"vars", "set"} {
				for _, e := range list(t, k) {
					if m, ok := e.(map[string]any); ok {
						v := fmt.Sprint(m["v"])
						add(str(m, "k"), "is now "+readable(v), v)
					}
				}
			}
			for _, e := range list(t, "extract") {
				if m, ok := e.(map[string]any); ok {
					add(str(m, "var"), "is now taken from a response", str(m, "from")+" "+str(m, "expr"))
				}
			}
			if data := str(t, "data"); data != "" { // a table: the first row names the variables
				head, _, _ := strings.Cut(strings.TrimLeft(data, "\ufeff\r\n"), "\n")
				for _, name := range strings.FieldsFunc(head, func(r rune) bool { return strings.ContainsRune(",;\t|\"\r", r) }) {
					add(strings.TrimSpace(name), "is now set by a data table", data)
				}
			}
			for _, k := range sortedKeys(t) {
				if s, ok := t[k].(string); ok && scripts[k] && strings.TrimSpace(s) != "" {
					st.scripts = append(st.scripts, s)
				}
				walk(t[k])
			}
		case []any:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(project["suites"])
	return st
}

var (
	plainVar  = regexp.MustCompile(`\bvars\s*\.\s*([A-Za-z_$][\w$]*)`)
	inVars    = regexp.MustCompile(`\bin\s+vars\b`)
	reachVars = regexp.MustCompile(`\bvars\b|\bglobalThis\b|\bthis\b|\beval\b|\bFunction\b|constructor|\\u|\\x`)
)

// maySet reports whether a script can change the variable: it names it, or reaches variables in a way that does not say
// which ones.
func maySet(script, name string) bool {
	return strings.Contains(script, name) || reachVars.MatchString(inVars.ReplaceAllString(plainVar.ReplaceAllString(script, ""), ""))
}

// changes lists what st puts into the named variables, or into those that their values use, and old does not: why is for
// the user to read, detail is complete.
func (st steering) changes(old steering, names []string) (why, detail []string) {
	say := func(name, text string) {
		if line := "${" + readable(name) + "} " + text; !slices.Contains(why, line) {
			why = append(why, line)
		}
	}
	seen := map[string]bool{}
	for len(names) > 0 {
		name := names[0]
		names = names[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		for _, v := range st.values[name] {
			if !slices.Contains(old.values[name], v) {
				detail = append(detail, name+"="+v.all)
				say(name, v.text)
			}
			names = append(names, varNames(v.all)...)
		}
		for _, s := range st.scripts {
			if !slices.Contains(old.scripts, s) && maySet(s, name) {
				detail = append(detail, name+" script "+s)
				say(name, "can now be changed by a script")
			}
		}
	}
	return why, detail
}

// protection describes the parts of a connection profile that decide who can read a message on its way.
func protection(pr map[string]any) string {
	var out []string
	for k, v := range pr { // keys in any letter case, the way the profile itself is read
		if p, _ := v.(string); strings.EqualFold(k, "proxy") && strings.TrimSpace(p) != "" && p != "none" {
			out = append(out, "through the proxy "+readable(secrets.StripText("proxy", p)))
		}
		tls, _ := v.(map[string]any)
		if !strings.EqualFold(k, "tls") {
			continue
		}
		for k, v := range tls {
			if s, isStr := v.(string); v == true && (strings.EqualFold(k, "insecureSkipVerify") || strings.EqualFold(k, "skipHostnameCheck")) {
				out = append(out, "without checking the server's certificate")
			} else if isStr && s != "" && (strings.EqualFold(k, "caFile") || strings.EqualFold(k, "caPem") || strings.EqualFold(k, "serverName")) {
				out = append(out, "trusting other certificates")
			}
		}
	}
	slices.Sort(out)
	return strings.Join(slices.Compact(out), ", ")
}

// MovedRequests compares a project that was changed by someone else with the user's copy, and lists the requests that go
// to a server they did not go to before. Those must not get saved passwords or variables back until the user has seen
// the servers. profiles are the connection profiles by id. project has its secrets restored already.
func MovedRequests(project, old map[string]any, profiles map[string]map[string]any) (moved []Moved) {
	profile := func(p, r map[string]any) map[string]any {
		id := str(p, "profileId")
		if own := str(r, "profileId"); own != "" {
			id = own
		}
		return profiles[id]
	}
	now, before := steeringOf(project), steeringOf(old)
	known, ways := map[string]bool{}, map[string]bool{"": true}
	counterpart := counterparts(list(old, "requests"))
	for _, r := range list(old, "requests") {
		if m, ok := r.(map[string]any); ok {
			s, _, _ := destination(m)
			known[s] = true
			ways[protection(profile(old, m))] = true
		}
	}
	for i, r := range list(project, "requests") {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		to, shown, names := destination(m)
		why, detail := now.changes(before, names)
		way := protection(profile(project, m))
		out := Moved{Request: str(m, "name"), To: shown, detail: to + "\n" + strings.Join(detail, "\n")}
		otherServer, otherWay := !known[to], !ways[way]
		if o, ok := counterpart(m, i).(map[string]any); ok {
			from, shown, _ := destination(o)
			out.From = shown
			oldWay := protection(profile(old, o))
			otherServer, otherWay = from != to, way != "" && way != oldWay
		}
		if to == "" { // nothing can be sent
			continue
		}
		if otherWay {
			why = append(why, way)
		}
		out.Why = strings.Join(why, "\n")
		if otherServer || len(why) > 0 {
			moved = append(moved, out)
		}
	}
	return moved
}
