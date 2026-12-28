package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/soapdeck/soapdeck/internal/codegen"
	"github.com/soapdeck/soapdeck/internal/jsonx"
	"github.com/soapdeck/soapdeck/internal/projfile"
	"github.com/soapdeck/soapdeck/internal/secrets"
	"github.com/soapdeck/soapdeck/internal/soapclient"
	"github.com/soapdeck/soapdeck/internal/store"
	"github.com/soapdeck/soapdeck/internal/suite"
	"github.com/soapdeck/soapdeck/internal/wsdl"
)

type tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
	send        bool
	run         func(ctx context.Context, a map[string]any) (any, error)
}

func obj(required []string, props map[string]any) map[string]any {
	o := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		o["required"] = required
	}
	return o
}

func strP(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

var (
	pProject = strP("Project name or id (from list_projects); \"Workspace/Project\" when names repeat across workspaces")
	pVars    = map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "Variable values, overriding the environment's (fills ${name} placeholders)"}
	pEnv     = strP("Environment name or id; default: the active one")
)

func (s *Server) allTools() []*tool {
	ro := map[string]any{"readOnlyHint": true, "openWorldHint": false}
	net := map[string]any{"readOnlyHint": true, "openWorldHint": true}
	sendAnn := map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": true}
	return []*tool{
		{Name: "list_codegen_languages", Title: "List code generators", Annotations: ro, Description: "List built-in languages and enabled custom templates by id.", InputSchema: obj(nil, map[string]any{}), run: func(context.Context, map[string]any) (any, error) { return s.db.Languages() }},
		{Name: "generate_code", Title: "Generate code", Annotations: ro, Description: "Generate code for a saved request without sending it. Keeps environment placeholders and omits credentials.", InputSchema: obj([]string{"project", "request", "lang"}, map[string]any{"project": pProject, "request": strP("Request name or id"), "lang": strP("Id from list_codegen_languages"), "variables": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "Explicit custom template variables"}}), run: s.generateCode},
		{Name: "list_projects", Title: "List projects", Annotations: ro,
			Description: "Projects in SoapDeck with their WSDL, request and suite counts, connection profile and the environments (names and variable names; values are not shown).",
			InputSchema: obj(nil, map[string]any{}), run: s.listProjects},
		{Name: "list_operations", Title: "List WSDL operations", Annotations: net,
			Description: "Loads the project's WSDL (with its connection profile) and lists services, ports (SOAP version, address, WS-Addressing) and operations.",
			InputSchema: obj([]string{"project"}, map[string]any{"project": pProject}), run: s.listOperations},
		{Name: "describe_operation", Title: "Describe an operation", Annotations: net,
			Description: "An operation's SOAPAction, SOAP version, endpoint, documentation, a sample request envelope to fill in, a sample response, and the saved requests that use it.",
			InputSchema: obj([]string{"project", "operation"}, map[string]any{"project": pProject, "operation": strP("Operation name"), "port": strP("Port name, when several ports have the operation")}), run: s.describeOperation},
		{Name: "list_requests", Title: "List saved requests", Annotations: ro,
			Description: "Saved requests of a project: name, id, description, operation, endpoint, SOAP version, auth and WS-Security in use (no secrets), assertions.",
			InputSchema: obj([]string{"project"}, map[string]any{"project": pProject}), run: s.listRequests},
		{Name: "get_request", Title: "Get a saved request", Annotations: ro,
			Description: "A saved request's envelope, headers and settings. Secrets are left out; ${variables} stay as written.",
			InputSchema: obj([]string{"project", "request"}, map[string]any{"project": pProject, "request": strP("Request name or id")}), run: s.getRequest},
		{Name: "load_wsdl", Title: "Load a WSDL", Annotations: net,
			Description: "Loads any WSDL (URL or file path) and lists its operations, without adding a project. Use profile for services that need a client certificate.",
			InputSchema: obj([]string{"source"}, map[string]any{"source": strP("WSDL URL or file path"), "profile": strP("Connection profile name or id")}), run: s.loadWSDL},
		{Name: "search_history", Title: "Search history", Annotations: ro,
			Description: "Recent sends recorded by SoapDeck, newest first: time, request, endpoint, HTTP status, duration, fault. Filter by text (searched in bodies too), project or request.",
			InputSchema: obj(nil, map[string]any{"text": strP("Text to find"), "project": pProject, "request": strP("Request name or id (needs project)"), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "Default 20"}}), run: s.searchHistory},
		{Name: "get_history_entry", Title: "Get a history entry", Annotations: ro,
			Description: "One recorded send with the request and response envelopes and headers.",
			InputSchema: obj([]string{"id"}, map[string]any{"id": map[string]any{"type": "integer"}}), run: s.getHistoryEntry},
		{Name: "send_request", Title: "Send a saved request", Annotations: sendAnn, send: true,
			Description: "Sends a saved request through SoapDeck (its connection profile, auth, WS-Security, settings) and returns the response and assertion results. body and endpoint replace the saved ones for this send only.",
			InputSchema: obj([]string{"project", "request"}, map[string]any{"project": pProject, "request": strP("Request name or id"), "body": strP("SOAP envelope to send instead of the saved body"), "endpoint": strP("Endpoint URL instead of the saved one"), "vars": pVars, "env": pEnv}), run: s.sendRequest},
		{Name: "send_raw", Title: "Send a SOAP envelope", Annotations: sendAnn, send: true,
			Description: "Sends any SOAP envelope to an endpoint. Give project (or profile) to use its connection profile, for mTLS.",
			InputSchema: obj([]string{"endpoint", "body"}, map[string]any{"endpoint": strP("Endpoint URL"), "body": strP("SOAP envelope"), "soapAction": strP("SOAPAction"), "soapVersion": map[string]any{"type": "string", "enum": []string{"1.1", "1.2"}}, "project": pProject, "profile": strP("Connection profile name or id"), "headers": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}}, "vars": pVars, "env": pEnv}), run: s.sendRaw},
		{Name: "run_suite", Title: "Run a test suite", Annotations: sendAnn, send: true,
			Description: "Runs a project's test suite (or one case) and returns pass/fail per step with failed assertions and errors.",
			InputSchema: obj([]string{"project", "suite"}, map[string]any{"project": pProject, "suite": strP("Suite name or id"), "case": strP("Run only this test case"), "vars": pVars, "env": pEnv}), run: s.runSuite},
	}
}

func (s *Server) tools() []*tool {
	var out []*tool
	for _, t := range s.allTools() {
		if !t.send || s.cfg.AllowSend {
			out = append(out, t)
		}
	}
	return out
}

func (s *Server) tool(name string) *tool {
	for _, t := range s.tools() {
		if t.Name == name {
			return t
		}
	}
	return nil
}

// ---- workspace ----

type extra struct { // fields of the UI's workspace that the typed model does not carry
	Projects []struct {
		ID       string `json:"id"`
		Source   string `json:"source"`
		Raw      bool   `json:"raw"`
		File     string `json:"file"`
		Requests []struct {
			ID    string `json:"id"`
			OpKey string `json:"opKey"`
		} `json:"requests"`
	} `json:"projects"`
}

type view struct {
	ws     *suite.Workspace
	ex     extra
	redact *redactor
}

func (v *view) source(p *suite.Project) (src string, raw bool, file string) {
	for _, e := range v.ex.Projects {
		if e.ID == p.ID {
			return e.Source, e.Raw, e.File
		}
	}
	return "", false, ""
}

func (v *view) opKey(p *suite.Project, r *suite.SavedRequest) string {
	for _, e := range v.ex.Projects {
		if e.ID == p.ID {
			for _, x := range e.Requests {
				if x.ID == r.ID {
					return x.OpKey
				}
			}
		}
	}
	return ""
}

// load reads the projects fresh on every call, so edits in the UI show up at once.
func (s *Server) load() (*view, error) {
	top := map[string]any{"projects": []any{}, "profiles": []any{}, "envs": []any{}}
	if s.db != nil {
		b, err := s.db.Workspace()
		if err != nil {
			return nil, err
		}
		_ = json.Unmarshal(b, &top)
	}
	var stored vault // filled before merging: the history can hold secrets of a project that a folder replaces
	stored.add(top)
	for _, p := range s.cfg.Projects {
		b, err := projfile.WorkspaceJSON(p)
		if err != nil {
			return nil, fmt.Errorf("project %s: %w", p, err)
		}
		var add map[string]any
		_ = json.Unmarshal(b, &add)
		stored.add(add)
		for _, x := range asList(add["projects"]) {
			markUnreviewed(x, top)
		}
		top["projects"] = mergeByID(top["projects"], add["projects"])
		top["profiles"] = mergeByID(top["profiles"], add["profiles"])
	}
	b, _ := json.Marshal(top)
	v := &view{ws: &suite.Workspace{}}
	if err := jsonx.Unmarshal(b, v.ws); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(b, &v.ex)
	v.redact = stored.redactor(v.ws.ActiveEnv)
	return v, nil
}

// markUnreviewed flags a project folder whose WSDL address uses ${variables} when there are environments to fill
// them from, unless the app has the same project with the same address and the user approved it there.
func markUnreviewed(project any, top map[string]any) {
	p, _ := project.(map[string]any)
	if p == nil || !projfile.NeedsSourceReview(p) || len(asList(top["envs"])) == 0 {
		return
	}
	for _, x := range asList(top["projects"]) {
		if known, ok := x.(map[string]any); ok && known["id"] == p["id"] && known["source"] == p["source"] && known["sourceReview"] != true {
			return
		}
	}
	p["sourceReview"] = true
}

func mergeByID(base, add any) []any {
	b, _ := base.([]any)
	for _, a := range asList(add) {
		id, _ := a.(map[string]any)["id"].(string)
		replaced := false
		for i, x := range b {
			if m, ok := x.(map[string]any); ok && id != "" && m["id"] == id {
				b[i], replaced = a, true
			}
		}
		if !replaced {
			b = append(b, a)
		}
	}
	return b
}

func asList(v any) []any { l, _ := v.([]any); return l }

func argStr(a map[string]any, k string) string { s, _ := a[k].(string); return strings.TrimSpace(s) }

func argVars(a map[string]any) map[string]string {
	out := map[string]string{}
	if m, ok := a["vars"].(map[string]any); ok {
		for k, v := range m {
			out[k] = fmt.Sprint(v)
		}
	}
	return out
}

func (v *view) project(name string) (*suite.Project, error) {
	if name == "" {
		if len(v.ws.Projects) == 1 {
			return &v.ws.Projects[0], nil
		}
		return nil, fmt.Errorf("name a project; there are: %s", v.projectNames())
	}
	if p := v.ws.Project(name); p != nil {
		return p, nil
	}
	for i := range v.ws.Projects {
		if strings.EqualFold(v.ws.Projects[i].Name, name) {
			return &v.ws.Projects[i], nil
		}
	}
	return nil, unknown("no project %q; there are: %s", name, v.projectNames())
}

func (v *view) projectNames() string {
	var n []string
	for _, p := range v.ws.Projects {
		n = append(n, fmt.Sprintf("%q", p.Name))
	}
	if len(n) == 0 {
		return "(none: add a WSDL in SoapDeck first)"
	}
	return strings.Join(n, ", ")
}

func request(p *suite.Project, name string) (*suite.SavedRequest, error) {
	for i := range p.Requests {
		if p.Requests[i].ID == name || p.Requests[i].Name == name {
			return &p.Requests[i], nil
		}
	}
	for i := range p.Requests {
		if strings.EqualFold(p.Requests[i].Name, name) {
			return &p.Requests[i], nil
		}
	}
	var n []string
	for _, r := range p.Requests {
		n = append(n, fmt.Sprintf("%q", r.Name))
	}
	return nil, unknown("no request %q in %q; there are: %s", name, p.Name, strings.Join(n, ", "))
}

func (v *view) profile(name string) *suite.Profile {
	for i := range v.ws.Profiles {
		if pr := &v.ws.Profiles[i]; pr.ID == name || strings.EqualFold(pr.Name, name) {
			return pr
		}
	}
	return nil
}

func (v *view) envVars(name string) (map[string]string, error) {
	e := v.ws.Env(name)
	if e == nil && name != "" {
		return nil, unknown("no environment %q", name)
	}
	if e == nil {
		return map[string]string{}, nil
	}
	return e.Vars, nil
}

// ---- tools: reading ----

func (s *Server) listProjects(ctx context.Context, a map[string]any) (any, error) {
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	type proj struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Workspace   string   `json:"workspace,omitempty"`
		WSDL        string   `json:"wsdl,omitempty"`
		Profile     string   `json:"connectionProfile,omitempty"`
		Folder      string   `json:"folder,omitempty"`
		Requests    int      `json:"requests"`
		Suites      []string `json:"suites,omitempty"`
		Description string   `json:"description,omitempty"`
		WithoutWSDL bool     `json:"withoutWsdl,omitempty"`
	}
	ps := []proj{}
	for i := range v.ws.Projects {
		p := &v.ws.Projects[i]
		src, raw, file := v.source(p)
		if wsdl.IsText(src) {
			src = "(pasted WSDL)"
		}
		x := proj{ID: p.ID, Name: p.Name, Workspace: v.ws.WorkspaceName(p), WSDL: v.redact.text(src), Folder: file, Requests: len(p.Requests), WithoutWSDL: raw, Description: v.description(p.Description)}
		if pr := v.profile(p.ProfileID); pr != nil && p.ProfileID != "" {
			x.Profile = pr.Name
		}
		for _, su := range p.Suites {
			x.Suites = append(x.Suites, su.Name)
		}
		ps = append(ps, x)
	}
	envs := []map[string]any{}
	for _, e := range v.ws.Envs {
		names := make([]string, 0, len(e.Vars))
		for k := range e.Vars {
			names = append(names, k)
		}
		sort.Strings(names)
		envs = append(envs, map[string]any{"name": e.Name, "id": e.ID, "active": e.ID == v.ws.ActiveEnv, "variables": names})
	}
	profiles := []string{}
	for _, pr := range v.ws.Profiles {
		profiles = append(profiles, pr.Name)
	}
	return map[string]any{"projects": ps, "environments": envs, "connectionProfiles": profiles}, nil
}

type loadedWSDL struct {
	d    *wsdl.Definitions
	seen *wsdl.Seen
}

// wsdlMaxAge is how long the WSDL of a project that comes from a server is used without asking again.
var wsdlMaxAge = time.Minute

// definitions loads a WSDL. forAgent says that the agent chose the address: then -allow-host applies to everything
// that is fetched for it.
func (s *Server) definitions(src string, prof *suite.Profile, forAgent bool) (*wsdl.Definitions, error) {
	key := fmt.Sprint(forAgent, "\x00", src)
	tlsCfg, proxy := soapclient.TLSConfig{}, ""
	if prof != nil {
		tlsCfg, proxy = prof.TLS, prof.Proxy
		key += "\x00" + prof.ID
	}
	s.mu.Lock()
	known, ok := s.defs[key]
	s.mu.Unlock()
	if ok && !forAgent && !known.seen.Stale(wsdlMaxAge) { // an agent that asks to load a WSDL wants it as it is now
		return known.d, nil
	}
	c, err := soapclient.HTTPClient(tlsCfg, proxy)
	if err != nil {
		return nil, err
	}
	if forAgent {
		c.Transport = allowedHosts{s, c.Transport}
	}
	defer c.CloseIdleConnections()
	d, err := wsdl.Load(src, c)
	if err != nil && ok && !forAgent && !known.seen.Stale(0) { // its server is away: what it said before still helps
		d, err = known.d, nil
	}
	if err != nil && forAgent {
		return nil, ownWords{err}
	}
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.defs[key] = loadedWSDL{d, wsdl.See(d.Documents)}
	s.mu.Unlock()
	return d, nil
}

// allowedHosts refuses requests to hosts outside -allow-host, also after a redirect.
type allowedHosts struct {
	s    *Server
	next http.RoundTripper
}

func (a allowedHosts) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := a.s.checkHost(r.URL.String()); err != nil {
		return nil, err
	}
	return a.next.RoundTrip(r)
}

func (s *Server) projectDefs(v *view, p *suite.Project) (*wsdl.Definitions, error) {
	src, raw, _ := v.source(p)
	if raw || src == "" {
		return nil, fmt.Errorf("project %q has no WSDL (raw requests only): use list_requests", p.Name)
	}
	if p.SourceReview {
		return nil, suite.ErrSourceReview
	}
	vars, _ := v.envVars("")
	return s.definitions(suite.Substitute(src, vars), v.profile(p.ProfileID), false)
}

// summary lists services and operations. text takes stored values out: servers often repeat the address they were asked
// at, with its query, in the WSDL.
func summary(d *wsdl.Definitions, text func(string) string) any {
	type op struct {
		Name          string `json:"name"`
		Action        string `json:"soapAction,omitempty"`
		OneWay        bool   `json:"oneWay,omitempty"`
		Documentation string `json:"documentation,omitempty"`
	}
	type port struct {
		Name        string `json:"name"`
		SOAPVersion string `json:"soapVersion"`
		Address     string `json:"address"`
		Addressing  bool   `json:"wsAddressing,omitempty"`
		Operations  []op   `json:"operations"`
	}
	type svc struct {
		Name  string `json:"name"`
		Ports []port `json:"ports"`
	}
	var out []svc
	for _, s := range d.Services {
		sv := svc{Name: s.Name}
		for _, p := range s.Ports {
			pt := port{Name: p.Name, SOAPVersion: p.SOAPVersion, Address: text(p.Address), Addressing: p.Addressing}
			for _, o := range p.Operations {
				pt.Operations = append(pt.Operations, op{o.Name, o.Action, o.OneWay, text(o.Documentation)})
			}
			sv.Ports = append(sv.Ports, pt)
		}
		out = append(out, sv)
	}
	var warnings []string
	for _, w := range d.Warnings {
		warnings = append(warnings, text(w))
	}
	return map[string]any{"name": d.Name, "wsdlVersion": d.Version, "services": out, "warnings": warnings}
}

func (s *Server) listOperations(ctx context.Context, a map[string]any) (any, error) {
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	p, err := v.project(argStr(a, "project"))
	if err != nil {
		return nil, err
	}
	d, err := s.projectDefs(v, p)
	if err != nil {
		return nil, err
	}
	return summary(d, v.redact.text), nil
}

func (s *Server) loadWSDL(ctx context.Context, a map[string]any) (any, error) {
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	var prof *suite.Profile
	if n := argStr(a, "profile"); n != "" {
		if prof = v.profile(n); prof == nil {
			return nil, unknown("no connection profile %q", n)
		}
	}
	src := argStr(a, "source")
	if strings.Contains(src, "${") { // filling them in would send their values wherever the agent says
		return nil, unknown("load_wsdl does not fill in variables: give the address itself, or use list_operations for a saved project")
	}
	d, err := s.definitions(src, prof, true)
	if err != nil {
		return nil, err
	}
	return summary(d, func(s string) string { return s }), nil
}

func (s *Server) describeOperation(ctx context.Context, a map[string]any) (any, error) {
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	p, err := v.project(argStr(a, "project"))
	if err != nil {
		return nil, err
	}
	d, err := s.projectDefs(v, p)
	if err != nil {
		return nil, err
	}
	opName, portName := argStr(a, "operation"), argStr(a, "port")
	var matches []map[string]any
	for _, sv := range d.Services {
		for _, pt := range sv.Ports {
			if portName != "" && !strings.EqualFold(pt.Name, portName) {
				continue
			}
			for _, o := range pt.Operations {
				if !strings.EqualFold(o.Name, opName) {
					continue
				}
				key := sv.Name + "/" + pt.Name + "/" + o.Name
				var saved []string
				for i := range p.Requests {
					if v.opKey(p, &p.Requests[i]) == key {
						saved = append(saved, p.Requests[i].Name)
					}
				}
				matches = append(matches, map[string]any{"service": sv.Name, "port": pt.Name, "operation": o.Name,
					"soapAction": o.Action, "soapVersion": pt.SOAPVersion, "endpoint": v.redact.text(pt.Address), "wsAddressing": pt.Addressing,
					"oneWay": o.OneWay, "documentation": v.redact.text(o.Documentation), "faults": o.Faults,
					"sampleRequest": v.redact.text(o.Request), "sampleResponse": v.redact.text(o.Response), "savedRequests": saved})
			}
		}
	}
	if len(matches) == 0 {
		return nil, unknown("no operation %q in %q: use list_operations", opName, p.Name)
	}
	return matches, nil
}

func secSummary(r *suite.SavedRequest) []string {
	var out []string
	if r.Auth.Type != "" && r.Auth.Type != "none" {
		out = append(out, "HTTP "+r.Auth.Type+" auth")
	}
	sec := r.Security
	if sec.UsernameToken {
		out = append(out, "WS-Security UsernameToken ("+map[bool]string{true: "digest", false: "text"}[sec.PasswordType == "digest"]+")")
	}
	if sec.Timestamp {
		out = append(out, "WS-Security Timestamp")
	}
	if sec.Sign {
		out = append(out, "XML signature")
	}
	if sec.Encrypt {
		out = append(out, "XML encryption")
	}
	if sec.Addressing {
		out = append(out, "WS-Addressing")
	}
	return out
}

// description is what people wrote about a part of a project, without the passwords they put there.
func (v *view) description(s string) string {
	if len(s) > 4000 {
		s = strings.ToValidUTF8(s[:4000], "") + "…"
	}
	return secrets.HideSaid(v.redact.text(s))
}

func (s *Server) listRequests(ctx context.Context, a map[string]any) (any, error) {
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	p, err := v.project(argStr(a, "project"))
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for i := range p.Requests {
		r := &p.Requests[i]
		x := map[string]any{"name": r.Name, "id": r.ID, "operation": v.opKey(p, r), "endpoint": v.redact.text(r.Endpoint),
			"soapVersion": r.SOAPVersion, "security": secSummary(r), "assertions": len(r.Assertions)}
		if d := v.description(r.Description); d != "" {
			x["description"] = d
		}
		out = append(out, x)
	}
	return out, nil
}

func (s *Server) getRequest(ctx context.Context, a map[string]any) (any, error) {
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	p, err := v.project(argStr(a, "project"))
	if err != nil {
		return nil, err
	}
	r, err := request(p, argStr(a, "request"))
	if err != nil {
		return nil, err
	}
	headers := map[string]string{}
	for _, h := range r.Headers {
		headers[h.K] = v.redact.header(h.K, h.V)
	}
	checks := append([]suite.Assertion{}, r.Assertions...)
	for i := range checks {
		checks[i].Value, checks[i].Expected = v.redact.text(checks[i].Value), v.redact.text(checks[i].Expected)
	}
	return map[string]any{"name": r.Name, "id": r.ID, "description": v.description(r.Description), "operation": v.opKey(p, r), "endpoint": v.redact.text(r.Endpoint), "soapAction": v.redact.text(r.Action),
		"soapVersion": r.SOAPVersion, "headers": headers, "security": secSummary(r), "assertions": checks, "body": scrubXML(v.redact.text(r.Body))}, nil
}

func (s *Server) generateCode(ctx context.Context, a map[string]any) (any, error) {
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	p, err := v.project(argStr(a, "project"))
	if err != nil {
		return nil, err
	}
	r, err := request(p, argStr(a, "request"))
	if err != nil {
		return nil, err
	}
	req := v.ws.BuildRequest(p, r)
	// the parts are cleaned, not the finished code: that also holds the agent's own words (its template variables)
	for _, f := range []*string{&req.Endpoint, &req.Action, &req.Proxy, &req.Body} {
		*f = v.redact.text(*f)
	}
	req.Body = scrubXML(req.Body)
	for k, h := range req.Headers {
		req.Headers[k] = v.redact.header(k, h)
	}
	src, _, _ := v.source(p)
	src = v.redact.text(src)
	if wsdl.IsText(src) {
		src = ""
	}
	in := codegen.Input{Request: req, Lang: argStr(a, "lang"), WSDL: src, Variables: argVars(map[string]any{"vars": a["variables"]})}
	if key := strings.SplitN(v.opKey(p, r), "/", 3); len(key) == 3 {
		in.Service, in.Port, in.Operation = key[0], key[1], key[2]
	}
	langs, err := s.db.Languages()
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(langs, func(l codegen.Lang) bool { return l.ID == in.Lang }) {
		return nil, unknown("unknown language %q: use list_codegen_languages", in.Lang)
	}
	return s.db.Generate(in)
}

func (s *Server) searchHistory(ctx context.Context, a map[string]any) (any, error) {
	if s.db == nil {
		return nil, fmt.Errorf("no history: this server was started without SoapDeck's data folder")
	}
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	limit := 20
	if n, ok := a["limit"].(float64); ok && n > 0 {
		limit = min(int(n), 200)
	}
	q := store.Query{Text: argStr(a, "text"), Limit: limit}
	if argStr(a, "project") != "" {
		p, err := v.project(argStr(a, "project"))
		if err != nil {
			return nil, err
		}
		q.ProjectID = p.ID
		if rn := argStr(a, "request"); rn != "" {
			r, err := request(p, rn)
			if err != nil {
				return nil, err
			}
			q.RequestID = r.ID
		}
	}
	out := []map[string]any{}
	for {
		es, err := s.db.ListHistory(q)
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			e.Endpoint, e.Action, e.Error = v.redact.text(e.Endpoint), v.redact.text(e.Action), v.redact.text(e.Error)
			if ok, err := s.shows(v, e, q.Text); err != nil {
				return nil, err
			} else if !ok {
				continue
			}
			m := map[string]any{"id": e.ID, "time": e.Time, "request": e.RequestName, "endpoint": e.Endpoint, "status": e.Status, "durationMs": e.DurationMs}
			if e.Fault {
				m["fault"] = true
			}
			if e.Error != "" {
				m["error"] = e.Error
			}
			if out = append(out, m); len(out) == limit {
				return out, nil
			}
		}
		if len(es) < q.Limit {
			return out, nil
		}
		q.Offset += len(es)
	}
}

// shows reports whether text is found in what the agent may see of an entry. A match inside a hidden value must not
// count, or an agent could find the value out letter by letter.
func (s *Server) shows(v *view, e store.Entry, text string) (bool, error) {
	text = strings.ToLower(text)
	for _, f := range []string{e.RequestName, e.Endpoint, e.Action, e.Error} {
		if strings.Contains(strings.ToLower(f), text) {
			return true, nil
		}
	}
	full, err := s.db.GetHistory(e.ID)
	if err != nil {
		return false, err
	}
	return strings.Contains(strings.ToLower(v.redact.text(full.RespBody)), text), nil
}

func (s *Server) getHistoryEntry(ctx context.Context, a map[string]any) (any, error) {
	if s.db == nil {
		return nil, fmt.Errorf("no history: this server was started without SoapDeck's data folder")
	}
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	id, _ := a["id"].(float64)
	e, err := s.db.GetHistory(int64(id))
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, unknown("no history entry %d", int64(id))
	}
	e.Endpoint, e.Action, e.Error = v.redact.text(e.Endpoint), v.redact.text(e.Action), v.redact.text(e.Error)
	e.ReqBody, e.RespBody = clipText(v.redact.sent(e.ReqBody)), v.redact.clip(e.RespBody, maxText)
	for k, h := range e.ReqHeaders {
		e.ReqHeaders[k] = v.redact.header(k, h)
	}
	for k, h := range e.RespHeaders {
		e.RespHeaders[k] = v.redact.text(h)
	}
	return e, nil
}

// ---- tools: sending ----

func (s *Server) checkHost(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return fmt.Errorf("the endpoint is not a web address")
	}
	if len(s.cfg.AllowHosts) == 0 {
		return nil
	}
	h := strings.ToLower(u.Hostname())
	for _, pat := range s.cfg.AllowHosts {
		if ok, _ := path.Match(strings.ToLower(strings.TrimSpace(pat)), h); ok {
			return nil
		}
	}
	return fmt.Errorf("this host is not allowed: the server was started for %s only", strings.Join(s.cfg.AllowHosts, ", "))
}

// hosts are the hosts that the projects use: those of their requests and WSDLs, in every environment.
func (v *view) hosts(more map[string]string) map[string]bool {
	out := map[string]bool{}
	envs := v.ws.Envs
	if len(envs) == 0 {
		envs = []suite.Env{{}}
	}
	for _, e := range envs {
		vars := suite.Merge(e.Vars, more)
		add := func(address string) {
			if u, err := url.Parse(suite.Substitute(address, vars)); err == nil && u.Host != "" {
				out[strings.ToLower(u.Hostname())] = true
			}
		}
		for i := range v.ws.Projects {
			p := &v.ws.Projects[i]
			if !p.SourceReview {
				add(p.Source)
			}
			for _, r := range p.Requests {
				add(r.Endpoint)
				for _, h := range r.Headers {
					if strings.EqualFold(strings.TrimSpace(h.K), "Host") {
						add("http://" + h.V)
					}
				}
			}
		}
	}
	return out
}

// carriesStored reports whether sending req would send a saved login or the value of a variable. req still has its
// variables; saved is the request it was made from, if any. What the agent wrote itself does not count, not even when
// it equals a stored value: refusing it would tell the agent that it guessed right.
func (v *view) carriesStored(req soapclient.Request, saved *suite.SavedRequest, agentBody bool, env, agentVars map[string]string) bool {
	req.TLS, req.Proxy = soapclient.TLSConfig{}, "" // these stay between SoapDeck, the proxy and the TLS handshake
	text := fmt.Sprintf("%+v", req)
	for name := range env {
		if _, own := agentVars[name]; !own && strings.Contains(text, "${"+name+"}") {
			return true
		}
	}
	if a := req.Auth.Type; a != "" && a != "none" || req.Security.UsernameToken || req.Security.Sign {
		return true
	}
	headers := v.ws.Settings.Headers
	if saved != nil {
		headers = append(slices.Clone(headers), saved.Headers...)
		if !agentBody && scrubXML(v.redact.text(saved.Body)) != saved.Body || v.redact.text(saved.Action) != saved.Action {
			return true
		}
	}
	return slices.ContainsFunc(headers, func(h suite.KV) bool { return v.redact.header(h.K, h.V) != h.V })
}

// checkUnknownHost refuses to send stored values to a host that no project uses, unless the user named hosts with
// -allow-host: then those decide. vars can name hosts as well.
func (s *Server) checkUnknownHost(v *view, endpoint string, vars map[string]string) error {
	if len(s.cfg.AllowHosts) > 0 {
		return nil
	}
	if u, err := url.Parse(endpoint); err != nil || v.hosts(vars)[strings.ToLower(u.Hostname())] {
		return nil // what is not an address is reported when sending
	}
	return errors.New("no project uses this host, and the request holds a saved login or variables. Ask the user to start soapdeck mcp with -allow-host for the hosts you need, or send without them (vars replaces variables)")
}

func (s *Server) do(ctx context.Context, v *view, req, shown soapclient.Request, assertions []suite.Assertion, vars map[string]string, meta store.Entry, target *suite.Target) (any, error) {
	for _, target := range req.Targets() {
		if err := s.checkHost(target); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	resp, err := soapclient.Send(ctx, req)
	h := meta
	h.Endpoint, h.Action, h.SOAPVersion, h.ReqBody, h.ReqHeaders, h.Filled = shown.Endpoint, shown.Action, req.SOAPVersion, shown.Body, shown.Headers, len(vars) > 0
	if err != nil {
		h.Error = suite.HideVars(err.Error(), vars)
		s.record(h)
		var ue *url.Error
		if errors.As(err, &ue) { // without the address, which has variables filled in
			err = ue.Err
		}
		return nil, fmt.Errorf("send failed: %w", err)
	}
	h.Status, h.DurationMs, h.Fault, h.RespHeaders, h.RespBody = resp.Status, resp.DurationMs, resp.Fault != nil, resp.Headers, resp.Body
	s.record(h)
	headers := map[string]string{}
	for k, val := range resp.Headers {
		if !strings.EqualFold(k, "Set-Cookie") {
			headers[k] = v.redact.text(val)
		}
	}
	out := map[string]any{"status": resp.Status, "statusText": resp.StatusText, "durationMs": resp.DurationMs, "headers": headers,
		"body": v.redact.clip(suite.PlainBody(resp), maxText)}
	if resp.Fault != nil {
		f := *resp.Fault
		f.Code, f.Reason, f.Detail = v.redact.text(f.Code), v.redact.text(f.Reason), v.redact.clip(f.Detail, maxText)
		out["fault"] = f
	}
	if resp.Signature != nil {
		out["signatureValid"] = resp.Signature.Valid
	}
	if len(assertions) > 0 {
		results := suite.EvalAssertionsFor(assertions, resp, vars, target)
		for i := range results {
			x := &results[i]
			x.Value, x.Expected, x.Message = v.redact.text(x.Value), v.redact.text(x.Expected), v.redact.text(x.Message)
		}
		out["assertions"] = results
	}
	return out, nil
}

func (s *Server) record(e store.Entry) {
	if s.db == nil {
		return
	}
	if on, _ := s.db.HistorySettings(); on {
		_ = s.db.AddHistory(e)
	}
}

func (s *Server) sendRequest(ctx context.Context, a map[string]any) (any, error) {
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	p, err := v.project(argStr(a, "project"))
	if err != nil {
		return nil, err
	}
	r, err := request(p, argStr(a, "request"))
	if err != nil {
		return nil, err
	}
	env, err := v.envVars(argStr(a, "env"))
	if err != nil {
		return nil, err
	}
	req := v.ws.BuildRequest(p, r)
	if b := argStr(a, "body"); b != "" {
		req.Body = b
	}
	if ep := argStr(a, "endpoint"); ep != "" {
		req.Endpoint = ep
	}
	vars := suite.Merge(env, argVars(a))
	stored := v.carriesStored(req, r, argStr(a, "body") != "", env, argVars(a))
	req, shown := suite.ApplyVarsShown(req, vars)
	if stored {
		for _, target := range req.Targets() {
			if err := s.checkUnknownHost(v, target, nil); err != nil {
				return nil, err
			}
		}
	}
	wsdl.ForgetSchemaAfter(suite.Substitute(p.Source, vars), wsdlMaxAge)
	if r.ValidateBeforeSend {
		if err := suite.ValidateRequest(ctx, req, suite.TargetFor(v.ws, p, r), vars, false); err != nil {
			return nil, err
		}
	}
	return s.do(ctx, v, req, shown, r.Assertions, vars, store.Entry{ProjectID: p.ID, RequestID: r.ID, RequestName: r.Name + " (via MCP)"}, suite.TargetFor(v.ws, p, r))
}

func (s *Server) sendRaw(ctx context.Context, a map[string]any) (any, error) {
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	env, err := v.envVars(argStr(a, "env"))
	if err != nil {
		return nil, err
	}
	ver := argStr(a, "soapVersion")
	if ver == "" {
		ver = "1.1"
	}
	tmp := suite.SavedRequest{Endpoint: argStr(a, "endpoint"), Action: argStr(a, "soapAction"), SOAPVersion: ver, Body: argStr(a, "body"), ProfileID: "-"}
	if hs, ok := a["headers"].(map[string]any); ok {
		for k, val := range hs {
			tmp.Headers = append(tmp.Headers, suite.KV{K: k, V: fmt.Sprint(val)})
		}
	}
	proj := &suite.Project{}
	projectID := ""
	if n := argStr(a, "project"); n != "" {
		p, err := v.project(n)
		if err != nil {
			return nil, err
		}
		proj, projectID, tmp.ProfileID = p, p.ID, ""
	}
	if n := argStr(a, "profile"); n != "" {
		pr := v.profile(n)
		if pr == nil {
			return nil, unknown("no connection profile %q", n)
		}
		tmp.ProfileID = pr.ID
	}
	vars := suite.Merge(env, argVars(a))
	req := v.ws.BuildRequest(proj, &tmp)
	stored := v.carriesStored(req, nil, true, env, argVars(a))
	req, shown := suite.ApplyVarsShown(req, vars)
	if stored {
		for _, target := range req.Targets() {
			if err := s.checkUnknownHost(v, target, nil); err != nil {
				return nil, err
			}
		}
	}
	return s.do(ctx, v, req, shown, nil, vars, store.Entry{ProjectID: projectID, RequestName: "Raw request (via MCP)"}, nil)
}

func (s *Server) runSuite(ctx context.Context, a map[string]any) (any, error) {
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	p, err := v.project(argStr(a, "project"))
	if err != nil {
		return nil, err
	}
	su := p.Suite(argStr(a, "suite"))
	if su == nil {
		var n []string
		for _, x := range p.Suites {
			n = append(n, fmt.Sprintf("%q", x.Name))
		}
		return nil, unknown("no suite %q in %q; there are: %s", argStr(a, "suite"), p.Name, strings.Join(n, ", "))
	}
	// every request the suite sends must go to an allowed host
	for _, c := range su.Cases {
		for _, st := range c.Steps {
			if st.Type != "request" || st.Disabled {
				continue
			}
			for i := range p.Requests {
				if p.Requests[i].ID == st.RequestID {
					env, _ := v.envVars(argStr(a, "env"))
					ep := suite.Substitute(p.Requests[i].Endpoint, suite.Merge(env, argVars(a)))
					if err := s.checkHost(ep); err != nil && !strings.Contains(ep, "${") {
						return nil, fmt.Errorf("request %q: %w", p.Requests[i].Name, err)
					}
				}
			}
		}
	}
	envID := argStr(a, "env")
	env, err := v.envVars(envID)
	if err != nil {
		return nil, err
	}
	wsdl.ForgetSchemaAfter(suite.Substitute(p.Source, suite.Merge(env, argVars(a))), wsdlMaxAge)
	if e := v.ws.Env(envID); e != nil {
		envID = e.ID
	}
	check := s.checkHost
	if len(argVars(a)) > 0 { // the agent's variables can change where the suite sends
		own := map[string]string{}
		for _, kv := range su.Vars {
			own[kv.K] = kv.V
		}
		check = func(endpoint string) error {
			if err := s.checkHost(endpoint); err != nil {
				return err
			}
			return s.checkUnknownHost(v, endpoint, own)
		}
	}
	res, err := suite.Run(ctx, v.ws, p.ID, su.ID, suite.Options{EnvID: envID, Vars: argVars(a), CaseID: argStr(a, "case"), CheckEndpoint: check})
	if err != nil {
		return nil, err
	}
	type step struct {
		Name     string   `json:"name"`
		Status   string   `json:"status"`
		HTTP     int      `json:"http,omitempty"`
		Ms       int64    `json:"ms"`
		Error    string   `json:"error,omitempty"`
		Fault    string   `json:"fault,omitempty"`
		Failed   []string `json:"failedAssertions,omitempty"`
		Response string   `json:"response,omitempty"`
	}
	var cases []map[string]any
	for _, c := range res.Cases {
		var steps []step
		for _, st := range c.Steps {
			x := step{Name: st.Name, Status: st.Status, HTTP: st.HTTPStatus, Ms: st.DurationMs, Error: v.redact.text(st.Error), Fault: v.redact.text(st.Fault)}
			for _, as := range st.Assertions {
				if !as.Pass {
					x.Failed = append(x.Failed, v.redact.text(fmt.Sprintf("%s %s: %s", as.Type, as.Value, as.Message)))
				}
			}
			if st.Status == "fail" || st.Status == "error" {
				x.Response = v.redact.clip(st.Response, 4000)
			}
			steps = append(steps, x)
		}
		cases = append(cases, map[string]any{"name": c.Name, "iteration": c.Iteration, "status": c.Status, "steps": steps})
	}
	return map[string]any{"suite": res.Suite, "project": res.Project, "env": res.Env, "ok": res.OK(), "passed": res.Passed, "failed": res.Failed,
		"errors": res.Errors, "skipped": res.Skipped, "durationMs": res.DurationMs, "cases": cases}, nil
}

// ---- helpers ----

var rePassword = regexp.MustCompile(`(?s)(<(?:[\w-]+:)?Password\b[^>]*>)(.*?)(</(?:[\w-]+:)?Password>)`)

// scrubXML hides UsernameToken passwords that were sent inline (not as ${variables}).
func scrubXML(s string) string {
	return rePassword.ReplaceAllStringFunc(s, func(m string) string {
		sub := rePassword.FindStringSubmatch(m)
		if onlyVariable.MatchString(sub[2]) {
			return m
		}
		return sub[1] + hidden + sub[3]
	})
}

const maxText = 200 << 10

func clipText(s string) string { return clipN(s, maxText) }

func clipN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + fmt.Sprintf("\n… (%d more bytes not shown)", len(s)-n)
}
