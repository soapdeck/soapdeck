package soapclient

import (
	"bufio"
	"context"
	"encoding/base64"
	le "encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// ntlmServer logs in connections like IIS: the second half of a login only counts on the connection of the first.
type ntlmServer struct {
	url           string
	wrong         bool                                  // no login is good enough
	first         func(n int32, r *http.Request) string // what happens to the connection of the nth challenge: "", close or early
	firsts, lasts atomic.Int32                          // halves that came in
	messages      atomic.Int32                          // messages a login was good for
}

func (s *ntlmServer) start(t *testing.T) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s.url = "http://" + ln.Addr().String()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.(*net.TCPConn).SetReadBuffer(256 << 10)
			go s.serve(c)
		}
	}()
}

func ntlmChallenge() []byte {
	chal := make([]byte, 52)
	copy(chal, "NTLMSSP\x00")
	chal[8] = 2
	le.LittleEndian.PutUint32(chal[20:], 0x00880205)
	le.LittleEndian.PutUint16(chal[40:], 4)
	le.LittleEndian.PutUint16(chal[42:], 4)
	le.LittleEndian.PutUint32(chal[44:], 48)
	return chal
}

func (s *ntlmServer) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	chal := ntlmChallenge()
	const env = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`
	waiting := false
	for br := bufio.NewReader(c); ; {
		r, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.Header.Get("Authorization"), "NTLM "))
		if len(raw) > 8 && raw[8] == 1 {
			how := ""
			if n := s.firsts.Add(1); s.first != nil {
				how = s.first(n, r)
			}
			if how != "early" {
				_, _ = io.Copy(io.Discard, r.Body)
			}
			extra := ""
			if how == "close" {
				extra = "Connection: close\r\n"
			}
			_, _ = fmt.Fprintf(c, "HTTP/1.1 401 Unauthorized\r\nWWW-Authenticate: NTLM %s\r\n%sContent-Length: 0\r\n\r\n", base64.StdEncoding.EncodeToString(chal), extra)
			if how == "close" {
				return
			}
			if how == "early" { // the client is still sending
				time.Sleep(200 * time.Millisecond)
				_, _ = io.Copy(io.Discard, r.Body)
			}
			waiting = true
			continue
		}
		body, _ := io.ReadAll(r.Body)
		s.lasts.Add(1)
		if !waiting || s.wrong {
			_, _ = io.WriteString(c, "HTTP/1.1 401 Unauthorized\r\nWWW-Authenticate: NTLM\r\nContent-Length: 0\r\n\r\n")
			continue
		}
		waiting = false
		if len(body) > 0 {
			s.messages.Add(1)
		}
		_, _ = fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Type: text/xml\r\nContent-Length: %d\r\n\r\n%s", len(env), env)
	}
}

func (s *ntlmServer) send(t *testing.T, body string) int {
	t.Helper()
	res, err := Send(context.Background(), Request{Endpoint: s.url, Body: body, TimeoutSec: 10, Auth: Auth{Type: "ntlm", Username: `CORP\ann`, Password: "x"}})
	if err != nil {
		t.Fatal(err)
	}
	return res.Status
}

// The login was refused when its connection was lost between the two halves.
func TestNTLMLoginStartsAgainOnAnotherConnection(t *testing.T) {
	s := &ntlmServer{first: func(n int32, _ *http.Request) string {
		if n == 1 {
			return "close"
		}
		return ""
	}}
	s.start(t)
	if got := s.send(t, "<a/>"); got != 200 || s.messages.Load() != 1 {
		t.Errorf("status %d, %d messages", got, s.messages.Load())
	}
}

// A server need not read a message it is going to refuse. net/http gives up such a connection, every time.
func TestNTLMLoginWithALargeMessage(t *testing.T) {
	s := &ntlmServer{first: func(_ int32, r *http.Request) string {
		if r.ContentLength > 0 {
			return "early"
		}
		return ""
	}}
	s.start(t)
	if got := s.send(t, "<a>"+strings.Repeat("x", 16<<20)+"</a>"); got != 200 || s.messages.Load() != 1 {
		t.Errorf("status %d, %d messages", got, s.messages.Load())
	}
}

// Too many wrong passwords lock an account, so one that was looked at is not sent again.
func TestNTLMWrongPasswordIsSentOnce(t *testing.T) {
	s := &ntlmServer{wrong: true}
	s.start(t)
	if got := s.send(t, "<a/>"); got != 401 || s.lasts.Load() != 1 {
		t.Errorf("status %d, %d logins", got, s.lasts.Load())
	}
}

// A server that loses every connection ends in its 401, not in a loop.
func TestNTLMLoginDoesNotGoOnForever(t *testing.T) {
	s := &ntlmServer{first: func(int32, *http.Request) string { return "close" }}
	s.start(t)
	if got := s.send(t, "<a/>"); got != 401 || s.firsts.Load() > 2 {
		t.Errorf("status %d, %d logins", got, s.firsts.Load())
	}
}

// The message still goes out when the server needs no login the second time.
func TestNTLMNoLoginNeededAfterAll(t *testing.T) {
	var got []string
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		n++
		if n > 2 {
			got = append(got, string(b))
			_, _ = io.WriteString(w, "<a/>")
			return
		}
		w.Header().Set("Connection", "close")
		w.Header().Set("WWW-Authenticate", "NTLM "+base64.StdEncoding.EncodeToString(ntlmChallenge()))
		w.WriteHeader(401)
	}))
	defer srv.Close()
	s := &ntlmServer{url: srv.URL}
	if st := s.send(t, "<b/>"); st != 200 || len(got) != 2 || got[0] != "" || got[1] != "<b/>" {
		t.Errorf("status %d, messages %q", st, got)
	}
}
