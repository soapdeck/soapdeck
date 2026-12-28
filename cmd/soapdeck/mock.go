package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/soapdeck/soapdeck/internal/mock"
	"github.com/soapdeck/soapdeck/internal/projfile"
	"github.com/soapdeck/soapdeck/internal/suite"
	"github.com/soapdeck/soapdeck/internal/wsdl"
)

// runMock implements `soapdeck mock`: run a project's mock services without the UI (for CI and shared test
// environments) until interrupted.
func runMock(args []string) int {
	fs := flag.NewFlagSet("mock", flag.ExitOnError)
	wsPath := fs.String("workspace", "", "workspace: the SoapDeck data folder's workspace.json, or a project folder / .soapdeck.json file (default: <config dir>/soapdeck/workspace.json)")
	project := fs.String("project", "", "project name or id, or a project folder (default: the only project)")
	only := fs.String("mock", "", "name of one of the project's mock services (default: all of them)")
	envName := fs.String("env", "", "environment for ${vars} in the WSDL location (default: the active one)")
	bind := fs.String("bind", "", "listen address, e.g. 0.0.0.0 to accept other machines (default: the project's, else 127.0.0.1)")
	port := fs.Int("port", -1, "port (default: the project's; 0 picks a free one). With several mock services, give -mock too")
	path := fs.String("path", "", "URL path (default: the project's, else /). With several mock services, give -mock too")
	quiet := fs.Bool("q", false, "do not print each request")
	if err := parseArgs(fs, args); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}

	wp := *wsPath
	if wp == "" && projfile.IsProjectPath(*project) {
		wp, *project = *project, ""
	}
	if wp == "" {
		base, _ := os.UserConfigDir()
		wp = filepath.Join(base, "soapdeck", "workspace.json")
	}
	ws, err := loadWorkspace(wp)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	p := pickProject(ws, *project)
	if p == nil {
		fmt.Fprintln(stderr, "error: choose a project with -project; available:", names(ws))
		return 2
	}
	if err := checkEnv(ws, *envName); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	if p.Source == "" {
		fmt.Fprintf(stderr, "error: project %q has no WSDL, so there is nothing to mock\n", p.Name)
		return 2
	}
	if p.SourceReview {
		fmt.Fprintln(stderr, "error:", suite.ErrSourceReview)
		return 2
	}
	services, err := mock.Services(p.ID, p.Mock, p.Mocks)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	if *only != "" {
		all := []string{}
		var picked []mock.Service
		for _, m := range services {
			all = append(all, strconv.Quote(m.Name))
			if m.Name == *only || m.ID == p.ID+"/"+*only {
				picked = append(picked, m)
			}
		}
		if len(picked) != 1 {
			fmt.Fprintf(stderr, "error: %d mock services of %q are called %q; it has: %s\n", len(picked), p.Name, *only, strings.Join(all, ", "))
			return 2
		}
		services = picked
	}
	if len(services) > 1 && (*port >= 0 || *path != "") {
		fmt.Fprintf(stderr, "error: project %q has %d mock services: choose one with -mock to set its port or path\n", p.Name, len(services))
		return 2
	}
	vars := map[string]string{}
	if e := ws.Env(*envName); e != nil {
		vars = e.Vars
	}
	client, err := suite.TargetFor(ws, p, &suite.SavedRequest{}).Conn.Client(vars)
	if err != nil {
		fmt.Fprintln(stderr, "error: connection profile:", err)
		return 2
	}
	d, err := wsdl.Load(suite.Substitute(p.Source, vars), client)
	if err != nil {
		fmt.Fprintln(stderr, "error: load WSDL:", err)
		return 1
	}
	pub := &wsdl.Publisher{}
	mg := mock.NewManager()
	defer mg.StopAll()
	for _, m := range services {
		cfg, err := mock.FromProject(m.ID, m.Settings, d)
		if err != nil {
			fmt.Fprintf(stderr, "error: %s: %v\n", m.Name, err)
			return 2
		}
		cfg.Name = m.Name
		cfg.WSDL = func() (*wsdl.Published, error) {
			return pub.Get(suite.Substitute(p.Source, vars), func() (*http.Client, error) { return client, nil })
		}
		if *bind != "" {
			cfg.Bind = *bind
		}
		if *port >= 0 {
			cfg.Port = *port
		}
		if *path != "" {
			cfg.Path = *path
		}
		st, err := mg.Start(cfg)
		if err != nil {
			fmt.Fprintf(stderr, "error: start mock: %s: %v\n", m.Name, err)
			return 1
		}
		of := strconv.Quote(p.Name)
		if len(services) > 1 || *only != "" {
			of += ", " + strconv.Quote(m.Name) + ","
		}
		fmt.Fprintf(stdout, "Mock of %s listening on %s (%d operations). Ctrl+C stops it.\n", of, st.URL, len(cfg.Routes))
		for _, rt := range cfg.Routes {
			fmt.Fprintf(stdout, "  %-40s %d response(s), %s\n", rt.OpKey, len(rt.Responses), map[bool]string{true: "round-robin", false: "first match"}[rt.Dispatch == "sequence"])
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			fmt.Fprintln(stdout, "stopped")
			return 0
		case <-tick.C:
			for _, m := range services {
				from := ""
				if len(services) > 1 {
					from = " [" + m.Name + "]"
				}
				for _, e := range mg.Log(m.ID, true) {
					if *quiet {
						continue
					}
					op := e.Operation
					if op == "" {
						op = "(no matching operation)"
					}
					fmt.Fprintf(stdout, "%s%s %s %s → %d %s (%d ms)\n", e.Time, from, e.Remote, op, e.Status, e.Response, e.DurationMs)
				}
			}
		}
	}
}
