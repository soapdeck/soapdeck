package suite

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/soapdeck/soapdeck/internal/query"
	"github.com/soapdeck/soapdeck/internal/soapclient"
)

type caseFlow struct {
	suite          *Suite
	active         map[*Case]bool
	remaining      int
	check          func(string) error
	jar            http.CookieJar
	requestTimeout int
	clients        *soapclient.Clients
}

func branchTarget(st *Step, c *Case, vars, bodies map[string]string) (int, error) {
	if len(st.Branches) == 0 {
		return -1, fmt.Errorf("no conditions configured")
	}
	for _, b := range st.Branches {
		if b.Mode == "xpath" && b.XPath == "" {
			return -1, fmt.Errorf("enter an XPath condition")
		}
		if b.XPath != "" {
			xml, ok := bodies[b.Source]
			if !ok {
				return -1, fmt.Errorf("no response for %q", b.Source)
			}
			value, err := query.Eval(xml, Substitute(b.XPath, vars), "xpath")
			if err != nil {
				return -1, err
			}
			if value != "true" && value != "1" {
				continue
			}
		} else if Substitute(b.Left, vars) != Substitute(b.Right, vars) {
			continue
		}
		if b.Target != "" {
			for j, s := range c.Steps {
				if s.ID == b.Target || s.Name == b.Target {
					return j, nil
				}
			}
		}
		return -1, fmt.Errorf("missing jump target %q", b.Target)
	}
	return -1, nil
}

func (flow *caseFlow) call(ctx context.Context, ws *Workspace, p *Project, st *Step, vars map[string]string) (sr StepResult) {
	start := time.Now()
	defer func() { sr.DurationMs = time.Since(start).Milliseconds() }()
	sr = StepResult{Name: stepName(st, p), Type: "call", Status: "error"}
	for i := range flow.suite.Cases {
		c := &flow.suite.Cases[i]
		if st.CaseID == "" || (c.ID != st.CaseID && c.Name != st.CaseID) {
			continue
		}
		sr.Name += " · " + c.Name
		if flow.active[c] || len(flow.active) >= 32 {
			sr.Error = "recursive or excessively nested test case: " + c.Name
			return sr
		}
		rows, err := parseCSV(c.Data)
		if err != nil {
			sr.Error = err.Error()
			return sr
		}
		for j, row := range rows {
			if ctx.Err() != nil {
				sr.Error = ctx.Err().Error()
				return sr
			}
			iter := 0
			if row != nil {
				iter = j + 1
			}
			local := Merge(vars, row)
			local["_case"], local["_iteration"] = c.Name, fmt.Sprint(iter)
			for _, v := range st.Set {
				local[v.K] = Substitute(v.V, vars)
			}
			cr := flow.runCase(ctx, ws, p, c, iter, row, local, func(Event) {})
			for _, child := range cr.Steps {
				sr.BytesIn += child.BytesIn
				if child.HTTPStatus != 0 {
					sr.HTTPStatus = child.HTTPStatus
				}
				if child.Status == "fail" || child.Status == "error" {
					sr.Status = child.Status
					sr.Error = fmt.Sprintf("%s: %s %s", child.Name, child.Status, child.Error)
					sr.Assertions = child.Assertions
					sr.Response = child.Response
					return sr
				}
			}
		}
		sr.Status = "pass"
		return sr
	}
	sr.Error = fmt.Sprintf("test case %q not found in this suite", st.CaseID)
	return sr
}
