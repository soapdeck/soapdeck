package soapui

import (
	"os"
	"path/filepath"
	"regexp"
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

// mockService converts a SoapUI mock service into the project's mock settings.
func (im *importer) mockService(ms *etree.Element, g *group, ports map[string][]string) {
	name := attr(ms, "name")
	where := "mock service " + strconv.Quote(name)
	if g.m.Project["mock"] != nil {
		im.warnf("%s not imported: a SoapDeck project has one mock service and %q already has one", where, g.m.Project["name"])
		return
	}
	mock := map[string]any{"bind": "127.0.0.1", "port": 0, "path": "/", "portKey": "", "tls": map[string]any{"enabled": false, "requireClientCert": false}, "ops": map[string]any{}}
	if p, err := strconv.Atoi(attr(ms, "port")); err == nil {
		mock["port"] = p
	}
	if p := attr(ms, "path"); p != "" {
		mock["path"] = p
	}
	if attr(ms, "bindToHostOnly") == "false" || attr(ms, "host") == "0.0.0.0" {
		im.warnf("%s listened on all interfaces in SoapUI: SoapDeck binds it to 127.0.0.1 until you change Bind on the Mock tab", where)
	}
	ops := mock["ops"].(map[string]any)
	for _, mo := range kids(ms, "mockOperation") {
		iface, opName := attr(mo, "interface"), attr(mo, "operation")
		keys := ports[iface]
		if len(keys) == 0 {
			im.warnf("%s: operation %s of %s not found in the WSDL: skipped", where, opName, iface)
			continue
		}
		if mock["portKey"] == "" {
			mock["portKey"] = keys[0]
		} else if mock["portKey"] != keys[0] {
			im.warnf("%s mixes bindings (%s): SoapDeck mocks one port, so %s was skipped", where, iface, opName)
			continue
		}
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
				im.warnf("%s: %s dispatch needs translation to JavaScript on the Mock tab; using the default response", owhere, style)
				for _, r := range rs {
					for _, v := range reScriptValue.FindAllString(r.m["body"].(string), -1) {
						im.warnf("%s: the script sets %s for its responses, which SoapDeck scripts cannot do: put the text in the responses", owhere, v)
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
		ops[keys[0]+"/"+opName] = map[string]any{"dispatch": dispatch, "expression": expression, "defaultResponse": text(mo, "defaultResponse"), "responses": ordered}
	}
	if mock["portKey"] != "" {
		g.m.Project["mock"] = mock
	}
}

var reScriptValue = regexp.MustCompile(`\$\{[^#}=$.]+\}`)

// mockStepService rewrites a Mock Response test step as a one-operation mock service.
func mockStepService(name string, cfg *etree.Element) *etree.Element {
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
		if attr(c, "name") == "" {
			c.CreateAttr("name", name)
		}
		mo.AddChild(c)
	}
	return ms
}
