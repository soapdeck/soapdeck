package loadtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/soapdeck/soapdeck/internal/suite"
)

func TestLoadCaseSessionIsolation(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		user := r.URL.Query().Get("u")
		cookie, err := r.Cookie("client")
		if r.URL.Path == "/login" {
			if err == nil {
				t.Error("session leaked between runs")
			}
			http.SetCookie(w, &http.Cookie{Name: "client", Value: user, Path: "/"})
		} else if err != nil || cookie.Value != user || user == "" {
			http.Error(w, "session missing", 401)
		}
	}))
	defer srv.Close()
	cs := suite.Case{ID: "checkout", KeepSession: true, Steps: []suite.Step{{Type: "request", RequestID: "login"}, {Type: "request", Name: "basket", RequestID: "basket"}}}
	ws := suite.Workspace{Projects: []suite.Project{{ID: "project", Requests: []suite.SavedRequest{{ID: "login", Endpoint: srv.URL + "/login?u=${_user}"}, {ID: "basket", Endpoint: srv.URL + "/basket?u=${_user}", Assertions: []suite.Assertion{{Type: "status", Value: "200"}}}}, Suites: []suite.Suite{{ID: "suite", Cases: []suite.Case{cs}}}}}}
	cfg := Config{SuiteID: "suite", CaseID: "checkout", Users: 3, MaxRequests: 6}
	res, err := Run(context.Background(), &ws, "project", "", nil, "", cfg, nil)
	if err != nil || res.Requests != 6 || res.Errors != 0 || calls.Load() != 12 {
		t.Fatalf("%+v %v", res, err)
	}
	ws.Projects[0].Suites[0].Cases[0].KeepSession = false
	res, err = Run(context.Background(), &ws, "project", "", nil, "", cfg, nil)
	if err != nil || res.Errors != 6 {
		t.Fatalf("missing cookies: %+v %v", res, err)
	}
}
