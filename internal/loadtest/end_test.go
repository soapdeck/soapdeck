package loadtest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Users that wait (for the rate limit, the ramp-up or their think time) stop when the test is over. They used to wait to
// the end, and the extra time made the reported speed too low.
func TestWaitingUsersStopAtTheEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprint(w, okBody)
	}))
	t.Cleanup(srv.Close)
	for name, c := range map[string]struct {
		cfg      Config
		min, max int // requests
	}{
		"rate limit":              {Config{Users: 40, DurationSec: 1, RateLimit: 10}, 6, 11},
		"rate limit, by requests": {Config{Users: 40, MaxRequests: 8, RateLimit: 10}, 8, 8},
		"ramp-up":                 {Config{Users: 10, DurationSec: 1, RampSec: 20, ThinkMs: 100}, 5, 11},
		"ramp-up, by requests":    {Config{Users: 10, MaxRequests: 5, RampSec: 20, ThinkMs: 50}, 5, 5},
		"think time":              {Config{Users: 3, DurationSec: 1, ThinkMs: 6000}, 3, 3},
		"think time, by requests": {Config{Users: 3, MaxRequests: 3, ThinkMs: 6000}, 3, 3},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			res, err := Run(context.Background(), workspace(srv.URL, ""), "P", "Ping", nil, "", c.cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); d > 2500*time.Millisecond || res.ElapsedSec > 2.5 {
				t.Errorf("took %s, reported %v s and %v requests/s", d, res.ElapsedSec, res.Throughput)
			}
			if res.Requests < c.min || res.Requests > c.max || res.Errors > 0 || res.Stopped {
				t.Errorf("%d requests, %d errors, stopped %v; want %d to %d", res.Requests, res.Errors, res.Stopped, c.min, c.max)
			}
		})
	}
}
