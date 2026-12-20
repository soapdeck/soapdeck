package soapclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// opensslServer runs `openssl s_server` the way IIS behaves with "client certificates: accept/require" on a
// path: the handshake asks for no certificate, and after the HTTP request arrives the server renegotiates
// (TLS 1.2) and asks for one. Go cannot be such a server, so this needs the openssl binary.
type opensslServer struct {
	addr   string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	mu     sync.Mutex
	out    strings.Builder
	events chan string
}

func startOpenSSL(t *testing.T, dir string) *opensslServer {
	t.Helper()
	bin, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("openssl not installed")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	s := &opensslServer{addr: fmt.Sprintf("localhost:%d", port), events: make(chan string, 64)}
	s.cmd = exec.Command(bin, "s_server", "-accept", fmt.Sprint(port), "-tls1_2", "-crlf",
		"-cert", filepath.Join(dir, "srv.crt"), "-key", filepath.Join(dir, "srv.key"),
		"-CAfile", filepath.Join(dir, "ca.crt"), "-verify_return_error")
	s.stdin, _ = s.cmd.StdinPipe()
	stdout, _ := s.cmd.StdoutPipe()
	s.cmd.Stderr = s.cmd.Stdout
	if err := s.cmd.Start(); err != nil {
		t.Skipf("cannot start openssl: %v", err)
	}
	t.Cleanup(func() { _ = s.cmd.Process.Kill(); _, _ = s.cmd.Process.Wait() })
	go func() { // raw reads: the request body has no trailing newline, so line scanning would stall
		buf := make([]byte, 4096)
		for {
			k, err := stdout.Read(buf)
			if k > 0 {
				s.mu.Lock()
				s.out.Write(buf[:k])
				s.mu.Unlock()
				select {
				case s.events <- "":
				default:
				}
			}
			if err != nil {
				return
			}
		}
	}()
	// wait for the listener
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", s.addr); err == nil {
			c.Close()
			// the probe connection makes s_server print an error; drain it
			time.Sleep(200 * time.Millisecond)
			return s
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("openssl s_server did not start:\n%s", s.output())
	return nil
}

func (s *opensslServer) output() string { s.mu.Lock(); defer s.mu.Unlock(); return s.out.String() }

func (s *opensslServer) waitFor(t *testing.T, substr string, d time.Duration) bool {
	t.Helper()
	deadline := time.After(d)
	for {
		if strings.Contains(s.output(), substr) {
			return true
		}
		select {
		case <-s.events:
		case <-deadline:
			return false
		}
	}
}

// serveOne answers one request: renegotiate asking for a client certificate, then send the response.
func (s *opensslServer) serveOne(t *testing.T, body string) {
	if !s.waitFor(t, "</soap:Envelope>", 10*time.Second) {
		t.Errorf("request never reached openssl:\n%s", s.output())
		return
	}
	io.WriteString(s.stdin, "R\n") // s_server: renegotiate and request a client certificate
	time.Sleep(1500 * time.Millisecond)
	io.WriteString(s.stdin, fmt.Sprintf("HTTP/1.1 200 OK\nContent-Type: text/xml\nContent-Length: %d\nConnection: close\n\n%s\n", len(body)+2, body))
}

func TestRenegotiationWithClientCertificateAgainstOpenSSL(t *testing.T) {
	if testing.Short() {
		t.Skip("needs openssl")
	}
	if runtime.GOOS == "windows" {
		t.Skip("openssl s_server buffers its output when piped on Windows; this test runs on Linux and macOS")
	}
	dir := t.TempDir()
	ca := newProbeCA(t, "Reneg Test CA")
	_, srvCrt, srvKey := ca.issue(t, "localhost", true)
	_, cliCrt, cliKey := ca.issue(t, "reneg-client", false)
	for name, data := range map[string]string{"ca.crt": ca.caPEM, "srv.crt": srvCrt, "srv.key": srvKey, "cli.crt": cliCrt, "cli.key": cliKey} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const reply = `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><ok>renegotiated</ok></soap:Body></soap:Envelope>`
	env := `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><ping/></soap:Body></soap:Envelope>`

	// 1. Proof that the server really renegotiates: a client that refuses renegotiation fails.
	{
		s := startOpenSSL(t, dir)
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM([]byte(ca.caPEM))
		plain := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MaxVersion: tls.VersionTLS12}}}
		go s.serveOne(t, reply)
		resp, err := plain.Post("https://"+s.addr+"/", "text/xml", strings.NewReader(env))
		if err == nil {
			resp.Body.Close()
			t.Skipf("this openssl did not renegotiate (status %s); cannot test", resp.Status)
		}
		if !strings.Contains(err.Error(), "renegotiation") {
			t.Logf("refusing client failed with: %v", err)
		}
	}

	// 2. SoapDeck's client renegotiates and presents its certificate.
	s := startOpenSSL(t, dir)
	go s.serveOne(t, reply)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp, err := Send(ctx, Request{
		Endpoint: "https://" + s.addr + "/", SOAPVersion: "1.1", Body: env,
		TLS: TLSConfig{CAPEM: ca.caPEM, ClientCertPEM: cliCrt, ClientKeyPEM: cliKey, MinVersion: "1.2"},
	})
	if err != nil {
		t.Fatalf("send through a renegotiating server: %v\n--- openssl ---\n%s", err, s.output())
	}
	if resp.Status != 200 || !strings.Contains(resp.Body, "renegotiated") {
		t.Fatalf("unexpected response %d: %s", resp.Status, resp.Body)
	}
	if !strings.Contains(s.output(), "reneg-client") {
		t.Errorf("openssl never saw the client certificate after renegotiation:\n%s", s.output())
	}
}
