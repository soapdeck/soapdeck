package loadtest

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soapdeck/soapdeck/internal/suite"
)

func workspace(url string, assertion string) *suite.Workspace {
	j := fmt.Sprintf(`{"projects":[{"id":"p","name":"P","requests":[{"id":"r","name":"Ping","endpoint":%q,"soapVersion":"1.1",
	 "body":"<e:Envelope xmlns:e=\"http://schemas.xmlsoap.org/soap/envelope/\"><e:Body><Ping><u>${_user}</u><i>${_iteration}</i></Ping></e:Body></e:Envelope>",
	 "headers":[],"auth":{"type":"none"},"assertions":[%s]}]}]}`, url, assertion)
	var ws suite.Workspace
	if err := json.Unmarshal([]byte(j), &ws); err != nil {
		panic(err)
	}
	return &ws
}

const okBody = `<e:Envelope xmlns:e="http://schemas.xmlsoap.org/soap/envelope/"><e:Body><PingResponse>pong</PingResponse></e:Body></e:Envelope>`

func TestLoad(t *testing.T) {
	var hits, maxConc, conc atomic.Int64
	var mu sync.Mutex
	users := map[string]bool{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := conc.Add(1)
		defer conc.Add(-1)
		for {
			m := maxConc.Load()
			if c <= m || maxConc.CompareAndSwap(m, c) {
				break
			}
		}
		b := make([]byte, 512)
		n, _ := r.Body.Read(b)
		body := string(b[:n])
		if i := strings.Index(body, "<u>"); i >= 0 {
			mu.Lock()
			users[body[i+3:strings.Index(body, "</u>")]] = true
			mu.Unlock()
		}
		time.Sleep(5 * time.Millisecond)
		n2 := hits.Add(1)
		if n2%10 == 0 {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprint(w, okBody)
	}))
	srv.Start()
	defer srv.Close()

	var ticks int
	res, err := Run(context.Background(), workspace(srv.URL, ""), "P", "Ping", nil, "", Config{Users: 5, DurationSec: 2}, func(e Event) {
		if e.Type == "tick" {
			ticks++
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests < 100 || int64(res.Requests) != hits.Load() {
		t.Errorf("requests %d, server saw %d", res.Requests, hits.Load())
	}
	if m := maxConc.Load(); m < 4 || m > 5 {
		t.Errorf("concurrency should reach 5 users, got %d", m)
	}
	if len(users) != 5 {
		t.Errorf("each virtual user must substitute ${_user}: %v", users)
	}
	if res.Errors == 0 || res.ErrorPct < 8 || res.ErrorPct > 12 || res.Statuses["500"] == 0 || res.ErrorKinds[0].Message != "HTTP 500" {
		t.Errorf("expected ~10%% HTTP 500 errors: %+v", res)
	}
	if !(res.MinMs >= 5 && res.P50Ms <= res.P95Ms && res.P95Ms <= res.P99Ms && res.P99Ms <= res.MaxMs) {
		t.Errorf("latency stats: %+v", res)
	}
	if ticks < 2 || len(res.Series) < 2 {
		t.Errorf("ticks %d series %d", ticks, len(res.Series))
	}

	// fixed request count
	hits.Store(0)
	r2, err := Run(context.Background(), workspace(srv.URL, ""), "P", "Ping", nil, "", Config{Users: 3, MaxRequests: 40}, nil)
	if err != nil || r2.Requests != 40 {
		t.Errorf("max requests: %v %+v", err, r2)
	}

	// rate limit: 50 rps for 2 s ≈ 100 requests even with many users
	r3, _ := Run(context.Background(), workspace(srv.URL, ""), "P", "Ping", nil, "", Config{Users: 20, DurationSec: 2, RateLimit: 50}, nil)
	if r3.Requests < 80 || r3.Requests > 120 {
		t.Errorf("rate limit 50 rps x 2s gave %d", r3.Requests)
	}

	// ramp: users start staggered, so early seconds see fewer requests
	r4, _ := Run(context.Background(), workspace(srv.URL, ""), "P", "Ping", nil, "", Config{Users: 4, DurationSec: 3, RampSec: 3, ThinkMs: 20}, nil)
	if len(r4.Series) < 3 || r4.Series[0].Requests >= r4.Series[2].Requests {
		t.Errorf("ramp-up should increase load: %+v", r4.Series)
	}

	// assertions count as errors
	r5, _ := Run(context.Background(), workspace(srv.URL, `{"type":"contains","value":"nope"}`), "P", "Ping", nil, "", Config{Users: 2, MaxRequests: 10, Assertions: true}, nil)
	if r5.Errors != 10 || !strings.HasPrefix(r5.ErrorKinds[0].Message, "assertion failed") {
		t.Errorf("assertions: %+v", r5)
	}

	// stop by cancel returns promptly with partial results
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(500 * time.Millisecond); cancel() }()
	t0 := time.Now()
	r6, err := Run(ctx, workspace(srv.URL, ""), "P", "Ping", nil, "", Config{Users: 5, DurationSec: 30}, nil)
	if err != nil || !r6.Stopped || time.Since(t0) > 3*time.Second || r6.Requests == 0 {
		t.Errorf("stop: %v %v %+v", err, time.Since(t0), r6)
	}

	// transport errors, bad config
	r7, _ := Run(context.Background(), workspace("http://127.0.0.1:1/", ""), "P", "Ping", nil, "", Config{Users: 2, MaxRequests: 6}, nil)
	if r7.Errors != 6 || r7.Statuses["transport"] != 6 {
		t.Errorf("transport: %+v", r7)
	}
	if _, err := Run(context.Background(), workspace(srv.URL, ""), "P", "Ping", nil, "", Config{Users: 5000}, nil); err == nil {
		t.Error("too many users must be rejected")
	}
	if _, err := Run(context.Background(), workspace(srv.URL, ""), "P", "Missing", nil, "", Config{}, nil); err == nil {
		t.Error("unknown request must be rejected")
	}
}

func TestLoadReusesConnections(t *testing.T) {
	var newConns atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, okBody) }))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			newConns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	res, err := Run(context.Background(), workspace(srv.URL, ""), "P", "Ping", nil, "", Config{Users: 4, MaxRequests: 200}, nil)
	if err != nil || res.Requests != 200 || res.Errors != 0 {
		t.Fatalf("%v %+v", err, res)
	}
	if n := newConns.Load(); n > 8 {
		t.Errorf("200 requests opened %d connections; keep-alive is not being used", n)
	}
}
