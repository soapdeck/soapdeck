package soapclient

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReliableSequence(t *testing.T) {
	const env = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:r="` + rmNS + `"><s:Header>%s</s:Header><s:Body>%s</s:Body></s:Envelope>`
	for _, id := range []string{"seq", "different"} {
		var count atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			body := string(b)
			header, reply := "", ""
			switch count.Add(1) {
			case 1:
				if !strings.Contains(body, "<r:CreateSequence>") || !strings.Contains(body, "/anonymous") {
					t.Error(body)
				}
				reply = `<r:CreateSequenceResponse><r:Identifier>seq</r:Identifier></r:CreateSequenceResponse>`
			case 2:
				if !strings.Contains(body, "<r:MessageNumber>1</r:MessageNumber>") || !strings.Contains(body, "<r:AckRequested") || !strings.Contains(body, "<PlaceOrder/>") {
					t.Error(body)
				}
				header = `<r:SequenceAcknowledgement><r:Identifier>` + id + `</r:Identifier><r:AcknowledgementRange Lower="1" Upper="1"/></r:SequenceAcknowledgement>`
				reply = `<OrderId>42</OrderId>`
			case 3:
				if !strings.Contains(body, "<r:TerminateSequence>") {
					t.Error(body)
				}
				reply = `<r:TerminateSequenceResponse><r:Identifier>seq</r:Identifier></r:TerminateSequenceResponse>`
			}
			fmt.Fprintf(w, env, header, reply)
		}))
		defer srv.Close()
		res, err := Send(context.Background(), Request{Endpoint: srv.URL, Action: "urn:order", Body: fmt.Sprintf(env, "", "<PlaceOrder/>"), Security: Security{Reliable: true}})
		if count.Load() != 3 {
			t.Fatalf("got %d calls: %v", count.Load(), err)
		}
		if id == "seq" && (err != nil || !strings.Contains(res.Body, "<OrderId>42")) {
			t.Fatalf("order: %v %v", res, err)
		}
		if id != "seq" && (err == nil || !strings.Contains(err.Error(), "uncertain")) {
			t.Fatalf("wrong ack: %v", err)
		}
	}
}

func TestKerberosRequiresConfig(t *testing.T) {
	t.Setenv("KRB5_CONFIG", t.TempDir()+"/missing.conf")
	_, err := Send(context.Background(), Request{Endpoint: "http://127.0.0.1:1/", Auth: Auth{Type: "kerberos", Username: "user", Password: "dummy"}})
	if err == nil || !strings.Contains(err.Error(), "KRB5_CONFIG") {
		t.Fatalf("unexpected fallback: %v", err)
	}
}
