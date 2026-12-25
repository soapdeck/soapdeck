package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/soapdeck/soapdeck/internal/loadtest"
	"github.com/soapdeck/soapdeck/internal/projfile"
)

// runLoad implements `soapdeck load`. Exit 1 when a threshold (-max-error-pct, -max-p95) is exceeded.
func runLoad(args []string) int {
	fs := flag.NewFlagSet("load", flag.ExitOnError)
	wsPath := fs.String("workspace", "", "workspace: the SoapDeck data folder's workspace.json, or a project folder / .soapdeck.json file (default: <config dir>/soapdeck/workspace.json)")
	project := fs.String("project", "", "project name or id (default: the only project)")
	request := fs.String("request", "", "saved request name or id")
	envName := fs.String("env", "", "environment name or id (default: the active one)")
	var cfg loadtest.Config
	fs.StringVar(&cfg.SuiteID, "suite", "", "suite name or id for a whole-case load test")
	fs.StringVar(&cfg.CaseID, "case", "", "case name or id (use with -suite instead of -request)")
	fs.IntVar(&cfg.Users, "users", 10, "concurrent virtual users")
	fs.IntVar(&cfg.DurationSec, "duration", 0, "test length in seconds (default 30 unless -requests is set)")
	fs.IntVar(&cfg.MaxRequests, "requests", 0, "stop after this many requests")
	fs.IntVar(&cfg.RampSec, "ramp", 0, "seconds over which users are started")
	fs.Float64Var(&cfg.RateLimit, "rate", 0, "total requests per second limit (0 = unlimited)")
	fs.IntVar(&cfg.ThinkMs, "think", 0, "think time between a user's requests (ms)")
	fs.IntVar(&cfg.TimeoutSec, "timeout", 0, "per-request timeout in seconds")
	fs.BoolVar(&cfg.Assertions, "assertions", false, "count failed assertions of the request as errors")
	maxErr := fs.Float64("max-error-pct", -1, "fail (exit 1) when the error rate exceeds this percentage")
	maxP95 := fs.Float64("max-p95", -1, "fail (exit 1) when the 95th percentile latency exceeds this many ms")
	jsonOut := fs.String("json", "", "write the full JSON result to this file")
	var vars multiFlag
	fs.Var(&vars, "var", "variable override name=value (repeatable)")
	if err := parseArgs(fs, args); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}

	path := *wsPath
	if path == "" && projfile.IsProjectPath(*project) { // -project ./my-service-soapdeck
		path, *project = *project, ""
	}
	if path == "" {
		base, _ := os.UserConfigDir()
		path = filepath.Join(base, "soapdeck", "workspace.json")
	}
	ws, err := loadWorkspace(path)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	p := pickProject(ws, *project)
	if p == nil {
		fmt.Fprintln(stderr, "error: project not found; available:", names(ws))
		return 2
	}
	if err := checkEnv(ws, *envName); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	if *request == "" && cfg.CaseID == "" && cfg.SuiteID == "" {
		var n []string
		for _, r := range p.Requests {
			n = append(n, r.Name)
		}
		fmt.Fprintf(stderr, "error: choose a request with -request; available in %q: %s\n", p.Name, strings.Join(n, ", "))
		return 2
	}
	vmap := map[string]string{}
	for _, v := range vars {
		k, val, ok := strings.Cut(v, "=")
		if !ok {
			fmt.Fprintln(stderr, "error: -var needs name=value:", v)
			return 2
		}
		vmap[k] = val
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	label := *request
	if cfg.CaseID != "" {
		label = cfg.SuiteID + " / " + cfg.CaseID + " (one sample per case run)"
	}
	fmt.Fprintf(stdout, "Load test of %q (%d users)\n", label, cfg.Users)
	res, err := loadtest.Run(ctx, ws, p.ID, *request, vmap, *envName, cfg, func(ev loadtest.Event) {
		if ev.Type == "tick" {
			t := ev.Tick
			fmt.Fprintf(stdout, "  %4ds  users %-4d %5d req/s  avg %7.1f ms  p95 %7.1f ms  errors %d\n", t.Sec, t.Users, t.Requests, t.AvgMs, t.P95Ms, t.Errors)
		}
	})
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	fmt.Fprintf(stdout, "\n%d requests in %.1fs = %.1f req/s, %d errors (%.2f%%)\n", res.Requests, res.ElapsedSec, res.Throughput, res.Errors, res.ErrorPct)
	fmt.Fprintf(stdout, "latency ms: min %.1f  avg %.1f  p50 %.1f  p90 %.1f  p95 %.1f  p99 %.1f  max %.1f\n", res.MinMs, res.AvgMs, res.P50Ms, res.P90Ms, res.P95Ms, res.P99Ms, res.MaxMs)
	for _, k := range res.ErrorKinds {
		fmt.Fprintf(stdout, "  %6d × %s\n", k.Count, k.Message)
	}
	if *jsonOut != "" {
		b, _ := json.MarshalIndent(res, "", "  ")
		if err := os.WriteFile(*jsonOut, b, 0o644); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 2
		}
	}
	bad := false
	if *maxErr >= 0 && res.ErrorPct > *maxErr {
		fmt.Fprintf(stdout, "FAILED: error rate %.2f%% exceeds %.2f%%\n", res.ErrorPct, *maxErr)
		bad = true
	}
	if *maxP95 >= 0 && res.P95Ms > *maxP95 {
		fmt.Fprintf(stdout, "FAILED: p95 %.1f ms exceeds %.1f ms\n", res.P95Ms, *maxP95)
		bad = true
	}
	if bad || res.Requests == 0 {
		return 1
	}
	return 0
}
