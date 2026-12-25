// Package loadtest drives one saved request with many concurrent virtual users and reports latency
// percentiles, throughput and errors. Connections are shared (keep-alive) like a real client population.
package loadtest

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/soapdeck/soapdeck/internal/soapclient"
	"github.com/soapdeck/soapdeck/internal/suite"
)

const (
	MaxUsers    = 1000
	MaxDuration = 3600
	maxSamples  = 1_000_000 // latencies kept for exact percentiles; beyond this a uniform reservoir is used
)

type Config struct {
	SuiteID     string  `json:"suiteId,omitempty"`
	CaseID      string  `json:"caseId,omitempty"`
	Users       int     `json:"users"`
	DurationSec int     `json:"durationSec"` // 0 = until MaxRequests
	MaxRequests int     `json:"maxRequests"` // 0 = until duration
	RampSec     int     `json:"rampSec"`     // users start evenly over this period
	RateLimit   float64 `json:"rateLimit"`   // total requests/second across all users; 0 = unlimited
	ThinkMs     int     `json:"thinkMs"`     // pause between a user's requests
	Assertions  bool    `json:"assertions"`  // count failed assertions as errors
	TimeoutSec  int     `json:"timeoutSec"`
}

func (c *Config) normalize() error {
	if c.Users <= 0 {
		c.Users = 1
	}
	if c.Users > MaxUsers {
		return fmt.Errorf("at most %d virtual users", MaxUsers)
	}
	if c.DurationSec <= 0 && c.MaxRequests <= 0 {
		c.DurationSec = 30
	}
	if c.DurationSec > MaxDuration {
		return fmt.Errorf("duration is limited to %d seconds", MaxDuration)
	}
	if c.RampSec < 0 || c.ThinkMs < 0 || c.RateLimit < 0 {
		return fmt.Errorf("ramp, think time and rate must not be negative")
	}
	return nil
}

type Tick struct {
	Sec      int     `json:"sec"`
	Users    int     `json:"users"`
	Requests int     `json:"requests"` // completed in this second
	Errors   int     `json:"errors"`
	AvgMs    float64 `json:"avgMs"`
	P95Ms    float64 `json:"p95Ms"`
	MaxMs    float64 `json:"maxMs"`
}

type Result struct {
	Request     string         `json:"request"`
	Endpoint    string         `json:"endpoint"`
	Config      Config         `json:"config"`
	ElapsedSec  float64        `json:"elapsedSec"`
	Requests    int            `json:"requests"`
	Errors      int            `json:"errors"`
	ErrorPct    float64        `json:"errorPct"`
	Throughput  float64        `json:"throughput"` // requests/second over the whole run
	MinMs       float64        `json:"minMs"`
	AvgMs       float64        `json:"avgMs"`
	P50Ms       float64        `json:"p50Ms"`
	P90Ms       float64        `json:"p90Ms"`
	P95Ms       float64        `json:"p95Ms"`
	P99Ms       float64        `json:"p99Ms"`
	MaxMs       float64        `json:"maxMs"`
	BytesIn     int64          `json:"bytesIn"`
	Statuses    map[string]int `json:"statuses"`
	ErrorKinds  []ErrorKind    `json:"errorKinds"`
	Series      []Tick         `json:"series"`
	Stopped     bool           `json:"stopped"`
	SampledOnly bool           `json:"sampledOnly,omitempty"` // percentiles come from a sample (more than maxSamples requests)
}

type ErrorKind struct {
	Message string `json:"message"`
	Count   int    `json:"count"`
}

type Event struct {
	Type   string  `json:"type"` // tick | done
	Tick   *Tick   `json:"tick,omitempty"`
	Result *Result `json:"result,omitempty"`
	Total  int     `json:"total,omitempty"`
	Errors int     `json:"errors,omitempty"`
}

type sec struct {
	lat    []float64
	errors int
}

type stats struct {
	mu       sync.Mutex
	start    time.Time
	secs     []*sec
	all      []float64
	seen     int64
	n, errs  int
	sum      float64
	min, max float64
	bytes    int64
	statuses map[string]int
	kinds    map[string]int
}

func (s *stats) record(lat float64, status int, size int, errMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := int(time.Since(s.start) / time.Second)
	for len(s.secs) <= i {
		s.secs = append(s.secs, &sec{})
	}
	b := s.secs[i]
	b.lat = append(b.lat, lat)
	s.n++
	s.sum += lat
	if s.n == 1 || lat < s.min {
		s.min = lat
	}
	if lat > s.max {
		s.max = lat
	}
	s.bytes += int64(size)
	s.seen++
	if len(s.all) < maxSamples {
		s.all = append(s.all, lat)
	} else if j := pseudoRand(uint64(s.seen)) % uint64(s.seen); j < maxSamples {
		s.all[j] = lat
	}
	key := "transport"
	if status > 0 {
		key = fmt.Sprint(status)
	}
	s.statuses[key]++
	if errMsg != "" {
		s.errs++
		b.errors++
		if len(errMsg) > 160 {
			errMsg = errMsg[:160] + "…"
		}
		if _, ok := s.kinds[errMsg]; ok || len(s.kinds) < 50 {
			s.kinds[errMsg]++
		}
	}
}

func pseudoRand(x uint64) uint64 { // splitmix64, for reservoir sampling
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func pct(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(p/100*float64(len(sorted)))) - 1
	if i < 0 {
		i = 0
	}
	return sorted[i]
}

func round(v float64) float64 { return math.Round(v*100) / 100 }

func tick(i int, b *sec, users int) Tick {
	t := Tick{Sec: i + 1, Users: users, Requests: len(b.lat), Errors: b.errors}
	if len(b.lat) == 0 {
		return t
	}
	c := append([]float64(nil), b.lat...)
	sort.Float64s(c)
	var sum float64
	for _, v := range c {
		sum += v
	}
	t.AvgMs, t.P95Ms, t.MaxMs = round(sum/float64(len(c))), round(pct(c, 95)), round(c[len(c)-1])
	return t
}

// Run executes a load test against a saved request of a project.
func Run(ctx context.Context, ws *suite.Workspace, projectID, requestID string, vars map[string]string, envID string, cfg Config, emit func(Event)) (*Result, error) {
	if err := cfg.normalize(); err != nil {
		return nil, err
	}
	p := ws.Project(projectID)
	if p == nil {
		return nil, fmt.Errorf("project %q not found", projectID)
	}
	var saved *suite.SavedRequest
	for i := range p.Requests {
		if p.Requests[i].ID == requestID || p.Requests[i].Name == requestID {
			saved = &p.Requests[i]
		}
	}
	caseMode := cfg.SuiteID != "" || cfg.CaseID != ""
	name, endpoint := "", ""
	if caseMode {
		if requestID != "" || cfg.CaseID == "" || cfg.SuiteID == "" {
			return nil, fmt.Errorf("choose a request or a suite and case")
		}
		su := p.Suite(cfg.SuiteID)
		if su == nil {
			return nil, fmt.Errorf("suite %q not found", cfg.SuiteID)
		}
		for _, c := range su.Cases {
			if c.ID == cfg.CaseID || c.Name == cfg.CaseID {
				name = su.Name + " / " + c.Name
				break
			}
		}
		if name == "" {
			return nil, fmt.Errorf("case %q not found", cfg.CaseID)
		}
	} else if saved == nil {
		return nil, fmt.Errorf("request %q not found in project %q", requestID, p.Name)
	}
	if emit == nil {
		emit = func(Event) {}
	}
	envVars := map[string]string{}
	if e := ws.Env(envID); e != nil {
		envVars = e.Vars
	}
	base := suite.Merge(envVars, vars)
	var built soapclient.Request
	var client *http.Client
	if !caseMode {
		built = ws.BuildRequest(p, saved)
		if cfg.TimeoutSec > 0 {
			built.Transport.TimeoutSec = cfg.TimeoutSec
		}
		probe := suite.ApplyVars(built, base)
		name, endpoint = saved.Name, probe.Endpoint
		var err error
		client, err = soapclient.NewClient(probe, true)
		if err != nil {
			return nil, err
		}
		defer client.CloseIdleConnections()
	}

	st := &stats{start: time.Now(), statuses: map[string]int{}, kinds: map[string]int{}}
	var issued, active atomic.Int64
	// over ends when no further request may start: the time is up, the last request was issued, or the user stopped the
	// test. Users that wait for something then leave; requests on their way finish (under ctx).
	over, end := context.WithCancel(ctx)
	defer end()
	if cfg.DurationSec > 0 {
		var cancel context.CancelFunc
		over, cancel = context.WithDeadline(over, st.start.Add(time.Duration(cfg.DurationSec)*time.Second))
		defer cancel()
	}
	var gate <-chan time.Time
	if cfg.RateLimit > 0 {
		iv := time.Duration(float64(time.Second) / cfg.RateLimit)
		if iv < time.Microsecond {
			iv = time.Microsecond
		}
		tk := time.NewTicker(iv)
		defer tk.Stop()
		gate = tk.C
	}
	done := func() bool { return over.Err() != nil }
	wait := func(d time.Duration) bool { // false when the test ended meanwhile
		if d <= 0 {
			return !done()
		}
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
			return !done()
		case <-over.Done():
			return false
		}
	}

	var wg sync.WaitGroup
	for u := 0; u < cfg.Users; u++ {
		wg.Add(1)
		go func(u int) {
			defer wg.Done()
			if cfg.RampSec > 0 && !wait(time.Duration(float64(cfg.RampSec)*float64(time.Second)*float64(u)/float64(cfg.Users))) {
				return
			}
			active.Add(1)
			defer active.Add(-1)
			client := client
			clients := &soapclient.Clients{} // a user keeps its connections from one run of the case to the next
			defer clients.Close()
			if !caseMode && built.Auth.Type == "ntlm" { // it logs in a connection, so users cannot share them
				var err error
				if client, err = clients.For(suite.ApplyVars(built, base)); err != nil {
					st.record(0, 0, 0, err.Error())
					return
				}
			}
			for iter := 1; !done(); iter++ {
				if gate != nil {
					select {
					case <-gate:
					case <-over.Done():
						return
					}
					if done() {
						return
					}
				}
				if n := issued.Add(1); cfg.MaxRequests > 0 && n >= int64(cfg.MaxRequests) {
					end()
					if n > int64(cfg.MaxRequests) {
						return
					}
				}
				v := suite.Merge(base, map[string]string{"_user": fmt.Sprint(u + 1), "_iteration": fmt.Sprint(iter)})
				if caseMode {
					v["_loadIteration"] = fmt.Sprint(iter)
					t0 := time.Now()
					res, err := suite.Run(ctx, ws, p.ID, cfg.SuiteID, suite.Options{EnvID: envID, CaseID: cfg.CaseID, Clients: clients, Vars: suite.Merge(vars, map[string]string{"_user": v["_user"], "_loadIteration": v["_loadIteration"]}), RequestTimeout: cfg.TimeoutSec})
					if ctx.Err() != nil {
						return
					}
					status, size, msg := caseOutcome(res, err)
					st.record(float64(time.Since(t0).Microseconds())/1000, status, size, msg)
					if !wait(time.Duration(cfg.ThinkMs) * time.Millisecond) {
						return
					}
					continue
				}
				req := suite.ApplyVars(built, v)
				req.Client = client
				t0 := time.Now()
				var resp *soapclient.Response
				var err error
				if saved.ValidateBeforeSend {
					err = suite.ValidateRequest(ctx, req, suite.TargetFor(ws, p, saved), v, false)
				}
				if err == nil {
					resp, err = soapclient.Send(ctx, req)
				}
				lat := float64(time.Since(t0).Microseconds()) / 1000
				if ctx.Err() != nil {
					return // stopped by the user: discard the in-flight sample
				}
				status, size, msg := 0, 0, ""
				switch {
				case err != nil:
					msg = err.Error()
				default:
					status, size = resp.Status, len(resp.Body)
					switch {
					case resp.Fault != nil:
						msg = "SOAP Fault: " + strings.TrimSpace(resp.Fault.Code+" "+resp.Fault.Reason)
					case resp.Status >= 400:
						msg = fmt.Sprintf("HTTP %d", resp.Status)
					case cfg.Assertions:
						for _, a := range suite.EvalAssertionsFor(saved.Assertions, resp, v, suite.TargetFor(ws, p, saved)) {
							if !a.Pass {
								msg = fmt.Sprintf("assertion failed: %s %s", a.Type, a.Value)
								break
							}
						}
					}
				}
				st.record(lat, status, size, msg)
				if cfg.ThinkMs > 0 && !wait(time.Duration(cfg.ThinkMs)*time.Millisecond) {
					return
				}
			}
		}(u)
	}
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()

	// one tick per completed second
	next := 0
	emitTicks := func(final bool) {
		st.mu.Lock()
		defer st.mu.Unlock()
		limit := int(time.Since(st.start) / time.Second)
		if final {
			limit = len(st.secs)
		}
		for ; next < limit; next++ {
			b := &sec{}
			if next < len(st.secs) {
				b = st.secs[next]
			}
			t := tick(next, b, int(active.Load()))
			emit(Event{Type: "tick", Tick: &t, Total: st.n, Errors: st.errs})
		}
	}
	tk := time.NewTicker(time.Second)
	defer tk.Stop()
loop:
	for {
		select {
		case <-tk.C:
			emitTicks(false)
		case <-finished:
			break loop
		}
	}
	emitTicks(true)

	// final result
	st.mu.Lock()
	defer st.mu.Unlock()
	r := &Result{Request: name, Endpoint: endpoint, Config: cfg, ElapsedSec: round(time.Since(st.start).Seconds()),
		Requests: st.n, Errors: st.errs, BytesIn: st.bytes, Statuses: st.statuses, Stopped: ctx.Err() != nil, SampledOnly: st.seen > maxSamples}
	if st.n > 0 {
		r.ErrorPct = round(100 * float64(st.errs) / float64(st.n))
		r.Throughput = round(float64(st.n) / math.Max(time.Since(st.start).Seconds(), 0.001))
		all := append([]float64(nil), st.all...)
		sort.Float64s(all)
		r.MinMs, r.AvgMs, r.MaxMs = round(st.min), round(st.sum/float64(st.n)), round(st.max)
		r.P50Ms, r.P90Ms, r.P95Ms, r.P99Ms = round(pct(all, 50)), round(pct(all, 90)), round(pct(all, 95)), round(pct(all, 99))
	}
	for i, b := range st.secs {
		r.Series = append(r.Series, tick(i, b, 0))
	}
	for m, c := range st.kinds {
		r.ErrorKinds = append(r.ErrorKinds, ErrorKind{m, c})
	}
	sort.Slice(r.ErrorKinds, func(i, j int) bool { return r.ErrorKinds[i].Count > r.ErrorKinds[j].Count })
	if len(r.ErrorKinds) > 10 {
		r.ErrorKinds = r.ErrorKinds[:10]
	}
	emit(Event{Type: "done", Result: r})
	return r, nil
}

func caseOutcome(res *suite.SuiteResult, err error) (status, size int, msg string) {
	if err != nil {
		return 0, 0, err.Error()
	}
	if res.Steps == 0 {
		return 0, 0, "no case steps executed"
	}
	for _, row := range res.Cases {
		for _, step := range row.Steps {
			size += step.BytesIn
			if msg != "" {
				continue
			}
			if step.HTTPStatus != 0 {
				status = step.HTTPStatus
			}
			if step.Status == "error" || step.Status == "fail" {
				reason := step.Error
				if reason == "" {
					reason = "assertion failed"
					for _, a := range step.Assertions {
						if !a.Pass {
							reason = a.Type + " assertion failed"
							break
						}
					}
				}
				msg = step.Name + ": " + reason
			}
		}
	}
	return
}
