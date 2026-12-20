package server

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestLifecycleIdle(t *testing.T) {
	var fired atomic.Int32
	l := &lifecycleState{onIdle: func() { fired.Add(1) }}

	// never fires before any page connected
	l.reap()
	time.Sleep(50 * time.Millisecond)
	if fired.Load() != 0 {
		t.Fatal("must not fire before a page has connected")
	}

	// reload: bye then hello within the grace period keeps the app alive
	l.hello("a")
	l.bye("a")
	l.hello("b")
	time.Sleep(byeGrace + 500*time.Millisecond)
	if fired.Load() != 0 {
		t.Fatal("a reloaded page must keep the app running")
	}

	// closing the last page fires once, after the grace period
	l.bye("b")
	time.Sleep(byeGrace / 2)
	if fired.Load() != 0 {
		t.Fatal("must wait for the grace period")
	}
	time.Sleep(byeGrace/2 + 700*time.Millisecond)
	if fired.Load() != 1 {
		t.Fatalf("expected exactly one idle callback, got %d", fired.Load())
	}

	// two pages: closing one is not idle
	l2 := &lifecycleState{onIdle: func() { fired.Add(10) }}
	l2.hello("x")
	l2.hello("y")
	l2.bye("x")
	time.Sleep(byeGrace + 500*time.Millisecond)
	if fired.Load() != 1 {
		t.Fatal("one page still open")
	}
}

func TestLifecycleEndpoints(t *testing.T) {
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := s.Handler()
	do := func(path, token string, hdr bool) int {
		r := httptest.NewRequest("POST", "http://127.0.0.1"+path, nil)
		if hdr {
			r.Header.Set("X-SoapDeck-Token", token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := do("/api/hello?id=p1", "bad", true); c != http.StatusUnauthorized {
		t.Errorf("hello without a valid header token: %d", c)
	}
	if c := do("/api/hello?id=p1", "tok", true); c != http.StatusNoContent {
		t.Errorf("hello: %d", c)
	}
	if len(s.life.clients) != 1 {
		t.Errorf("clients: %v", s.life.clients)
	}
	if c := do("/api/bye?id=p1&token=wrong", "", false); c != http.StatusUnauthorized {
		t.Errorf("bye with a bad token: %d", c)
	}
	if len(s.life.clients) != 1 {
		t.Error("an unauthenticated bye must not remove a client")
	}
	if c := do("/api/bye?id=p1&token=tok", "", false); c != http.StatusNoContent || len(s.life.clients) != 0 {
		t.Errorf("bye: %d %v", c, s.life.clients)
	}
}
