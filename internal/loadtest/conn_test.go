package loadtest

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soapdeck/soapdeck/internal/soapclient"
	"github.com/soapdeck/soapdeck/internal/suite"
)

func oneCase(requests ...suite.SavedRequest) *suite.Workspace {
	c := suite.Case{ID: "c", Name: "C"}
	for _, r := range requests {
		c.Steps = append(c.Steps, suite.Step{ID: "s" + r.ID, Type: "request", RequestID: r.ID})
	}
	return &suite.Workspace{Projects: []suite.Project{{ID: "p", Name: "P", Requests: requests, Suites: []suite.Suite{{ID: "su", Name: "S", Cases: []suite.Case{c}}}}}}
}

// A new connection for every request measures the handshake, and runs a computer out of ports in a long test.
func TestLoadCaseReusesConnections(t *testing.T) {
	var opened atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	ws := oneCase(suite.SavedRequest{ID: "a", Endpoint: srv.URL, Body: "<a/>"}, suite.SavedRequest{ID: "b", Endpoint: srv.URL, Body: "<b/>", Transport: soapclient.RequestOptions{TimeoutSec: 5}})
	res, err := Run(context.Background(), ws, "p", "", nil, "", Config{SuiteID: "su", CaseID: "c", Users: 4, MaxRequests: 100}, nil)
	if err != nil || res.Requests != 100 || res.Errors != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if n := opened.Load(); n > 8 { // a user has one per kind of connection
		t.Errorf("%d connections for 200 requests of 4 users", n)
	}
}

// NTLM logs in a connection, not a request: with several users, both halves of a login must stay on the same one.
func TestLoadNTLMUsersKeepTheirConnection(t *testing.T) {
	var mu sync.Mutex
	waiting := map[string]bool{}
	var opened atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.Header.Get("Authorization"), "NTLM "))
		if len(raw) < 12 {
			w.WriteHeader(400)
			return
		}
		mu.Lock()
		was := waiting[r.RemoteAddr]
		waiting[r.RemoteAddr] = raw[8] == 1
		mu.Unlock()
		if raw[8] == 1 {
			c := make([]byte, 52)
			copy(c, "NTLMSSP\x00")
			c[8] = 2
			binary.LittleEndian.PutUint32(c[20:], 0x00880205)
			binary.LittleEndian.PutUint16(c[40:], 4)
			binary.LittleEndian.PutUint16(c[42:], 4)
			binary.LittleEndian.PutUint32(c[44:], 48)
			w.Header().Set("WWW-Authenticate", "NTLM "+base64.StdEncoding.EncodeToString(c))
			w.WriteHeader(401)
			return
		}
		if !was {
			w.WriteHeader(401)
			return
		}
		time.Sleep(time.Millisecond)
		_, _ = fmt.Fprint(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	r := suite.SavedRequest{ID: "a", Name: "A", Endpoint: srv.URL, Body: "<a/>", Auth: soapclient.Auth{Type: "ntlm", Username: `CORP\ann`, Password: "x"}}
	for _, cfg := range []Config{{Users: 16, MaxRequests: 1500}, {Users: 16, MaxRequests: 1500, SuiteID: "su", CaseID: "c"}} {
		opened.Store(0)
		id := "a"
		if cfg.CaseID != "" {
			id = ""
		}
		ws := oneCase(r)
		ws.Projects[0].Requests[0].Assertions = []suite.Assertion{{Type: "status", Value: "200"}}
		res, err := Run(context.Background(), ws, "p", id, nil, "", cfg, nil)
		if err != nil || res.Requests != 1500 || res.Errors != 0 {
			t.Errorf("%+v %v", res, err)
		}
		if n := opened.Load(); n > 24 { // net/http gives one up now and then on a busy computer
			t.Errorf("%d connections for 16 users", n)
		}
	}
}
