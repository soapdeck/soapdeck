package suite

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

// Listen before sending the trigger: a service may POST before returning its reply.
type callbackInbox struct {
	url      string
	messages chan *soapclient.Response
	srv      *http.Server
}

func listenCallbacks() (*callbackInbox, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	path := "/" + rand.Text()
	host := ln.Addr().String()
	box := &callbackInbox{url: "http://" + host + path, messages: make(chan *soapclient.Response, 8)}
	box.srv = &http.Server{ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Host != host || r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
		if err != nil {
			http.Error(w, "callback body read failed", 413)
			return
		}
		msg := &soapclient.Response{Body: string(data), Status: 202, Headers: map[string]string{}, Fault: soapclient.ParseFault(data)}
		for k, values := range r.Header {
			msg.Headers[k] = strings.Join(values, ", ")
		}
		select {
		case box.messages <- msg:
			w.WriteHeader(http.StatusAccepted)
		default:
			http.Error(w, "callback queue full", 503)
		}
	})}
	go box.srv.Serve(ln)
	return box, nil
}
func (b *callbackInbox) close() { _ = b.srv.Close() }
func (b *callbackInbox) wait(ctx context.Context, ms int) (*soapclient.Response, error) {
	if ms <= 0 {
		ms = 30000
	}
	timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer timer.Stop()
	select {
	case msg := <-b.messages:
		return msg, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, fmt.Errorf("callback timed out after %d ms", ms)
	}
}
