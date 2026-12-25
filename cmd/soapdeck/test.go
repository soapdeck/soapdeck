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

	"github.com/soapdeck/soapdeck/internal/projfile"
	"github.com/soapdeck/soapdeck/internal/suite"
)

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// runTests implements `soapdeck test`: run a suite headlessly (for CI). Exit code 1 on failures, 2 on usage errors.
func runTests(args []string) int {
	fs := flag.NewFlagSet("test", flag.ExitOnError)
	wsPath := fs.String("workspace", "", "workspace: the SoapDeck data folder's workspace.json, or a project folder / .soapdeck.json file (default: <config dir>/soapdeck/workspace.json)")
	project := fs.String("project", "", "project name or id (default: the only project)")
	suiteName := fs.String("suite", "", "test suite name or id (default: the only suite)")
	caseName := fs.String("case", "", "run only this test case")
	envName := fs.String("env", "", "environment name or id (default: the active one)")
	junit := fs.String("junit", "", "write a JUnit XML report to this file")
	jsonOut := fs.String("json", "", "write the full JSON result to this file")
	verbose := fs.Bool("v", false, "print assertion details for passing steps too")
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
	var su *suite.Suite
	if *suiteName == "" && len(p.Suites) == 1 {
		su = &p.Suites[0]
	} else {
		su = p.Suite(*suiteName)
	}
	if su == nil {
		var n []string
		for _, s := range p.Suites {
			n = append(n, s.Name)
		}
		fmt.Fprintf(stderr, "error: choose a test suite with -suite; available in %q: %s\n", p.Name, strings.Join(n, ", "))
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

	fmt.Fprintf(stdout, "Suite %q (project %q)\n", su.Name, p.Name)
	res, err := suite.Run(ctx, ws, p.ID, su.ID, suite.Options{EnvID: *envName, Vars: vmap, CaseID: *caseName, Emit: func(ev suite.Event) {
		switch ev.Type {
		case "caseStart":
			title := ev.Case
			if ev.Iteration > 0 {
				title += fmt.Sprintf(" [row %d]", ev.Iteration)
			}
			fmt.Fprintln(stdout, "\n▸ "+title)
		case "step":
			s := ev.Step
			icon := map[string]string{"pass": "✔", "fail": "✘", "error": "!", "skipped": "-"}[s.Status]
			fmt.Fprintf(stdout, "  %s %-40s %5d ms", icon, s.Name, s.DurationMs)
			if s.HTTPStatus > 0 {
				fmt.Fprintf(stdout, "  HTTP %d", s.HTTPStatus)
			}
			fmt.Fprintln(stdout)
			if s.Error != "" {
				fmt.Fprintln(stdout, "      error:", s.Error)
			}
			for _, a := range s.Assertions {
				if !a.Pass || *verbose {
					mark := "✔"
					if !a.Pass {
						mark = "✘"
					}
					fmt.Fprintf(stdout, "      %s %s — %s\n", mark, a.Label(), a.Message)
				}
			}
			for _, l := range s.Log { // log() output of script steps and setup/teardown scripts
				fmt.Fprintln(stdout, "      │ "+l)
			}
		}
	}})
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	fmt.Fprintf(stdout, "\n%d steps: %d passed, %d failed, %d errors, %d skipped in %.2fs\n", res.Steps, res.Passed, res.Failed, res.Errors, res.Skipped, float64(res.DurationMs)/1000)
	if *junit != "" {
		if err := os.WriteFile(*junit, []byte(suite.JUnit(res)), 0o644); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 2
		}
	}
	if *jsonOut != "" {
		b, _ := json.MarshalIndent(res, "", "  ")
		if err := os.WriteFile(*jsonOut, b, 0o644); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 2
		}
	}
	if ctx.Err() != nil {
		fmt.Fprintln(stderr, "error: stopped before the suite was done")
		return 1
	}
	if !res.OK() {
		return 1
	}
	return 0
}

// checkEnv refuses an environment that does not exist. Running without it would call whatever server the
// project's own variables name.
func checkEnv(ws *suite.Workspace, name string) error {
	if name == "" || ws.Env(name) != nil {
		return nil
	}
	if len(ws.Envs) == 0 {
		return fmt.Errorf("environment %q not found: project folders and files do not include environments. Leave out -env; soapdeck test and load take values with -var name=value", name)
	}
	var n []string
	for _, e := range ws.Envs {
		n = append(n, e.Name)
	}
	return fmt.Errorf("environment %q not found; available: %s", name, strings.Join(n, ", "))
}

func pickProject(ws *suite.Workspace, name string) *suite.Project {
	if name == "" {
		if len(ws.Projects) == 1 {
			return &ws.Projects[0]
		}
		return nil
	}
	return ws.Project(name)
}

func names(ws *suite.Workspace) string {
	var n []string
	for i, p := range ws.Projects {
		if wn := ws.WorkspaceName(&ws.Projects[i]); wn != "" {
			n = append(n, wn+"/"+p.Name)
		} else {
			n = append(n, p.Name)
		}
	}
	return strings.Join(n, ", ")
}
