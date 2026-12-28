package soapui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/beevik/etree"

	"github.com/soapdeck/soapdeck/internal/wsdl"
)

// portsByBinding loads the group's cached WSDL (from the manifest's files) and maps binding names to the
// service/port keys SoapDeck uses. Nil when the WSDL is not cached (it is fetched later, in the UI).
func portsByBinding(g *group) map[string][]string {
	src, _ := g.m.Project["source"].(string)
	if len(g.m.Files) == 0 || !strings.HasPrefix(src, "wsdl/") {
		return nil
	}
	dir, err := os.MkdirTemp("", "soapdeck-import-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	for name, content := range g.m.Files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if os.MkdirAll(filepath.Dir(p), 0o755) != nil || os.WriteFile(p, []byte(content), 0o644) != nil {
			return nil
		}
	}
	d, err := wsdl.Load(filepath.Join(dir, filepath.FromSlash(src)), nil)
	if err != nil {
		return nil
	}
	out := map[string][]string{}
	for _, s := range d.Services {
		for _, p := range s.Ports {
			out[p.Binding] = append(out[p.Binding], s.Name+"/"+p.Name)
		}
	}
	return out
}

// resolveOps gives every request of the group its exact operation key, so it works before the WSDL is opened
// in the UI (the CLI, MCP and schema assertion need it).
func resolveOps(g *group, ports map[string][]string) {
	if ports == nil {
		return
	}
	for _, r := range g.m.Project["requests"].([]any) {
		rm := r.(map[string]any)
		h, _ := rm["opHint"].(map[string]any)
		if h == nil {
			continue
		}
		if keys := ports[h["binding"].(string)]; len(keys) > 0 {
			rm["opKey"] = keys[0] + "/" + h["operation"].(string)
			delete(rm, "opHint")
		}
	}
}

// mockServices converts a SoapUI mock service. SoapDeck's imitate one port of a WSDL, so one that mixes them becomes several.
func (im *importer) mockServices(ms *etree.Element, byIface map[string]*group, ports map[*group]map[string][]string) {
	type part struct {
		g   *group
		key string // service/port
		ops []*etree.Element
	}
	var parts []*part
	name := attr(ms, "name")
	uncached, found := false, false
	for _, mo := range kids(ms, "mockOperation") {
		iface, op := attr(mo, "interface"), attr(mo, "operation")
		g := byIface[iface]
		if g == nil {
			im.warnf("mock service %q: operation %s belongs to %q, which is not an imported interface: skipped", name, op, iface)
			continue
		}
		found = true
		keys := ports[g][iface]
		if ports[g] == nil {
			uncached = true
			continue
		} else if len(keys) == 0 {
			im.warnf("mock service %q: operation %s of %s not found in the WSDL: skipped", name, op, iface)
			continue
		}
		var p *part
		for _, x := range parts {
			if x.g == g && x.key == keys[0] {
				p = x
			}
		}
		if p == nil {
			p = &part{g: g, key: keys[0]}
			parts = append(parts, p)
		}
		p.ops = append(p.ops, mo)
	}
	if !found {
		im.warnf("mock service %q has no operation of an imported interface: skipped", name)
	} else if uncached {
		im.warnf("mock service %q not imported completely: a WSDL of it is not cached in the SoapUI project; create it on the Mock tab", name)
	}
	path := attr(ms, "path")
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	for i, p := range parts {
		n, at := name, path
		if i > 0 {
			_, port, _ := strings.Cut(p.key, "/")
			n, at = name+" "+port, strings.TrimRight(path, "/")+"/"+port
			im.warnf("mock service %q answers for more than one binding: the operations of %s are now in the mock service %q, at the path %s", name, port, n, at)
		}
		im.mockService(ms, p.ops, p.g, n, p.key, at)
	}
}

// mockService makes a mock service of the project from the operations of a SoapUI one that are for the same port.
func (im *importer) mockService(ms *etree.Element, operations []*etree.Element, g *group, name, portKey, path string) {
	where := "mock service " + strconv.Quote(name)
	mock := map[string]any{"name": name, "bind": "127.0.0.1", "port": 0, "path": path, "portKey": portKey, "tls": map[string]any{"enabled": false, "requireClientCert": false}, "ops": map[string]any{}}
	im.describe(mock, ms)
	if p, err := strconv.Atoi(attr(ms, "port")); err == nil {
		mock["port"] = p
	}
	if attr(ms, "bindToHostOnly") == "false" || attr(ms, "host") == "0.0.0.0" {
		im.warnf("%s listened on all interfaces in SoapUI: SoapDeck binds it to 127.0.0.1 until you change Bind on the Mock tab", where)
	}
	ops := mock["ops"].(map[string]any)
	var scripted, scriptValues []string // the operations with a Groovy dispatch script, and what the scripts set
	for _, mo := range operations {
		opName := attr(mo, "operation")
		owhere := where + " › " + opName
		type resp struct {
			m    map[string]any
			name string
		}
		var rs []resp
		for _, re := range kids(mo, "response") {
			status := 200
			if s, err := strconv.Atoi(attr(re, "httpResponseStatus")); err == nil && s > 0 {
				status = s
			}
			body := im.expand(rawText(re, "responseContent"), owhere)
			if hasGroovy(body) {
				im.warnf("%s: response %q uses a Groovy expression (${=…}): only ${=uuid}, ${=now}, ${=date}, ${=epoch} and ${=random} work in SoapDeck", owhere, attr(re, "name"))
			}
			r := map[string]any{"name": attr(re, "name"), "body": body, "status": status, "delayMs": 0, "matchType": "", "matchValue": ""}
			for _, s := range kids(kid(re, "settings"), "setting") {
				if strings.HasSuffix(attr(s, "id"), "@response-headers") {
					hs := map[string]any{}
					for _, h := range im.headers(s.Text(), owhere) {
						kv := h.(map[string]any)
						hs[kv["k"].(string)] = kv["v"]
					}
					if len(hs) > 0 {
						r["headers"] = hs
					}
				}
			}
			if kid(re, "script") != nil && strings.TrimSpace(text(re, "script")) != "" {
				im.warnf("%s: response %q has a Groovy script: not run", owhere, attr(re, "name"))
			}
			rs = append(rs, resp{r, attr(re, "name")})
		}
		if len(rs) == 0 {
			continue
		}
		dispatch, expression := "match", ""
		var ordered []any
		switch style := text(mo, "dispatchStyle"); style {
		case "SEQUENCE", "":
			dispatch = "sequence"
			for _, r := range rs {
				ordered = append(ordered, r.m)
			}
		case "RANDOM":
			dispatch = "sequence"
			im.warnf("%s: RANDOM dispatch imported as round-robin", owhere)
			for _, r := range rs {
				ordered = append(ordered, r.m)
			}
		case "XPATH":
			dispatch = "xpath"
			cfg := kid(mo, "dispatchConfig")
			for _, key := range []string{"xpath", "path", "query"} {
				if expression = text(cfg, key); expression != "" {
					break
				}
			}
			if expression == "" {
				expression = text(mo, "script")
			}
			if expression == "" {
				im.warnf("%s: missing XPath dispatch expression; set it on the Mock tab", owhere)
			}
			for _, r := range rs {
				ordered = append(ordered, r.m)
			}
		default:
			if style == "QUERY_MATCH" {
				for _, q := range kids(kid(mo, "dispatchConfig"), "query") {
					xp, want, target := strings.TrimSpace(text(q, "query")), text(q, "match"), text(q, "response")
					for _, r := range rs {
						if r.name != target {
							continue
						}
						if xp != "" {
							c := map[string]any{}
							for k, v := range r.m {
								c[k] = v
							}
							c["matchType"], c["matchValue"], c["expected"] = "xpath", xp, want
							ordered = append(ordered, c)
						} else {
							im.warnf("%s: query %q could not be turned into a match rule", owhere, xp)
						}
					}
				}
			} else {
				scripted = append(scripted, opName)
				for _, r := range rs {
					for _, v := range reScriptValue.FindAllString(r.m["body"].(string), -1) {
						if !slices.Contains(scriptValues, v) {
							scriptValues = append(scriptValues, v)
						}
					}
				}
			}
			def := text(mo, "defaultResponse")
			for _, r := range rs {
				if r.name == def {
					ordered = append(ordered, r.m)
				}
			}
			if len(ordered) == 0 {
				ordered = append(ordered, rs[0].m)
			}
			if style != "QUERY_MATCH" {
				for _, r := range rs {
					if r.name != ordered[0].(map[string]any)["name"] {
						ordered = append(ordered, r.m)
					}
				}
			}
		}
		ops[portKey+"/"+opName] = map[string]any{"dispatch": dispatch, "expression": expression, "defaultResponse": text(mo, "defaultResponse"), "responses": ordered}
	}
	if len(scripted) > 0 {
		im.warnf("%s: the dispatch scripts of %s need translation to JavaScript on the Mock tab; until then the default responses answer", where, strings.Join(scripted, ", "))
	}
	if len(scriptValues) > 0 {
		im.warnf("%s: the scripts set %s for the responses, which SoapDeck scripts cannot do: put the text in the responses", where, strings.Join(scriptValues, ", "))
	}
	if g.m.Project["mock"] == nil {
		g.m.Project["mock"] = mock
		return
	}
	mock["id"] = newID()
	more, _ := g.m.Project["mocks"].([]any)
	taken := map[string]bool{g.m.Project["mock"].(map[string]any)["name"].(string): true}
	for _, m := range more {
		taken[m.(map[string]any)["name"].(string)] = true
	}
	for i := 2; taken[mock["name"].(string)]; i++ {
		mock["name"] = fmt.Sprintf("%s (%d)", name, i)
	}
	g.m.Project["mocks"] = append(more, mock)
}

var reScriptValue = regexp.MustCompile(`\$\{[^#}=$.]+\}`)

// mockStepService rewrites a Mock Response test step as a one-operation mock service.
func mockStepService(name, response string, cfg *etree.Element) *etree.Element {
	ms := etree.NewElement("mockService")
	ms.CreateAttr("name", name)
	ms.CreateAttr("port", text(cfg, "port"))
	ms.CreateAttr("path", text(cfg, "path"))
	mo := ms.CreateElement("mockOperation")
	mo.CreateAttr("interface", text(cfg, "interface"))
	mo.CreateAttr("operation", text(cfg, "operation"))
	mo.CreateElement("dispatchStyle").SetText("SEQUENCE")
	for _, re := range kids(cfg, "response") {
		c := re.Copy()
		c.CreateAttr("name", response) // SoapUI calls them all "Response"
		mo.AddChild(c)
	}
	return ms
}

// mergeMockSteps makes one mock service of the Mock Response steps that waited at the same address. In SoapUI they take
// turns there, so the mock service gives their responses in the same order.
func mergeMockSteps(steps []*etree.Element) []*etree.Element {
	var out []*etree.Element
	at := map[[3]string]*etree.Element{}
	for _, ms := range steps {
		mo := kid(ms, "mockOperation")
		key := [3]string{attr(ms, "port"), attr(ms, "path"), attr(mo, "interface")}
		first := at[key]
		if first == nil {
			at[key] = ms
			out = append(out, ms)
			continue
		}
		first.CreateAttr("name", "Mock Response steps")
		var same *etree.Element
		for _, x := range kids(first, "mockOperation") {
			if attr(x, "operation") == attr(mo, "operation") {
				same = x
			}
		}
		if same == nil {
			first.AddChild(mo)
			continue
		}
		for _, re := range kids(mo, "response") {
			same.AddChild(re)
		}
	}
	return out
}
