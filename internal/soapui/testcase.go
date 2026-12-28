package soapui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/beevik/etree"
)

func isCall(st *etree.Element) bool {
	t := attr(st, "type")
	return t == "calltestcase" || t == "runTestCase" || t == "runtestcase"
}

func callTarget(cfg *etree.Element) string {
	if id := text(cfg, "targetTestCase"); id != "" {
		return id
	}
	return attr(cfg, "targetTestCase")
}

// caseScopes gives the properties of each test case of the suite their variables. The defaults of the values that a test case is
// called with are for the suite: as a first step of the case they would replace the values of the call.
func (im *importer) caseScopes(ts *etree.Element) (scopes []scope, defaults []any) {
	passed := map[string]map[string]bool{} // test case (id or name) -> properties in lower case
	for _, st := range ts.FindElements("testCase/testStep") {
		if cfg := kid(st, "config"); isCall(st) {
			id := callTarget(cfg)
			if passed[id] == nil {
				passed[id] = map[string]bool{}
			}
			for _, n := range propertyNames(cfg) {
				passed[id][strings.ToLower(n)] = true
			}
		}
	}
	im.callees, im.lifted = map[string]scope{}, scope{}
	for _, tc := range kids(ts, "testCase") {
		s, where := scope{}, fmt.Sprintf("test case %q", attr(tc, "name"))
		scopes = append(scopes, s)
		for _, p := range kids(kid(tc, "properties"), "property") {
			n := text(p, "name")
			if n == "" || s[strings.ToLower(n)] != "" || !passed[attr(tc, "id")][strings.ToLower(n)] && !passed[attr(tc, "name")][strings.ToLower(n)] {
				continue
			}
			im.declare(s, []string{n}, attr(tc, "name"), where, im.project, im.suite, im.lifted)
			v := s.variable(n)
			im.lifted[v] = v
			im.tcase = s
			defaults = append(defaults, map[string]any{"k": v, "v": im.expand(rawText(p, "value"), fmt.Sprintf("property %q of %s", n, where))})
		}
	}
	for i, tc := range kids(ts, "testCase") {
		im.declare(scopes[i], propertyNames(tc), "case", fmt.Sprintf("test case %q", attr(tc, "name")), im.project, im.suite, im.lifted)
		for _, key := range []string{attr(tc, "name"), attr(tc, "id")} {
			if key != "" {
				im.callees[key] = scopes[i]
			}
		}
	}
	return scopes, defaults
}

// ownerOf is the group that most of the requests belong to.
func ownerOf(reqs []caseRequest) *group {
	var owner *group
	n := map[*group]int{}
	for _, q := range reqs {
		n[q.g]++
	}
	for _, q := range reqs { // in order, so that the first one wins a tie
		if owner == nil || n[q.g] > n[owner] {
			owner = q.g
		}
	}
	return owner
}

func (im *importer) testCase(tc *etree.Element, byIface map[string]*group) map[string]any {
	c := map[string]any{"id": newID(), "name": attr(tc, "name"), "disabled": attr(tc, "disabled") == "true",
		"continueOnFail": attr(tc, "failOnError") == "false", "data": "", "steps": []any{}, "keepSession": attr(tc, "keepSession") == "true", "discardOk": attr(tc, "discardOkResults") == "true"}
	if ms, err := strconv.Atoi(attr(tc, "timeout")); err == nil && ms > 0 {
		c["timeoutMs"] = ms
	}
	im.describe(c, tc)
	for _, x := range [][3]string{{"setupScript", "setupScript", "setup"}, {"teardownScript", "tearDownScript", "teardown"}} {
		if code := rawText(tc, x[1]); strings.TrimSpace(code) != "" {
			im.warnf("test case %q has a Groovy %s script: imported as a comment; rewrite it in JavaScript (see docs/scripting.md)", attr(tc, "name"), x[2])
			c[x[0]] = groovyComment(code, "this Groovy "+x[2]+" script") + "log('TODO: port the SoapUI " + x[2] + " script');\n"
		}
	}
	for _, lt := range kids(tc, "loadTest") {
		im.warnf("load test %q of test case %q is not imported: use the request's Load test tab", attr(lt, "name"), attr(tc, "name"))
	}
	for _, st := range kids(tc, "securityTest") {
		im.warnf("security test %q of test case %q is not imported: SoapDeck has no security scans", attr(st, "name"), attr(tc, "name"))
	}

	// what the steps can read
	im.steps, im.madeVars = map[string]*stepRef{}, map[string]bool{}
	seen := []scope{im.project, im.suite, im.lifted, im.tcase}
	for _, st := range kids(tc, "testStep") {
		name := attr(st, "name")
		if im.steps[name] != nil {
			continue
		}
		r := &stepRef{kind: attr(st, "type"), vars: scope{}}
		if r.kind == "properties" {
			im.declare(r.vars, propertyNames(kid(st, "config")), name, fmt.Sprintf("test step %q in %q", name, attr(tc, "name")), seen...)
			seen = append(seen, r.vars)
		}
		im.steps[name] = r
	}
	for _, s := range seen {
		for _, v := range s {
			im.madeVars[v] = true
		}
	}

	var first, steps []any // first: the values that are there from the start
	byName := map[string]map[string]any{}
	if props := im.properties(tc, fmt.Sprintf("test case %q", attr(tc, "name")), im.tcase); len(props) > 0 {
		own := []any{}
		for _, p := range props {
			if v := p.(map[string]any)["k"].(string); im.lifted[v] == "" {
				own = append(own, p)
			}
		}
		if len(own) > 0 {
			first = append(first, map[string]any{"id": newID(), "name": "Test case properties", "type": "set", "set": own})
		}
	}
	type transfer struct {
		step map[string]any
		el   *etree.Element
	}
	var transfers []transfer
	var gone []string           // steps passed that are not in the list, since the last one that is
	next := map[string]string{} // such a step -> the id of the step after it
	keep := func(name string, step map[string]any) {
		for _, n := range gone {
			next[n] = step["id"].(string)
		}
		gone = nil
		if byName[name] == nil {
			byName[name] = step
		}
		steps = append(steps, step)
	}
	for _, st := range kids(tc, "testStep") {
		name := attr(st, "name")
		where := fmt.Sprintf("test step %q in %q", name, attr(tc, "name"))
		cfg := kid(st, "config")
		step := map[string]any{"id": newID(), "name": name, "disabled": attr(st, "disabled") == "true"}
		im.describe(step, st)
		switch {
		case attr(st, "type") == "request":
			ifName, opName := text(cfg, "interface"), text(cfg, "operation")
			grp := byIface[ifName]
			if grp == nil {
				im.warnf("%s calls interface %q, which is not in the project: skipped", where, ifName)
				gone = append(gone, name)
				continue
			}
			req := kid(cfg, "request")
			r := im.request(req, grp.ifaces[ifName], opName, grp.actions[ifName+"/"+opName], attr(tc, "name")+" › "+name)
			im.pendingReqs = append(im.pendingReqs, caseRequest{r, grp})
			if im.steps[name].req == nil {
				im.steps[name].req = r
			}
			step["type"], step["requestId"] = "request", r["id"]
			step["assertions"], step["extract"] = im.assertions(req, where), []any{}
		case attr(st, "type") == "delay":
			ms, _ := strconv.Atoi(text(cfg, "delay"))
			step["type"], step["delayMs"] = "delay", ms
		case attr(st, "type") == "properties":
			if text(cfg, "source") != "" || text(cfg, "target") != "" {
				im.warnf("%s loads or saves its properties in a file: only the values in the project were imported", where)
			}
			reads := im.reads
			step["type"], step["set"] = "set", im.properties(cfg, where, im.steps[name].vars)
			// the step only holds values, so being off makes no difference
			step["disabled"] = false
			if im.reads == reads { // SoapUI knows the values from the start, and transfers before the step change them
				first = append(first, step)
				gone = append(gone, name)
				continue
			}
		case attr(st, "type") == "goto" || attr(st, "type") == "conditionalgoto":
			branches := []any{}
			for _, cond := range kids(cfg, "condition") {
				target := text(cond, "targetStep")
				if target == "" {
					target = text(cond, "target")
				}
				xpath := text(cond, "xpath")
				if xpath == "" {
					xpath = text(cond, "expression")
				}
				if xpath == "" || target == "" {
					im.warnf("%s: incomplete conditional goto; check the target and XPath", where)
				}
				branches = append(branches, map[string]any{"mode": "xpath", "source": text(cond, "sourceStep"), "xpath": im.expand(xpath, where), "target": target})
			}
			step["type"], step["branches"] = "goto", branches
		case isCall(st):
			id := callTarget(cfg)
			step["type"], step["caseId"], step["set"] = "call", id, im.properties(cfg, where, im.callees[id])
			if returns := kid(cfg, "returnProperties"); returns != nil && len(returns.ChildElements()) > 0 {
				im.warnf("%s: called cases use local variables; return properties are not copied", where)
			}
		case attr(st, "type") == "transfer":
			step["type"], step["disabled"] = "set", false
			transfers = append(transfers, transfer{step, st})
		case attr(st, "type") == "groovy":
			// kept as a disabled JavaScript step, with the Groovy in a comment, so nothing is lost
			im.warnf("%s is a Groovy script: imported as a disabled Script step with the Groovy in a comment; rewrite it in JavaScript and enable it (see docs/scripting.md)", where)
			step["type"], step["disabled"] = "script", true
			step["script"] = groovyComment(rawText(cfg, "script"), "this Groovy step") + "fail('Not ported from Groovy yet');\n"
		case attr(st, "type") == "mockresponse":
			// SoapUI waits for one call here, at an address of its own choice. SoapDeck has another address for each run, so the
			// step is off until the message says so. The answer it gives fits the mock service.
			im.warnf("%s waits for an incoming call: imported as a Wait for callback step that is off; have the service call ${callbackUrl} and turn it on. Its response was put on the project's Mock tab", where)
			im.mockSteps = append(im.mockSteps, mockStepService(name, attr(tc, "name")+" › "+name, cfg))
			step["type"], step["disabled"] = "callback", true
			if ms, err := strconv.Atoi(text(cfg, "timeout")); err == nil && ms > 0 {
				step["timeoutMs"] = ms
			}
			checks := []any{}
			for _, a := range im.assertions(cfg, where) {
				if a.(map[string]any)["type"] == "schema" {
					im.warnf("%s: Schema Compliance is not imported, as SoapDeck does not check the schema of a callback", where)
					continue
				}
				checks = append(checks, a)
			}
			step["assertions"], step["extract"] = checks, []any{}
		default:
			if text, _ := step["description"].(string); text != "" { // a manual step is nothing but this
				addDescription(c, fmt.Sprintf("Step %q, which SoapDeck does not have: %s", name, text))
				im.warnf("%s (type %s) has no SoapDeck equivalent: skipped. What it says is in the description of the test case", where, attr(st, "type"))
			} else {
				im.warnf("%s (type %s) has no SoapDeck equivalent: skipped", where, attr(st, "type"))
			}
			gone = append(gone, name)
			continue
		}
		keep(name, step)
	}

	drop := map[string]bool{} // transfer steps with nothing left to do
	for _, t := range transfers {
		if set := im.transfers(t.el, kid(t.el, "config"), byName, attr(tc, "name")); len(set) > 0 {
			t.step["set"] = set
		} else {
			drop[t.step["id"].(string)] = true
		}
	}
	for name, r := range im.steps {
		if step := byName[name]; step != nil && step["type"] == "request" && len(r.extracts) > 0 {
			step["extract"] = r.extracts
		}
	}
	after := map[string]string{} // a dropped step -> the one to go on with
	for i, last := len(steps)-1, ""; i >= 0; i-- {
		if id := steps[i].(map[string]any)["id"].(string); drop[id] {
			after[id] = last
		} else {
			last = id
		}
	}
	all := append([]any{}, first...)
	for _, s := range steps {
		step := s.(map[string]any)
		if drop[step["id"].(string)] {
			continue
		}
		if step["type"] == "goto" {
			for _, b := range step["branches"].([]any) {
				b := b.(map[string]any)
				if ref := byName[b["source"].(string)]; ref != nil {
					b["source"] = ref["id"]
				}
				name, target := b["target"].(string), ""
				if ref := byName[name]; ref != nil {
					target = ref["id"].(string)
				} else {
					target = next[name]
				}
				if id, dropped := after[target]; dropped {
					target = id
				}
				if target != "" {
					b["target"] = target
				} else if name != "" {
					im.warnf("test step %q in %q goes to %q, which is not in the imported test case: choose another step", step["name"], attr(tc, "name"), name)
				}
			}
		}
		all = append(all, step)
	}
	c["steps"] = all
	return c
}

// groovyComment keeps SoapUI Groovy as a JavaScript block comment above the code that replaces it.
func groovyComment(code, what string) string {
	code = strings.ReplaceAll(strings.TrimSpace(code), "*/", "* /")
	return "/* Imported from SoapUI. SoapDeck does not run Groovy: rewrite " + what + " in JavaScript below.\n" +
		"   Scripting guide: docs/scripting.md\n\n" + code + "\n*/\n"
}
