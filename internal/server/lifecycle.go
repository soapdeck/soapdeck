package server

import (
	"net/http"
	"sync"
	"time"
)

// lifecycleState tracks open UI pages so the desktop shell can exit when its window closes.
// Pages announce themselves with /api/hello (repeated as a heartbeat) and leave with /api/bye.
type lifecycleState struct {
	mu      sync.Mutex
	clients map[string]time.Time
	seen    bool
	onIdle  func()
	timer   *time.Timer
}

const (
	byeGrace    = 4 * time.Second // a reload sends bye then hello again; wait this long before giving up
	clientStale = 3 * time.Minute // a page that stopped sending heartbeats (crash) is dropped
)

// WatchIdle calls onIdle once every page that was connected has gone away. It does nothing until a page has
// connected at least once, so starting the server never exits by itself.
func (s *Server) WatchIdle(onIdle func()) {
	s.life.mu.Lock()
	s.life.onIdle = onIdle
	s.life.mu.Unlock()
	go func() {
		for range time.Tick(10 * time.Second) {
			s.life.reap()
		}
	}()
}

func (l *lifecycleState) hello(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.clients == nil {
		l.clients = map[string]time.Time{}
	}
	l.clients[id] = time.Now()
	l.seen = true
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
}

func (l *lifecycleState) bye(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.clients, id)
	l.checkIdleLocked(byeGrace)
}

func (l *lifecycleState) reap() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for id, t := range l.clients {
		if time.Since(t) > clientStale {
			delete(l.clients, id)
		}
	}
	l.checkIdleLocked(0)
}

func (l *lifecycleState) checkIdleLocked(after time.Duration) {
	if !l.seen || len(l.clients) > 0 || l.onIdle == nil || l.timer != nil {
		return
	}
	cb := l.onIdle
	l.timer = time.AfterFunc(after, func() {
		l.mu.Lock()
		idle := len(l.clients) == 0
		l.mu.Unlock()
		if idle {
			cb()
		}
	})
}

func (s *Server) hello(w http.ResponseWriter, r *http.Request) {
	if id := r.URL.Query().Get("id"); id != "" && len(id) < 64 {
		s.life.hello(id)
	}
	s.revHeader(w) // so that a window notices what another one saved
	w.WriteHeader(http.StatusNoContent)
}

// bye is sent with navigator.sendBeacon, which cannot set headers, so the token travels in the query string.
func (s *Server) bye(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r.URL.Query().Get("token")) {
		jsonErr(w, 401, "missing or bad token")
		return
	}
	if id := r.URL.Query().Get("id"); id != "" && len(id) < 64 {
		s.life.bye(id)
	}
	w.WriteHeader(http.StatusNoContent)
}
