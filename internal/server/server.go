// Package server exposes the SoapDeck engine over a local, token-protected HTTP API
// and serves the embedded web UI.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/soapdeck/soapdeck/internal/jsonx"
	"github.com/soapdeck/soapdeck/internal/loadtest"
	"github.com/soapdeck/soapdeck/internal/mock"
	"github.com/soapdeck/soapdeck/internal/secrets"
	"github.com/soapdeck/soapdeck/internal/soapclient"
	"github.com/soapdeck/soapdeck/internal/store"
	"github.com/soapdeck/soapdeck/internal/suite"
	"github.com/soapdeck/soapdeck/internal/wsdl"
)

//go:embed web
var webFS embed.FS

type Server struct {
	DataDir string
	Token   string

	DB      *store.DB
	Mocks   *mock.Manager
	access  accessState
	life    lifecycleState
	links   linkState
	monitor recorder
	mu      sync.Mutex
	runs    runState
	saveMu  sync.Mutex // one save of the workspace and its project folders at a time
}

func New(dataDir, token string) (*Server, error) {
	if dataDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			base = "."
		}
		dataDir = filepath.Join(base, "soapdeck")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	if token == "" {
		token = randomKey()
	}
	db, err := store.Open(dataDir)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	return &Server{DataDir: dataDir, Token: token, DB: db, Mocks: mock.NewManager(),
		access: accessState{session: randomKey(), link: randomKey(), launch: map[string]bool{}},
		links:  linkState{docs: map[string]localDocs{}, errs: map[string]string{}}}, nil
}

// Close flushes and closes the database.
func (s *Server) Close() error { s.monitor.stop(); return s.DB.Close() }

// loadWS reads the stored workspace for the suite and load runners.
func (s *Server) loadWS() (*suite.Workspace, error) { return s.DB.Suite() }

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFS, "web")
	static := http.FileServer(http.FS(sub))
	index, _ := fs.ReadFile(sub, "index.html")
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(strings.NewReplacer("__UA__", html.EscapeString(soapclient.UserAgent)).Replace(string(index))))
			return
		}
		static.ServeHTTP(w, r)
	})
	api := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !s.authorized(r.Header.Get("X-SoapDeck-Token")) {
				jsonErr(w, 401, "missing or bad token")
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("/api/hello", api(s.hello))
	mux.HandleFunc("/api/bye", s.bye)
	mux.HandleFunc("POST /api/open", s.open)
	mux.HandleFunc("/api/workspace", api(s.workspace))
	mux.HandleFunc("/api/wsdl", api(s.loadWSDL))
	mux.HandleFunc("POST /api/wsdl/cache", api(s.loadWSDL))
	mux.HandleFunc("POST /api/validate", api(s.validateRequest))
	mux.HandleFunc("/api/upload", api(s.upload))
	mux.HandleFunc("/api/send", api(s.send))
	mux.HandleFunc("POST /api/codegen", api(s.generateCode))
	mux.HandleFunc("POST /api/codegen/preview", api(s.generateCode))
	mux.HandleFunc("GET /api/codegen/languages", api(s.codeLanguages))
	mux.HandleFunc("/api/codegen/templates", api(s.codeTemplates))
	mux.HandleFunc("/api/tls/probe", api(s.tlsProbe))
	mux.HandleFunc("/api/history", api(s.historyH))
	mux.HandleFunc("/api/monitor", api(s.httpMonitor))
	mux.HandleFunc("/api/project/export", api(s.projectExport))
	mux.HandleFunc("/api/project/import", api(s.projectImport))
	mux.HandleFunc("/api/project/reload", api(s.projectReload))
	mux.HandleFunc("/api/project/status", api(s.projectStatus))
	mux.HandleFunc("/api/secrets", api(s.secretsH))
	mux.HandleFunc("/api/suite/run", api(s.suiteRun))
	mux.HandleFunc("/api/load/run", api(s.loadRun))
	mux.HandleFunc("POST /api/run/stop", api(s.runStop))
	mux.HandleFunc("/api/mock/start", api(s.mockStart))
	mux.HandleFunc("/api/mock/stop", api(s.mockStop))
	mux.HandleFunc("/api/mock/status", api(s.mockStatus))
	return hostGuard(secureHeaders(mux))
}

// contentPolicy lets the UI run only its own script files and talk only to its own server, so markup that slips
// into a page from a project, WSDL or response cannot run code or load anything. Styles are set inline.
const contentPolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"font-src 'self' data:; connect-src 'self'; frame-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// hostGuard blocks DNS-rebinding: only loopback Host headers are served.
func hostGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Host
		if hh, _, err := net.SplitHostPort(h); err == nil {
			h = hh
		}
		h = strings.Trim(h, "[]")
		if h != "localhost" && h != "127.0.0.1" && h != "::1" {
			http.Error(w, "forbidden host", 403)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func jsonOut(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func jsonErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// revHeader names a version of the workspace. A window sends the version its save is based on (If-Match, see matches) and
// a name for the new one, so that it knows the version even if the answer gets lost.
const revHeader = "X-SoapDeck-Rev"

func (s *Server) revHeader(w http.ResponseWriter) {
	if rev, err := s.DB.WorkspaceRev(); err == nil {
		w.Header().Set(revHeader, rev)
	}
}

// matches returns the versions in If-Match headers, or nil without one.
func matches(h []string) (out []string) {
	for _, v := range h {
		for part := range strings.SplitSeq(v, ",") {
			out = append(out, strings.Trim(strings.TrimSpace(part), `"`))
		}
	}
	return out
}

func (s *Server) workspace(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.saveMu.Lock()
		s.revHeader(w)
		b, err := s.DB.Workspace()
		s.saveMu.Unlock()
		if err != nil {
			jsonErr(w, 500, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	case http.MethodPut:
		b, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
		if err != nil || !json.Valid(b) {
			jsonErr(w, 400, "invalid JSON")
			return
		}
		s.saveMu.Lock() // also for the project folders: an older state must not be written after a newer one
		defer s.saveMu.Unlock()
		err = s.DB.SaveWorkspaceFrom(b, matches(r.Header.Values("If-Match")), r.Header.Get(revHeader))
		if errors.Is(err, store.ErrOutdated) {
			jsonErr(w, 409, err.Error())
			return
		}
		if err != nil {
			jsonErr(w, 500, err.Error())
			return
		}
		s.syncLinked(b, nil)
		jsonOut(w, map[string]bool{"ok": true})
	case http.MethodPatch: // only what changed: a large workspace takes seconds to store
		var in store.Changes
		b, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
		if err != nil || json.Unmarshal(b, &in) != nil {
			jsonErr(w, 400, "invalid JSON")
			return
		}
		s.saveMu.Lock()
		defer s.saveMu.Unlock()
		relink, all, err := s.DB.SaveChanges(in, matches(r.Header.Values("If-Match")), r.Header.Get(revHeader))
		switch {
		case errors.Is(err, store.ErrOutdated):
			jsonErr(w, 409, err.Error())
			return
		case errors.Is(err, store.ErrChanges):
			jsonErr(w, 400, err.Error())
			return
		case err != nil:
			jsonErr(w, 500, err.Error())
			return
		}
		s.links.mu.Lock()
		for id := range s.links.errs { // try again
			relink = append(relink, id)
		}
		s.links.mu.Unlock()
		if all || len(relink) > 0 {
			stored, err := s.DB.Workspace()
			if err != nil {
				jsonErr(w, 500, err.Error())
				return
			}
			if all {
				relink = nil
			}
			s.syncLinked(stored, relink)
		}
		jsonOut(w, map[string]bool{"ok": true})
	default:
		jsonErr(w, 405, "method not allowed")
	}
}

// secretsH says where the key for the stored secrets lives and how many of them cannot be decrypted. DELETE drops those.
func (s *Server) secretsH(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
	case http.MethodDelete:
		if err := s.DB.DropLostSecrets(); err != nil {
			jsonErr(w, 500, err.Error())
			return
		}
	default:
		jsonErr(w, 405, "method not allowed")
		return
	}
	jsonOut(w, map[string]any{"backend": s.DB.SecretsBackend(), "lost": s.DB.LostSecrets()})
}

func httpClient(t soapclient.TLSConfig, proxy string) (*http.Client, error) {
	return soapclient.HTTPClient(t, proxy)
}

func (s *Server) loadWSDL(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Source string               `json:"source"`
		TLS    soapclient.TLSConfig `json:"tls"`
		Proxy  string               `json:"proxy"`
		Vars   map[string]string    `json:"vars"`
	}
	if err := jsonx.Decode(io.LimitReader(r.Body, 32<<20), &in); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	c, err := httpClient(in.TLS, in.Proxy)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	source := suite.Substitute(in.Source, in.Vars)
	if r.URL.Path == "/api/wsdl/cache" {
		local, err := wsdl.Snapshot(r.Context(), source, filepath.Join(s.DataDir, "definitions"), c)
		if err != nil {
			jsonErr(w, 422, err.Error())
			return
		}
		jsonOut(w, map[string]string{"source": local})
		return
	}
	wsdl.ForgetSchema(source) // the project is loaded or reloaded: checks must use what the WSDL says now
	d, err := wsdl.Load(source, c)
	if err != nil {
		jsonErr(w, 422, err.Error())
		return
	}
	jsonOut(w, d)
}

type sendIn struct {
	Validate   bool               `json:"validateBeforeSend"`
	Request    soapclient.Request `json:"request"`
	Vars       map[string]string  `json:"vars"`
	Assertions []suite.Assertion  `json:"assertions"`
	// Source and OpKey tie the request to its WSDL operation (for the schema assertion)
	Source       string `json:"source"`
	SourceReview bool   `json:"sourceReview"`
	OpKey        string `json:"opKey"`
	// SourceConn is the project's connection profile, which its WSDL is loaded with (nil: the request's)
	SourceConn *suite.Connection `json:"sourceConn"`
	Meta       struct {
		ProjectID string `json:"projectId"`
		RequestID string `json:"requestId"`
		Name      string `json:"name"`
	} `json:"meta"`
	History *struct {
		Enabled bool `json:"enabled"`
		Keep    int  `json:"keep"`
	} `json:"history"`
}

func (in *sendIn) target() *suite.Target {
	t := &suite.Target{Source: in.Source, Review: in.SourceReview, OpKey: in.OpKey, Conn: in.SourceConn}
	if t.Conn == nil {
		t.Conn = &suite.Connection{TLS: in.Request.TLS, Proxy: in.Request.Proxy}
	}
	return t
}

func (s *Server) validateRequest(w http.ResponseWriter, r *http.Request) {
	var in sendIn
	if err := jsonx.Decode(http.MaxBytesReader(w, r.Body, 64<<20), &in); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	req := suite.ApplyVars(in.Request, in.Vars)
	if err := suite.ValidateRequest(r.Context(), req, in.target(), in.Vars, true); err != nil {
		jsonErr(w, 422, err.Error())
		return
	}
	jsonOut(w, map[string]bool{"schema": in.Source != "" && in.OpKey != ""})
}

func (s *Server) send(w http.ResponseWriter, r *http.Request) {
	var in sendIn
	if err := jsonx.Decode(io.LimitReader(r.Body, 64<<20), &in); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	req, shown := suite.ApplyVarsShown(in.Request, in.Vars)
	keep, record := 0, true
	if in.History != nil {
		keep, record = in.History.Keep, in.History.Enabled
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	if in.Validate {
		if err := suite.ValidateRequest(ctx, req, in.target(), in.Vars, false); err != nil {
			jsonErr(w, 422, err.Error())
			return
		}
	}
	resp, err := soapclient.Send(ctx, req)
	h := store.Entry{ProjectID: in.Meta.ProjectID, RequestID: in.Meta.RequestID, RequestName: in.Meta.Name,
		Endpoint: shown.Endpoint, Action: shown.Action, SOAPVersion: req.SOAPVersion, ReqBody: shown.Body, ReqHeaders: shown.Headers, Filled: len(in.Vars) > 0}
	if err != nil {
		if ctx.Err() == nil && record { // a request the user cancelled is not worth keeping
			h.Error = suite.HideVars(err.Error(), in.Vars)
			s.addHistory(h, keep)
		}
		jsonErr(w, 502, err.Error())
		return
	}
	h.Status, h.DurationMs, h.Fault = resp.Status, resp.DurationMs, resp.Fault != nil
	h.RespHeaders, h.RespBody = resp.Headers, resp.Body
	if record {
		s.addHistory(h, keep)
	}
	jsonOut(w, map[string]any{"response": resp, "assertions": suite.EvalAssertionsFor(in.Assertions, resp, in.Vars, in.target())})
}

type probeIn struct {
	Endpoint string               `json:"endpoint"`
	TLS      soapclient.TLSConfig `json:"tls"`
	Proxy    string               `json:"proxy"`
	Vars     map[string]string    `json:"vars"`
}

// tlsProbe tests a connection and reports what the server presented and why a handshake would fail.
func (s *Server) tlsProbe(w http.ResponseWriter, r *http.Request) {
	var in probeIn
	if err := jsonx.Decode(io.LimitReader(r.Body, 1<<20), &in); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	req := suite.ApplyVars(soapclient.Request{Endpoint: in.Endpoint, TLS: in.TLS, Proxy: in.Proxy}, in.Vars)
	res, err := soapclient.Probe(r.Context(), req)
	if err != nil {
		jsonErr(w, 422, err.Error())
		return
	}
	jsonOut(w, res)
}

func (s *Server) addHistory(h store.Entry, keep int) {
	if err := s.DB.AddHistoryKeep(h, keep); err != nil {
		log.Printf("history: %v", err)
	}
}

// restorable adds what "Restore" and "Save as new request" write into a request. The history leaves out secrets, so
// they are taken from the saved request as it is now.
func (s *Server) restorable(e *store.Entry) any {
	out := struct {
		*store.Entry
		RestoreBody     string `json:"restoreBody"`
		RestoreEndpoint string `json:"restoreEndpoint"`
		// what the fault says, for a reply that is shown again
		FaultInfo *soapclient.Fault `json:"faultInfo,omitempty"`
	}{Entry: e}
	if e.Fault {
		out.FaultInfo = soapclient.ParseFault([]byte(e.RespBody))
	}
	var saved suite.SavedRequest
	if ws, err := s.loadWS(); err == nil && e.RequestID != "" {
		for _, p := range ws.Projects {
			for _, r := range p.Requests {
				if r.ID == e.RequestID {
					saved = r
				}
			}
		}
	}
	out.RestoreBody = secrets.RestoreText("body", e.ReqBody, saved.Body)
	out.RestoreEndpoint = secrets.RestoreText("endpoint", e.Endpoint, saved.Endpoint)
	return out
}

// historyH lists history (GET ?request=&project=&q=&limit=&offset=), returns one entry with bodies
// (GET ?id=N) or deletes (DELETE ?id=N, ?request=ID, or everything).
func (s *Server) historyH(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, err := int64(0), error(nil)
	if q.Has("id") {
		if id, err = strconv.ParseInt(q.Get("id"), 10, 64); err != nil || id < 1 {
			jsonErr(w, 400, "id must be the number of a history entry")
			return
		}
	}
	switch r.Method {
	case http.MethodDelete:
		if q.Has("request") && q.Get("request") == "" { // without either, everything goes
			jsonErr(w, 400, "name the request")
			return
		}
		if err := s.DB.DeleteHistory(id, q.Get("request")); err != nil {
			jsonErr(w, 500, err.Error())
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case http.MethodGet:
		if id > 0 {
			e, err := s.DB.GetHistory(id)
			if err != nil {
				jsonErr(w, 404, "no such history entry")
				return
			}
			jsonOut(w, s.restorable(e))
			return
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		list, err := s.DB.ListHistory(store.Query{RequestID: q.Get("request"), ProjectID: q.Get("project"), Text: q.Get("q"), Limit: limit, Offset: offset})
		if err != nil {
			jsonErr(w, 500, err.Error())
			return
		}
		jsonOut(w, list)
	default:
		jsonErr(w, 405, "method not allowed")
	}
}

func (s *Server) mockStart(w http.ResponseWriter, r *http.Request) {
	var cfg mock.Config
	if err := jsonx.Decode(io.LimitReader(r.Body, 32<<20), &cfg); err != nil || cfg.ID == "" {
		jsonErr(w, 400, "bad mock config")
		return
	}
	id := cfg.Project
	if id == "" {
		id = cfg.ID
	}
	pub := &wsdl.Publisher{}
	cfg.WSDL = func() (*wsdl.Published, error) { return s.publishWSDL(id, pub) }
	st, err := s.Mocks.Start(cfg)
	if err != nil {
		jsonErr(w, 422, err.Error())
		return
	}
	jsonOut(w, st)
}

// publishWSDL reads the WSDL of a project as it is saved, for the clients of its mock.
func (s *Server) publishWSDL(projectID string, pub *wsdl.Publisher) (*wsdl.Published, error) {
	ws, err := s.loadWS()
	if err != nil {
		return nil, err
	}
	p := ws.Project(projectID)
	if p == nil || p.Source == "" {
		return nil, errors.New("the project has no WSDL")
	}
	if p.SourceReview {
		return nil, suite.ErrSourceReview
	}
	var vars map[string]string
	if e := ws.Env(""); e != nil {
		vars = e.Vars
	}
	return pub.Get(suite.Substitute(p.Source, vars), func() (*http.Client, error) {
		return suite.TargetFor(ws, p, &suite.SavedRequest{}).Conn.Client(vars)
	})
}

func (s *Server) mockStop(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	s.Mocks.Stop(in.ID)
	jsonOut(w, s.Mocks.Status(in.ID))
}

func (s *Server) mockStatus(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	log := s.Mocks.Log(id, r.Method == http.MethodDelete)
	jsonOut(w, map[string]any{"status": s.Mocks.Status(id), "log": log})
}

// runState holds the suites and load tests that are running, by the id the window gave them.
type runState struct {
	mu   sync.Mutex
	stop map[string]context.CancelFunc
}

// start returns the context of a run. It ends when the window closes the connection, or with runStop.
func (r *runState) start(ctx context.Context, id string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	if id == "" {
		return ctx, cancel
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stop == nil {
		r.stop = map[string]context.CancelFunc{}
	}
	r.stop[id] = cancel
	return ctx, func() {
		cancel()
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.stop, id)
	}
}

// runStop ends a run early. Its own connection stays open for the results so far.
func (s *Server) runStop(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RunID string `json:"runId"`
	}
	if err := jsonx.Decode(io.LimitReader(r.Body, 1<<10), &in); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	s.runs.mu.Lock()
	stop := s.runs.stop[in.RunID]
	s.runs.mu.Unlock()
	if stop != nil {
		stop()
	}
	jsonOut(w, map[string]bool{"stopped": stop != nil})
}

// suiteRun streams test-suite progress as newline-delimited JSON events.
func (s *Server) suiteRun(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProjectID string            `json:"projectId"`
		SuiteID   string            `json:"suiteId"`
		CaseID    string            `json:"caseId"`
		RunID     string            `json:"runId"`
		EnvID     string            `json:"envId"`
		Vars      map[string]string `json:"vars"`
	}
	if err := jsonx.Decode(io.LimitReader(r.Body, 1<<20), &in); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	ws, err := s.loadWS()
	if err != nil {
		jsonErr(w, 500, "cannot read the saved workspace: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	fl, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	emit := func(ev suite.Event) {
		_ = enc.Encode(ev)
		if fl != nil {
			fl.Flush()
		}
	}
	ctx, done := s.runs.start(r.Context(), in.RunID)
	defer done()
	_, err = suite.Run(ctx, ws, in.ProjectID, in.SuiteID, suite.Options{EnvID: in.EnvID, Vars: in.Vars, CaseID: in.CaseID, Emit: emit})
	if err != nil {
		_ = enc.Encode(map[string]string{"type": "error", "error": err.Error()})
	}
}

// loadRun streams load-test ticks as newline-delimited JSON; closing the connection stops the test.
func (s *Server) loadRun(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProjectID string            `json:"projectId"`
		RequestID string            `json:"requestId"`
		RunID     string            `json:"runId"`
		EnvID     string            `json:"envId"`
		Vars      map[string]string `json:"vars"`
		Config    loadtest.Config   `json:"config"`
	}
	if err := jsonx.Decode(io.LimitReader(r.Body, 1<<20), &in); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	ws, err := s.loadWS()
	if err != nil {
		jsonErr(w, 500, "cannot read the saved workspace: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	fl, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	emit := func(ev loadtest.Event) {
		_ = enc.Encode(ev)
		if fl != nil {
			fl.Flush()
		}
	}
	ctx, done := s.runs.start(r.Context(), in.RunID)
	defer done()
	if _, err = loadtest.Run(ctx, ws, in.ProjectID, in.RequestID, in.Vars, in.EnvID, in.Config, emit); err != nil {
		_ = enc.Encode(map[string]string{"type": "error", "error": err.Error()})
	}
}
