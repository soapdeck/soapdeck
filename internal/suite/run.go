package suite

import (
	"context"
	"encoding/csv"
	"fmt"
	"github.com/soapdeck/soapdeck/internal/query"
	"golang.org/x/net/publicsuffix"
	"net/http/cookiejar"
	"regexp"
	"strings"
	"time"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

type StepResult struct {
	BytesIn    int               `json:"bytesIn,omitempty"`
	Index      int               `json:"index"`
	Name       string            `json:"name"`
	Type       string            `json:"type"`
	Status     string            `json:"status"` // pass | fail | error | skipped
	DurationMs int64             `json:"durationMs"`
	HTTPStatus int               `json:"httpStatus,omitempty"`
	Endpoint   string            `json:"endpoint,omitempty"`
	Error      string            `json:"error,omitempty"`
	Fault      string            `json:"fault,omitempty"`
	Assertions []AssertionResult `json:"assertions,omitempty"`
	Extracted  map[string]string `json:"extracted,omitempty"`
	Log        []string          `json:"log,omitempty"` // log() output of script steps and setup/teardown scripts
	Request    string            `json:"request,omitempty"`
	Response   string            `json:"response,omitempty"`
}

type CaseResult struct {
	CaseID     string            `json:"caseId"`
	Name       string            `json:"name"`
	Iteration  int               `json:"iteration"` // 1-based; 0 when the case has no data rows
	Row        map[string]string `json:"row,omitempty"`
	Status     string            `json:"status"`
	DurationMs int64             `json:"durationMs"`
	Steps      []StepResult      `json:"steps"`
}

type SuiteResult struct {
	Project    string       `json:"project"`
	Suite      string       `json:"suite"`
	Env        string       `json:"env"`
	Started    string       `json:"started"`
	DurationMs int64        `json:"durationMs"`
	Cases      []CaseResult `json:"cases"`
	Steps      int          `json:"steps"`
	Passed     int          `json:"passed"`
	Failed     int          `json:"failed"`
	Errors     int          `json:"errors"`
	Skipped    int          `json:"skipped"`
	Stopped    bool         `json:"stopped,omitempty"` // before every step was done
}

func (r *SuiteResult) OK() bool { return r.Failed == 0 && r.Errors == 0 }

type Event struct {
	Type       string       `json:"type"` // caseStart | step | caseEnd | done
	CaseID     string       `json:"caseId,omitempty"`
	Case       string       `json:"case,omitempty"`
	Iteration  int          `json:"iteration,omitempty"`
	Step       *StepResult  `json:"step,omitempty"`
	CaseResult *CaseResult  `json:"caseResult,omitempty"`
	Result     *SuiteResult `json:"result,omitempty"`
	JUnit      string       `json:"junit,omitempty"`
}

type Options struct {
	RequestTimeout int
	EnvID          string
	Vars           map[string]string
	CaseID         string // run a single case (id or name); empty = all enabled cases
	Emit           func(Event)
	CheckEndpoint  func(string) error
	Clients        *soapclient.Clients // connections to reuse; nil: new ones for every request
}

func clip(s string) string {
	if len(s) > 48<<10 {
		return s[:48<<10] + "\n…(truncated)"
	}
	return s
}

// Run executes a suite and returns the full result.
func Run(ctx context.Context, ws *Workspace, projectID, suiteID string, opt Options) (*SuiteResult, error) {
	p := ws.Project(projectID)
	if p == nil {
		return nil, fmt.Errorf("project %q not found", projectID)
	}
	su := p.Suite(suiteID)
	if su == nil {
		return nil, fmt.Errorf("test suite %q not found in project %q", suiteID, p.Name)
	}
	env := ws.Env(opt.EnvID)
	envVars, envName := map[string]string{}, ""
	if env != nil {
		envVars, envName = env.Vars, env.Name
	}
	suiteVars := map[string]string{}
	for _, kv := range su.Vars {
		if kv.K != "" {
			suiteVars[kv.K] = kv.V
		}
	}
	emit := opt.Emit
	if emit == nil {
		emit = func(Event) {}
	}
	res := &SuiteResult{Project: p.Name, Suite: su.Name, Env: envName, Started: time.Now().UTC().Format(time.RFC3339)}
	t0 := time.Now()
	ran := false
	for ci := range su.Cases {
		c := &su.Cases[ci]
		if opt.CaseID != "" && c.ID != opt.CaseID && c.Name != opt.CaseID {
			continue
		}
		if c.Disabled && opt.CaseID == "" {
			continue
		}
		ran = true
		rows, err := parseCSV(c.Data)
		if err != nil {
			return nil, fmt.Errorf("case %q data: %w", c.Name, err)
		}
		for i, row := range rows {
			iter := 0
			if row != nil {
				iter = i + 1
			}
			vars := Merge(envVars, suiteVars, opt.Vars, row)
			vars["_case"], vars["_iteration"] = c.Name, fmt.Sprint(iter)
			flow := &caseFlow{suite: su, active: map[*Case]bool{}, remaining: 10000, check: opt.CheckEndpoint, clients: opt.Clients, requestTimeout: opt.RequestTimeout}
			cr := flow.runCase(ctx, ws, p, c, iter, row, vars, emit)
			res.Cases = append(res.Cases, cr)
			if ctx.Err() != nil {
				break
			}
		}
		if ctx.Err() != nil {
			break
		}
	}
	if !ran && opt.CaseID != "" {
		return nil, fmt.Errorf("test case %q not found in suite %q", opt.CaseID, su.Name)
	}
	for _, c := range res.Cases {
		for _, s := range c.Steps {
			res.Steps++
			switch s.Status {
			case "pass":
				res.Passed++
			case "fail":
				res.Failed++
			case "error":
				res.Errors++
			case "skipped":
				res.Skipped++
			}
		}
	}
	if res.Steps == 0 && ctx.Err() == nil { // nothing was tested: that is not a pass
		what := fmt.Sprintf("test suite %q", su.Name)
		if opt.CaseID != "" {
			what = fmt.Sprintf("test case %q in suite %q", opt.CaseID, su.Name)
		}
		return nil, fmt.Errorf("%s has no steps to run: they are missing or disabled", what)
	}
	res.DurationMs = time.Since(t0).Milliseconds()
	res.Stopped = ctx.Err() != nil
	emit(Event{Type: "done", Result: res, JUnit: JUnit(res)})
	return res, nil
}

func (flow *caseFlow) runCase(ctx context.Context, ws *Workspace, p *Project, c *Case, iter int, row, vars map[string]string, emit func(Event)) CaseResult {
	if c.TimeoutMs > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(c.TimeoutMs)*time.Millisecond)
		defer cancel()
	}
	if c.KeepSession && flow.jar == nil {
		flow.jar, _ = cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
		defer func() { flow.jar = nil }()
	}
	flow.active[c] = true
	defer delete(flow.active, c)
	bodies := map[string]string{}
	resps := map[string]*soapclient.Response{}
	cr := CaseResult{CaseID: c.ID, Name: c.Name, Iteration: iter, Row: row, Status: "pass"}
	emit(Event{Type: "caseStart", CaseID: c.ID, Case: c.Name, Iteration: iter})
	t0 := time.Now()
	failed := false
	var inbox *callbackInbox
	for _, step := range c.Steps {
		if step.Type == "callback" && !step.Disabled {
			var err error
			inbox, err = listenCallbacks()
			if err != nil {
				cr.Status = "fail"
				cr.Steps = []StepResult{{Name: "Callback listener", Type: "callback", Status: "error", Error: err.Error()}}
				emit(Event{Type: "step", CaseID: c.ID, Case: c.Name, Iteration: iter, Step: &cr.Steps[0]})
				emit(Event{Type: "caseEnd", CaseID: c.ID, Case: c.Name, Iteration: iter, CaseResult: &cr})
				return cr
			}
			defer inbox.close()
			vars["callbackUrl"] = inbox.url
			break
		}
	}
	record := func(sr StepResult) {
		sr.Index = len(cr.Steps)
		if sr.Status == "fail" || sr.Status == "error" {
			failed = true
			cr.Status = "fail"
		}
		cr.Steps = append(cr.Steps, sr)
		s := sr
		emit(Event{Type: "step", CaseID: c.ID, Case: c.Name, Iteration: iter, Step: &s})
	}
	setupFailed := false
	if strings.TrimSpace(c.SetupScript) != "" {
		sr := flow.caseScript(ctx, kindSetup, c, iter, vars, resps, "pass")
		setupFailed = sr.Status != "pass"
		record(sr)
	}
	for i := 0; i < len(c.Steps); i++ {
		st := &c.Steps[i]
		if st.Disabled {
			continue
		}
		var sr StepResult
		if ctx.Err() != nil && !failed {
			sr = StepResult{Name: stepName(st, p), Type: st.Type, Status: "error", Error: ctx.Err().Error()}
		} else if setupFailed || failed && !c.ContinueOnFail || ctx.Err() != nil {
			sr = StepResult{Name: stepName(st, p), Type: st.Type, Status: "skipped"}
		} else if flow.remaining <= 0 {
			sr = StepResult{Name: stepName(st, p), Type: st.Type, Status: "error", Error: "step limit exceeded; check conditional jumps"}
		} else {
			flow.remaining--
			switch st.Type {
			case "goto":
				jump, err := branchTarget(st, c, vars, bodies)
				sr = StepResult{Name: stepName(st, p), Type: st.Type, Status: "pass"}
				if err != nil {
					sr.Status, sr.Error = "error", err.Error()
				} else if jump >= 0 {
					i = jump - 1
				}
			case "call":
				sr = flow.call(ctx, ws, p, st, vars)
			case "script":
				var target string
				sr, target = flow.scriptStep(ctx, st, c, p, iter, vars, resps)
				if target != "" {
					for j, s := range c.Steps {
						if s.ID == target || s.Name == target {
							i = j - 1
							break
						}
					}
				}
			default:
				sr = flow.runStep(ctx, ws, p, st, vars, bodies, resps, inbox)
			}
		}
		if ctx.Err() == context.DeadlineExceeded && sr.Status != "skipped" {
			sr.Status, sr.Error = "error", "case deadline exceeded"
		}
		if ctx.Err() == context.Canceled && strings.Contains(sr.Error, context.Canceled.Error()) {
			sr.Error = "stopped before it was done"
		}
		if c.DiscardOK && sr.Status == "pass" {
			sr.Response, sr.Request, sr.Extracted, sr.Assertions = "", "", nil, nil
		}
		record(sr)
		if flow.remaining <= 0 && sr.Status == "error" {
			break
		}
	}
	if strings.TrimSpace(c.TeardownScript) != "" {
		// teardown runs even after a failure or a case timeout, with a few seconds of its own
		tctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), DefaultScriptTimeout)
		record(flow.caseScript(tctx, kindTeardown, c, iter, vars, resps, cr.Status))
		cancel()
	}
	cr.DurationMs = time.Since(t0).Milliseconds()
	cc := cr
	emit(Event{Type: "caseEnd", CaseID: c.ID, Case: c.Name, Iteration: iter, CaseResult: &cc})
	return cr
}

func stepName(st *Step, p *Project) string {
	if st.Name != "" {
		return st.Name
	}
	switch st.Type {
	case "goto":
		return "Conditional goto"
	case "callback":
		return "Wait for callback"
	case "call":
		return "Run test case"
	case "delay":
		return fmt.Sprintf("Delay %d ms", st.DelayMs)
	case "set":
		return "Set variables"
	case "script":
		return "Script"
	}
	for _, r := range p.Requests {
		if r.ID == st.RequestID {
			return r.Name
		}
	}
	return "Request"
}

func (flow *caseFlow) runStep(ctx context.Context, ws *Workspace, p *Project, st *Step, vars, bodies map[string]string, resps map[string]*soapclient.Response, inbox *callbackInbox) (sr StepResult) {
	sr = StepResult{Name: stepName(st, p), Type: st.Type, Status: "pass"}
	t0 := time.Now()
	defer func() { sr.DurationMs = time.Since(t0).Milliseconds() }()
	switch st.Type {
	case "callback":
		resp, err := inbox.wait(ctx, st.TimeoutMs)
		if err != nil {
			sr.Status, sr.Error = "error", err.Error()
			return sr
		}
		return evaluateStep(sr, st, resp, vars, bodies, resps, st.Assertions, nil)
	case "delay":
		select {
		case <-time.After(time.Duration(st.DelayMs) * time.Millisecond):
		case <-ctx.Done():
			sr.Status, sr.Error = "error", "cancelled"
		}
		return sr
	case "set":
		sr.Extracted = map[string]string{}
		for _, kv := range st.Set {
			if kv.K == "" {
				continue
			}
			v := Substitute(kv.V, vars)
			vars[kv.K], sr.Extracted[kv.K] = v, v
		}
		return sr
	}
	var saved *SavedRequest
	for i := range p.Requests {
		if p.Requests[i].ID == st.RequestID {
			saved = &p.Requests[i]
		}
	}
	if saved == nil {
		sr.Status, sr.Error = "error", "the request this step refers to no longer exists"
		return sr
	}
	req := ApplyVars(ws.BuildRequest(p, saved), vars)
	sr.Endpoint = req.Endpoint
	if flow.check != nil {
		for _, target := range req.Targets() {
			if err := flow.check(target); err != nil {
				sr.Status, sr.Error = "error", err.Error()
				return sr
			}
		}
	}
	for _, ins := range st.Insert {
		fragment, ok := vars[ins.Var]
		if !ok {
			sr.Status, sr.Error = "error", "missing XML variable: "+ins.Var
			return sr
		}
		updated, err := query.Replace(req.Body, ins.Path, fragment)
		if err != nil {
			sr.Status, sr.Error = "error", err.Error()
			return sr
		}
		req.Body = updated
	}
	if flow.requestTimeout > 0 {
		req.Transport.TimeoutSec = flow.requestTimeout
	}
	if saved.ValidateBeforeSend {
		if err := ValidateRequest(ctx, req, TargetFor(ws, p, saved), vars, false); err != nil {
			sr.Status, sr.Error = "error", err.Error()
			return sr
		}
	}
	req.Jar = flow.jar
	if flow.clients != nil {
		var err error
		if req.Client, err = flow.clients.For(req); err != nil {
			sr.Status, sr.Error = "error", err.Error()
			return sr
		}
	}
	resp, err := soapclient.Send(ctx, req)
	if err != nil {
		sr.Status, sr.Error = "error", err.Error()
		return sr
	}
	all := append(append([]Assertion{}, saved.Assertions...), st.Assertions...)
	return evaluateStep(sr, st, resp, vars, bodies, resps, all, TargetFor(ws, p, saved))
}

func evaluateStep(sr StepResult, st *Step, resp *soapclient.Response, vars, bodies map[string]string, resps map[string]*soapclient.Response, all []Assertion, target *Target) StepResult {
	sr.BytesIn = len(resp.Body)
	resps[""], resps[st.ID], resps[sr.Name] = resp, resp, resp
	sr.HTTPStatus, sr.Request, sr.Response = resp.Status, clip(resp.SentBody), clip(PlainBody(resp))
	bodies[""], bodies[st.ID], bodies[sr.Name] = PlainBody(resp), PlainBody(resp), PlainBody(resp)
	if resp.Fault != nil {
		sr.Fault = strings.TrimSpace(resp.Fault.Code + " " + resp.Fault.Reason)
	}
	sr.Assertions = EvalAssertionsFor(all, resp, vars, target)
	for _, a := range sr.Assertions {
		if !a.Pass {
			sr.Status = "fail"
		}
	}
	for _, e := range st.Extract {
		if e.Var == "" {
			continue
		}
		v, ok, err := extract(e, resp)
		if sr.Extracted == nil {
			sr.Extracted = map[string]string{}
		}
		if err != nil || !ok {
			msg := "no match"
			if err != nil {
				msg = err.Error()
			}
			sr.Assertions = append(sr.Assertions, AssertionResult{Assertion: Assertion{Type: "extract", Value: e.Var + " ← " + e.From + " " + e.Expr}, Pass: false, Message: msg})
			sr.Status = "fail"
			vars[e.Var], sr.Extracted[e.Var] = "", ""
			continue
		}
		vars[e.Var], sr.Extracted[e.Var] = v, v
	}
	return sr
}

func extract(e Extract, resp *soapclient.Response) (string, bool, error) {
	body := PlainBody(resp)
	switch e.From {
	case "xml":
		v, err := query.Eval(body, e.Expr, "fragment")
		return v, v != "", err
	case "status":
		return fmt.Sprint(resp.Status), true, nil
	case "header":
		for k, v := range resp.Headers {
			if strings.EqualFold(k, e.Expr) {
				return v, true, nil
			}
		}
		return "", false, nil
	case "regex":
		re, err := regexp.Compile(e.Expr)
		if err != nil {
			return "", false, fmt.Errorf("bad regex: %v", err)
		}
		m := re.FindStringSubmatch(body)
		if m == nil {
			return "", false, nil
		}
		if len(m) > 1 {
			return m[1], true, nil
		}
		return m[0], true, nil
	default: // xpath
		return SelectText(body, e.Expr)
	}
}

var blankLines = regexp.MustCompile(`^(?:[ \t\r]*\n)+`)

// parseCSV reads the data table of a case: a header row and the values, separated by commas, semicolons or tabs.
func parseCSV(data string) ([]map[string]string, error) {
	data = strings.TrimRight(strings.TrimPrefix(data, "\ufeff"), " \t\r\n") // Excel starts its CSV files with a byte order mark
	data = blankLines.ReplaceAllString(data, "")
	if data == "" {
		return []map[string]string{nil}, nil
	}
	r := csv.NewReader(strings.NewReader(data))
	r.LazyQuotes, r.FieldsPerRecord = true, -1
	first := strings.SplitN(data, "\n", 2)[0]
	if strings.Count(first, ";") > strings.Count(first, ",") {
		r.Comma = ';'
	} else if strings.Count(first, "\t") > strings.Count(first, ",") {
		r.Comma = '\t'
	}
	tabs := r.Comma == '\t'
	r.TrimLeadingSpace = !tabs // it would skip empty cells
	recs, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) < 2 {
		return nil, fmt.Errorf("needs a header row and at least one data row")
	}
	var out []map[string]string
	for _, rec := range recs[1:] {
		m := map[string]string{}
		for i, h := range recs[0] {
			v := ""
			if i < len(rec) {
				v = rec[i]
			}
			if tabs {
				v = strings.TrimLeft(v, " ")
			}
			m[strings.TrimSpace(h)] = v
		}
		out = append(out, m)
	}
	return out, nil
}
