package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/soapdeck/soapdeck/internal/codegen"
	"github.com/soapdeck/soapdeck/internal/projfile"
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
			Description: "Saved requests of a project: name, id, operation, endpoint, SOAP version, auth and WS-Security in use (no secrets), assertions.",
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
	ws *suite.Workspace
	ex extra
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
	for _, p := range s.cfg.Projects {
		b, err := projfile.WorkspaceJSON(p)
		if err != nil {
			return nil, fmt.Errorf("project %s: %w", p, err)
		}
		var add map[string]any
		_ = json.Unmarshal(b, &add)
		for _, x := range asList(add["projects"]) {
			markUnreviewed(x, top)
		}
		top["projects"] = mergeByID(top["projects"], add["projects"])
		top["profiles"] = mergeByID(top["profiles"], add["profiles"])
	}
	b, _ := json.Marshal(top)
	v := &view{ws: &suite.Workspace{}}
	if err := json.Unmarshal(b, v.ws); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(b, &v.ex)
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
	return nil, fmt.Errorf("no project %q; there are: %s", name, v.projectNames())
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
	return nil, fmt.Errorf("no request %q in %q; there are: %s", name, p.Name, strings.Join(n, ", "))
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
		return nil, fmt.Errorf("no environment %q", name)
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
		WithoutWSDL bool     `json:"withoutWsdl,omitempty"`
	}
	ps := []proj{}
	for i := range v.ws.Projects {
		p := &v.ws.Projects[i]
		src, raw, file := v.source(p)
		if strings.HasPrefix(strings.TrimSpace(src), "<") {
			src = "(pasted WSDL)"
		}
		x := proj{ID: p.ID, Name: p.Name, Workspace: v.ws.WorkspaceName(p), WSDL: src, Folder: file, Requests: len(p.Requests), WithoutWSDL: raw}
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

func (s *Server) definitions(v *view, p *suite.Project, source string, prof *suite.Profile, envName string) (*wsdl.Definitions, error) {
	vars, _ := v.envVars(envName)
	src := suite.Substitute(source, vars)
	key := src
	tlsCfg, proxy := soapclient.TLSConfig{}, ""
	if prof != nil {
		tlsCfg, proxy = prof.TLS, prof.Proxy
		key += "\x00" + prof.ID
	}
	s.mu.Lock()
	d := s.defs[key]
	s.mu.Unlock()
	if d != nil {
		return d, nil
	}
	c, err := soapclient.HTTPClient(tlsCfg, proxy)
	if err != nil {
		return nil, err
	}
	d, err = wsdl.Load(src, c)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.defs[key] = d
	s.mu.Unlock()
	return d, nil
}

func (s *Server) projectDefs(v *view, p *suite.Project) (*wsdl.Definitions, error) {
	src, raw, _ := v.source(p)
	if raw || src == "" {
		return nil, fmt.Errorf("project %q has no WSDL (raw requests only): use list_requests", p.Name)
	}
	if p.SourceReview {
		return nil, suite.ErrSourceReview
	}
	return s.definitions(v, p, src, v.profile(p.ProfileID), "")
}

func summary(d *wsdl.Definitions) any {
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
			pt := port{Name: p.Name, SOAPVersion: p.SOAPVersion, Address: p.Address, Addressing: p.Addressing}
			for _, o := range p.Operations {
				pt.Operations = append(pt.Operations, op{o.Name, o.Action, o.OneWay, o.Documentation})
			}
			sv.Ports = append(sv.Ports, pt)
		}
		out = append(out, sv)
	}
	return map[string]any{"name": d.Name, "wsdlVersion": d.Version, "services": out, "warnings": d.Warnings}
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
	return summary(d), nil
}

func (s *Server) loadWSDL(ctx context.Context, a map[string]any) (any, error) {
	v, err := s.load()
	if err != nil {
		return nil, err
	}
	var prof *suite.Profile
	if n := argStr(a, "profile"); n != "" {
		if prof = v.profile(n); prof == nil {
			return nil, fmt.Errorf("no connection profile %q", n)
		}
	}
	d, err := s.definitions(v, nil, argStr(a, "source"), prof, "")
	if err != nil {
		return nil, err
	}
	return summary(d), nil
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
					"soapAction": o.Action, "soapVersion": pt.SOAPVersion, "endpoint": pt.Address, "wsAddressing": pt.Addressing,
					"oneWay": o.OneWay, "documentation": o.Documentation, "faults": o.Faults,
					"sampleRequest": o.Request, "sampleResponse": o.Response, "savedRequests": saved})
			}
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("no operation %q in %q: use list_operations", opName, p.Name)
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
		out = append(out, map[string]any{"name": r.Name, "id": r.ID, "operation": v.opKey(p, r), "endpoint": r.Endpoint,
			"soapVersion": r.SOAPVersion, "security": secSummary(r), "assertions": len(r.Assertions)})
	}
	return out, nil
}

var secretHeader = regexp.MustCompile(`(?i)^(authorization|proxy-authorization|cookie|x-api-key|api-key)$`)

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
		if secretHeader.MatchString(h.K) && !strings.Contains(h.V, "${") {
			headers[h.K] = "(hidden)"
		} else {
			headers[h.K] = h.V
		}
	}
	return map[string]any{"name": r.Name, "id": r.ID, "operation": v.opKey(p, r), "endpoint": r.Endpoint, "soapAction": r.Action,
		"soapVersion": r.SOAPVersion, "headers": headers, "security": secSummary(r), "assertions": r.Assertions, "body": scrubXML(r.Body)}, nil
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
	req.Body = scrubXML(req.Body)
	src, _, _ := v.source(p)
	if strings.HasPrefix(strings.TrimSpace(src), "<") {
		src = ""
	}
	in := codegen.Input{Request: req, Lang: argStr(a, "lang"), WSDL: src, Variables: argVars(map[string]any{"vars": a["variables"]})}
	if key := strings.SplitN(v.opKey(p, r), "/", 3); len(key) == 3 {
		in.Service, in.Port, in.Operation = key[0], key[1], key[2]
	}
	return s.db.Generate(in)
}

func (s *Server) searchHistory(ctx context.Context, a map[string]any) (any, error) {
	if s.db == nil {
		return nil, fmt.Errorf("no history: this server was started without SoapDeck's data folder")
	}
	q := store.Query{Text: argStr(a, "text"), Limit: 20}
	if n, ok := a["limit"].(float64); ok && n > 0 {
		q.Limit = min(int(n), 200)
	}
	if argStr(a, "project") != "" {
		v, err := s.load()
		if err != nil {
			return nil, err
		}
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
	es, err := s.db.ListHistory(q)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, e := range es {
		m := map[string]any{"id": e.ID, "time": e.Time, "request": e.RequestName, "endpoint": e.Endpoint, "status": e.Status, "durationMs": e.DurationMs}
		if e.Fault {
			m["fault"] = true
		}
		if e.Error != "" {
			m["error"] = e.Error
		}
		out = append(out, m)
	}
	return out, nil
}

func (s *Server) getHistoryEntry(ctx context.Context, a map[string]any) (any, error) {
	if s.db == nil {
		return nil, fmt.Errorf("no history: this server was started without SoapDeck's data folder")
	}
	id, _ := a["id"].(float64)
	e, err := s.db.GetHistory(int64(id))
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, fmt.Errorf("no history entry %d", int64(id))
	}
	e.ReqBody, e.RespBody = scrubXML(e.ReqBody), clipText(e.RespBody)
	return e, nil
}

// ---- tools: sending ----

func (s *Server) checkHost(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return fmt.Errorf("not an endpoint URL: %q", endpoint)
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
	return fmt.Errorf("sending to %s is not allowed: this server only sends to %s", h, strings.Join(s.cfg.AllowHosts, ", "))
}

func (s *Server) do(ctx context.Context, req soapclient.Request, assertions []suite.Assertion, vars map[string]string, meta store.Entry, target *suite.Target) (any, error) {
	if err := s.checkHost(req.Endpoint); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	resp, err := soapclient.Send(ctx, req)
	h := meta
	h.Endpoint, h.Action, h.SOAPVersion, h.ReqBody, h.ReqHeaders = req.Endpoint, req.Action, req.SOAPVersion, req.Body, req.Headers
	if err != nil {
		h.Error = err.Error()
		s.record(h)
		return nil, fmt.Errorf("send failed: %w", err)
	}
	h.Status, h.DurationMs, h.Fault, h.RespHeaders, h.RespBody = resp.Status, resp.DurationMs, resp.Fault != nil, resp.Headers, resp.Body
	s.record(h)
	headers := map[string]string{}
	for k, val := range resp.Headers {
		if !strings.EqualFold(k, "Set-Cookie") {
			headers[k] = val
		}
	}
	out := map[string]any{"status": resp.Status, "statusText": resp.StatusText, "durationMs": resp.DurationMs, "headers": headers,
		"body": clipText(suite.PlainBody(resp))}
	if resp.Fault != nil {
		out["fault"] = resp.Fault
	}
	if resp.Signature != nil {
		out["signatureValid"] = resp.Signature.Valid
	}
	if len(assertions) > 0 {
		out["assertions"] = suite.EvalAssertionsFor(assertions, resp, vars, target)
	}
	return out, nil
}

func (s *Server) record(e store.Entry) {
	if s.db != nil {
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
	req = suite.ApplyVars(req, vars)
	if r.ValidateBeforeSend {
		if err := suite.ValidateRequest(ctx, req, suite.TargetFor(p, r), vars, false); err != nil {
			return nil, err
		}
	}
	return s.do(ctx, req, r.Assertions, vars, store.Entry{ProjectID: p.ID, RequestID: r.ID, RequestName: r.Name + " (via MCP)"}, suite.TargetFor(p, r))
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
			return nil, fmt.Errorf("no connection profile %q", n)
		}
		tmp.ProfileID = pr.ID
	}
	vars := suite.Merge(env, argVars(a))
	req := suite.ApplyVars(v.ws.BuildRequest(proj, &tmp), vars)
	return s.do(ctx, req, nil, vars, store.Entry{ProjectID: projectID, RequestName: "Raw request (via MCP)"}, nil)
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
		return nil, fmt.Errorf("no suite %q in %q; there are: %s", argStr(a, "suite"), p.Name, strings.Join(n, ", "))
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
						return nil, err
					}
				}
			}
		}
	}
	envID := argStr(a, "env")
	if _, err := v.envVars(envID); err != nil {
		return nil, err
	}
	if e := v.ws.Env(envID); e != nil {
		envID = e.ID
	}
	res, err := suite.Run(ctx, v.ws, p.ID, su.ID, suite.Options{EnvID: envID, Vars: argVars(a), CaseID: argStr(a, "case"), CheckEndpoint: s.checkHost})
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
			x := step{Name: st.Name, Status: st.Status, HTTP: st.HTTPStatus, Ms: st.DurationMs, Error: st.Error, Fault: st.Fault}
			for _, as := range st.Assertions {
				if !as.Pass {
					x.Failed = append(x.Failed, fmt.Sprintf("%s %s: %s", as.Type, as.Value, as.Message))
				}
			}
			if st.Status == "fail" || st.Status == "error" {
				x.Response = clipN(st.Response, 4000)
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
		if strings.Contains(sub[2], "${") {
			return m
		}
		return sub[1] + "(hidden)" + sub[3]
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
