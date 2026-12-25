package server

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/soapdeck/soapdeck/internal/jsonx"
	"github.com/soapdeck/soapdeck/internal/secrets"
	"github.com/soapdeck/soapdeck/internal/soapclient"
	"github.com/soapdeck/soapdeck/internal/store"
)

type recorder struct {
	sync.Mutex
	server *http.Server
	status monitorStatus
}
type monitorStatus struct {
	Target string `json:"target"`
	URL    string `json:"url"`
	Count  int    `json:"count"`
	Error  string `json:"error,omitempty"`
}

func (m *recorder) stop() {
	m.Lock()
	old := m.server
	m.server = nil
	m.status = monitorStatus{}
	m.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

func (s *Server) httpMonitor(w http.ResponseWriter, r *http.Request) {
	m := &s.monitor
	switch r.Method {
	case http.MethodDelete:
		m.stop()
	case http.MethodGet:
	case http.MethodPost:
		var in monitorStatus
		if err := jsonx.Decode(http.MaxBytesReader(w, r.Body, 16384), &in); err != nil {
			jsonErr(w, 400, "enter an upstream URL")
			return
		}
		if err := m.start(in.Target, s.DB); err != nil {
			jsonErr(w, 400, err.Error())
			return
		}
	default:
		jsonErr(w, 405, "method not allowed")
		return
	}
	m.Lock()
	status := m.status
	m.Unlock()
	jsonOut(w, status)
}

// Only forward POSTs to one configured endpoint. The URL is a per-session capability.
func (m *recorder) start(target string, db *store.DB) error {
	u, err := url.Parse(target)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("enter an HTTP(S) endpoint without credentials or fragment")
	}
	m.Lock()
	defer m.Unlock()
	if m.server != nil {
		return fmt.Errorf("stop the running monitor first")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	path := "/" + rand.Text()
	host := ln.Addr().String()
	m.status = monitorStatus{Target: target, URL: "http://" + host + path}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 60 * time.Second, WriteTimeout: 120 * time.Second, IdleTimeout: 30 * time.Second}
	m.server = srv
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Host != host || r.URL.Path != path || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		start := time.Now()
		req, resp := &capture{}, &capture{}
		e := store.Entry{RequestName: "HTTP monitor", Endpoint: target, Action: strings.Trim(r.Header.Get("SOAPAction"), `"`), ReqHeaders: monitorHeaders(r.Header)}
		e.SOAPVersion = "1.1"
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/soap+xml") {
			e.SOAPVersion = "1.2"
		}
		ctx, cancel := context.WithTimeout(r.Context(), 115*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		r.Body = teeCapture(r.Body, req)
		proxy := httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) {
			dest := *u
			p.Out.URL = &dest
			p.Out.Host = u.Host
			p.Out.Header.Del("Accept-Encoding")
			p.Out.Header.Del("X-SoapDeck-Token")
			if v := p.Out.Header.Values("SOAPAction"); len(v) > 0 { // under the name that SOAP 1.1 gives it
				p.Out.Header.Del("SOAPAction")
				p.Out.Header["SOAPAction"] = v
			}
		},
			ModifyResponse: func(res *http.Response) error {
				e.Status = res.StatusCode
				e.RespHeaders = monitorHeaders(res.Header)
				res.Body = teeCapture(res.Body, resp)
				return nil
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
				e.Error = err.Error()
				e.Status = 502
				http.Error(w, "monitor upstream failed", 502)
			}}
		proxy.ServeHTTP(w, r)
		e.DurationMs = time.Since(start).Milliseconds()
		e.ReqBody = req.String()
		e.RespBody = resp.String()
		e.Fault = soapclient.ParseFault([]byte(e.RespBody)) != nil
		err := db.AddHistory(e)
		m.Lock()
		defer m.Unlock()
		if m.server == srv {
			if err != nil {
				m.status.Error = err.Error()
			} else {
				m.status.Count++
			}
		}
	})
	go srv.Serve(ln)
	return nil
}

func monitorHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for k, v := range h {
		if !secrets.IsSecretHeader(k) && !strings.EqualFold(k, "X-SoapDeck-Token") {
			out[k] = strings.Join(v, ", ")
		}
	}
	return out
}

// Keep one byte beyond history's limit so its truncation flag is set. The peer
// still receives the complete stream, including large attachments.
type capture struct {
	b  strings.Builder
	mu sync.Mutex
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	const limit = 2<<20 + 1
	if n := limit - c.b.Len(); n > 0 {
		c.b.Write(p[:min(n, len(p))])
	}
	return len(p), nil
}
func (c *capture) String() string { c.mu.Lock(); defer c.mu.Unlock(); return c.b.String() }
func teeCapture(body io.ReadCloser, c *capture) io.ReadCloser {
	return struct {
		io.Reader
		io.Closer
	}{io.TeeReader(body, c), body}
}
