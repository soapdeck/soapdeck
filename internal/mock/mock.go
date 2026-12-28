// Package mock runs SOAP mock services (optionally over TLS / mutual TLS) from per-operation canned responses.
package mock

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/soapdeck/soapdeck/internal/query"
	"github.com/soapdeck/soapdeck/internal/soapclient"
	"github.com/soapdeck/soapdeck/internal/wsdl"
	"github.com/soapdeck/soapdeck/internal/xmldom"
)

const (
	env11 = "http://schemas.xmlsoap.org/soap/envelope/"
	env12 = "http://www.w3.org/2003/05/soap-envelope"
)

type TLSOptions struct {
	Enabled           bool   `json:"enabled"`
	CertFile          string `json:"certFile,omitempty"` // empty cert => self-signed
	KeyFile           string `json:"keyFile,omitempty"`
	CertPEM           string `json:"certPem,omitempty"`
	KeyPEM            string `json:"keyPem,omitempty"`
	KeyPassword       string `json:"keyPassword,omitempty"` // for an encrypted PEM private key
	RequireClientCert bool   `json:"requireClientCert"`
	ClientCAFile      string `json:"clientCaFile,omitempty"`
	ClientCAPEM       string `json:"clientCaPem,omitempty"`
}

type Response struct {
	Name       string            `json:"name"`
	Body       string            `json:"body"`
	Status     int               `json:"status"`
	DelayMs    int               `json:"delayMs"`
	MatchType  string            `json:"matchType"` // "" (always) | contains | regex | element
	MatchValue string            `json:"matchValue"`
	Expected   string            `json:"expected,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	// Packaging "mtom" or "swa" sends the reply as a MIME package; attachments are referenced as ${attachment:Name}.
	Packaging   string                  `json:"packaging,omitempty"`
	Attachments []soapclient.Attachment `json:"attachments,omitempty"`
}

type Route struct {
	OpKey           string     `json:"opKey"`
	Action          string     `json:"action"`
	InputNS         string     `json:"inputNs"`
	InputName       string     `json:"inputName"`
	Dispatch        string     `json:"dispatch"` // "match" (first matching response) | "sequence" (round-robin)
	Expression      string     `json:"expression,omitempty"`
	DefaultResponse string     `json:"defaultResponse,omitempty"`
	Responses       []Response `json:"responses"`
}

type Config struct {
	ID string `json:"id"`
	// Project is the id of the project whose WSDL the mock imitates, when ID is not.
	Project string     `json:"project,omitempty"`
	Name    string     `json:"name,omitempty"`
	Bind    string     `json:"bind"` // default 127.0.0.1
	Port    int        `json:"port"` // 0 = pick a free port
	Path    string     `json:"path"` // default "/"
	TLS     TLSOptions `json:"tls"`
	Routes  []Route    `json:"routes"`
	// Sign, when Sign.Sign is true, adds WS-Security (timestamp, signature...) to every XML reply.
	Sign *soapclient.Security `json:"sign,omitempty"`
	// Decrypt, when Enabled, decrypts incoming WS-Security encrypted requests before routing.
	Decrypt *soapclient.DecryptConfig `json:"decrypt,omitempty"`
	// WSDL, when set, gives the WSDL that ?wsdl answers with. It is called for every document a client asks for.
	WSDL func() (*wsdl.Published, error) `json:"-"`
}

type LogEntry struct {
	Time       string                `json:"time"`
	Remote     string                `json:"remote"`
	Path       string                `json:"path"`
	Action     string                `json:"action"`
	Operation  string                `json:"operation"`
	Response   string                `json:"response"`        // name of the response used
	Parts      []soapclient.PartInfo `json:"parts,omitempty"` // attachments received
	Status     int                   `json:"status"`
	ClientCN   string                `json:"clientCn,omitempty"`
	DurationMs int64                 `json:"durationMs"`
	Request    string                `json:"request"`
	Reply      string                `json:"reply"`
}

type Status struct {
	Running       bool   `json:"running"`
	URL           string `json:"url,omitempty"`
	SelfSigned    bool   `json:"selfSigned,omitempty"`
	ServerCertPEM string `json:"serverCertPem,omitempty"`
	Error         string `json:"error,omitempty"`
}

type instance struct {
	mu     sync.Mutex
	cfg    Config
	on     *listener // nil once stopped
	status Status
	log    []LogEntry
	seq    map[string]int
}

type Manager struct {
	starting sync.Mutex // one start or stop at a time
	mu       sync.Mutex
	m        map[string]*instance
}

func NewManager() *Manager { return &Manager{m: map[string]*instance{}} }

// Start launches the mock, or hot-swaps routes if it is already running on the same address/TLS settings.
// Several mocks can share a port, each with its own path, as SoapUI's do.
func (mg *Manager) Start(cfg Config) (Status, error) {
	mg.starting.Lock()
	defer mg.starting.Unlock()
	if cfg.Name == "" {
		cfg.Name = DefaultName
	}
	if cfg.Bind == "" {
		cfg.Bind = "127.0.0.1"
	}
	if cfg.Path == "" {
		cfg.Path = "/"
	}
	if !strings.HasPrefix(cfg.Path, "/") {
		cfg.Path = "/" + cfg.Path
	}
	mg.mu.Lock()
	in := mg.m[cfg.ID]
	mg.mu.Unlock()
	if in != nil {
		if l := in.listener(); l != nil && (cfg.Port == 0 || cfg.Port == l.port) && cfg.Bind == l.bind {
			if err := l.free(cfg.Path, in); err != nil { // it goes on as it was
				return Status{Error: err.Error()}, err
			}
		}
		in.mu.Lock()
		same := in.status.Running && in.cfg.Bind == cfg.Bind && (cfg.Port == 0 || cfg.Port == in.cfg.Port) && tlsKey(in.cfg.TLS) == tlsKey(cfg.TLS)
		if same {
			cfg.Port = in.cfg.Port
			in.cfg = cfg
			in.status.URL = address(cfg)
			st := in.status
			in.mu.Unlock()
			return st, nil
		}
		in.mu.Unlock()
		mg.stop(cfg.ID)
	}
	in = &instance{cfg: cfg, seq: map[string]int{}}
	if l := mg.listenerAt(cfg.Bind, cfg.Port); l != nil {
		err := l.free(cfg.Path, in)
		if err == nil && l.tls != tlsKey(cfg.TLS) {
			err = fmt.Errorf("port %d is used by the mock service %s, which has other HTTPS settings: give this one another port", l.port, l.name())
		}
		if err != nil {
			return Status{Error: err.Error()}, err
		}
		return mg.join(in, l), nil
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(strings.Trim(cfg.Bind, "[]"), strconv.Itoa(cfg.Port)))
	if err != nil {
		return Status{Error: err.Error()}, err
	}
	l := &listener{bind: cfg.Bind, port: ln.Addr().(*net.TCPAddr).Port, tls: tlsKey(cfg.TLS)}
	if cfg.TLS.Enabled {
		tcfg, certPEM, selfSigned, err := buildTLS(cfg.TLS)
		if err != nil {
			ln.Close()
			return Status{Error: err.Error()}, err
		}
		l.selfSigned, l.certPEM = selfSigned, certPEM
		ln = tls.NewListener(ln, tcfg)
	}
	st := mg.join(in, l)
	l.srv = &http.Server{Handler: l, ReadHeaderTimeout: 15 * time.Second}
	go l.srv.Serve(ln)
	return st, nil
}

// join adds a mock to a port and keeps it.
func (mg *Manager) join(in *instance, l *listener) Status {
	in.on, in.cfg.Port = l, l.port
	in.status = Status{Running: true, URL: address(in.cfg), SelfSigned: l.selfSigned, ServerCertPEM: l.certPEM}
	l.mu.Lock()
	l.mocks = append(l.mocks, in)
	l.mu.Unlock()
	mg.mu.Lock()
	mg.m[in.cfg.ID] = in
	mg.mu.Unlock()
	return in.status
}

// listenerAt is the open port that a mock wants to use, if another one opened it.
func (mg *Manager) listenerAt(bind string, port int) *listener {
	mg.mu.Lock()
	defer mg.mu.Unlock()
	for _, in := range mg.m {
		if l := in.listener(); port != 0 && l != nil && l.port == port && l.bind == bind {
			return l
		}
	}
	return nil
}

func (in *instance) listener() *listener {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.on
}

func (in *instance) config() Config {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.cfg
}

// listener is an open port with the mocks on it.
type listener struct {
	bind       string
	port       int
	tls        string // see tlsKey
	srv        *http.Server
	selfSigned bool
	certPEM    string

	mu    sync.Mutex
	mocks []*instance
}

func (l *listener) all() []*instance {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]*instance{}, l.mocks...)
}

func (l *listener) name() string {
	for _, in := range l.all() {
		return strconv.Quote(in.config().Name)
	}
	return ""
}

// free says whether a mock can have a path on this port.
func (l *listener) free(path string, in *instance) error {
	for _, other := range l.all() {
		if c := other.config(); other != in && c.Path == path {
			return fmt.Errorf("the mock service %q already answers at %s: give this one another path or port", c.Name, address(c))
		}
	}
	return nil
}

// leave takes a mock off the port and closes the port after the last one.
func (l *listener) leave(in *instance) {
	l.mu.Lock()
	l.mocks = slices.DeleteFunc(l.mocks, func(x *instance) bool { return x == in })
	left := len(l.mocks)
	l.mu.Unlock()
	if left == 0 {
		_ = l.srv.Close()
	}
}

// ServeHTTP passes a request to the mock with that path, or else to the one that answers at every path.
func (l *listener) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	mocks := l.all()
	if len(mocks) == 0 { // the last one was stopped just now
		http.Error(w, "the mock was stopped", http.StatusServiceUnavailable)
		return
	}
	to, paths := mocks[0], []string{}
	var every, exact *instance
	for _, in := range mocks {
		p := in.config().Path
		paths = append(paths, p)
		if p == r.URL.Path {
			exact = in
		} else if p == "/" {
			every = in
		}
	}
	if exact != nil {
		to = exact
	} else if every != nil {
		to = every
	}
	to.serve(w, r, paths)
}

// address is where a client on this computer finds the mock.
func address(c Config) string {
	scheme, host := "http", c.Bind
	if c.TLS.Enabled {
		scheme = "https"
	}
	if host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	return scheme + "://" + net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(c.Port)) + c.Path
}

func tlsKey(t TLSOptions) string { return fmt.Sprintf("%+v", t) }

func (mg *Manager) Stop(id string) {
	mg.starting.Lock()
	defer mg.starting.Unlock()
	mg.stop(id)
}

func (mg *Manager) stop(id string) {
	mg.mu.Lock()
	in := mg.m[id]
	mg.mu.Unlock()
	if in == nil {
		return
	}
	in.mu.Lock()
	l := in.on
	in.on, in.status.Running = nil, false
	in.mu.Unlock()
	if l != nil {
		l.leave(in)
	}
}

func (mg *Manager) Status(id string) Status {
	mg.mu.Lock()
	in := mg.m[id]
	mg.mu.Unlock()
	if in == nil {
		return Status{}
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.status
}

func (mg *Manager) Log(id string, clear bool) []LogEntry {
	mg.mu.Lock()
	in := mg.m[id]
	mg.mu.Unlock()
	if in == nil {
		return []LogEntry{}
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	out := append([]LogEntry{}, in.log...)
	if clear {
		in.log = nil
	}
	return out
}

func (mg *Manager) StopAll() {
	mg.mu.Lock()
	ids := make([]string, 0, len(mg.m))
	for id := range mg.m {
		ids = append(ids, id)
	}
	mg.mu.Unlock()
	for _, id := range ids {
		mg.Stop(id)
	}
}

func buildTLS(o TLSOptions) (*tls.Config, string, bool, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	var pair tls.Certificate
	var certPEM string
	self := false
	var err error
	switch {
	case o.CertFile != "" || o.CertPEM != "":
		cp, kp := []byte(o.CertPEM), []byte(o.KeyPEM)
		if o.CertFile != "" {
			if cp, err = os.ReadFile(o.CertFile); err != nil {
				return nil, "", false, err
			}
		}
		if o.KeyFile != "" {
			if kp, err = os.ReadFile(o.KeyFile); err != nil {
				return nil, "", false, err
			}
		}
		if len(kp) == 0 {
			kp = cp
		}
		if kp, err = soapclient.UnlockPEM(kp, o.KeyPassword); err != nil {
			return nil, "", false, fmt.Errorf("server key: %w", err)
		}
		if pair, err = tls.X509KeyPair(cp, kp); err != nil {
			return nil, "", false, fmt.Errorf("server certificate/key: %w", err)
		}
		certPEM = string(cp)
	default:
		pair, certPEM, err = selfSigned()
		if err != nil {
			return nil, "", false, err
		}
		self = true
	}
	cfg.Certificates = []tls.Certificate{pair}
	if o.RequireClientCert {
		cfg.ClientAuth = tls.RequireAnyClientCert
		if o.ClientCAFile != "" || o.ClientCAPEM != "" {
			data := []byte(o.ClientCAPEM)
			if o.ClientCAFile != "" {
				b, err := os.ReadFile(o.ClientCAFile)
				if err != nil {
					return nil, "", false, err
				}
				data = append(data, b...)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(data) {
				return nil, "", false, fmt.Errorf("no certificates found in client CA bundle")
			}
			cfg.ClientCAs = pool
			cfg.ClientAuth = tls.RequireAndVerifyClientCert
		}
	}
	return cfg, certPEM, self, nil
}

func selfSigned() (tls.Certificate, string, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "SoapDeck Mock"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}, BasicConstraintsValid: true}
	if h, err := os.Hostname(); err == nil {
		tpl.DNSNames = append(tpl.DNSNames, h)
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	kb, _ := x509.MarshalECPrivateKey(k)
	cp := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	kp := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
	pair, err := tls.X509KeyPair(cp, kp)
	return pair, string(cp), err
}

// ---- request handling ----

// serve answers a request. paths are those of all mocks on the port.
func (in *instance) serve(w http.ResponseWriter, r *http.Request, paths []string) {
	start := time.Now()
	cfg := in.config()
	body, _ := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	envelope, parts, multi := soapclient.ParseMultipart(r.Header.Get("Content-Type"), body)
	if !multi {
		body = soapclient.DecodeText(body, r.Header.Get("Content-Type"))
	}
	entry := LogEntry{Time: start.Format("15:04:05.000"), Remote: r.RemoteAddr, Path: r.URL.Path, Request: clip(string(body))}
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		entry.ClientCN = r.TLS.PeerCertificates[0].Subject.String()
	}
	var finishRaw func(status int, ct string, raw []byte, logText string)
	finish := func(status int, ct, out string) { finishRaw(status, ct, []byte(out), out) }
	finishRaw = func(status int, ct string, raw []byte, logText string) {
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(status)
		_, _ = w.Write(raw)
		entry.Status, entry.Reply, entry.DurationMs = status, clip(logText), time.Since(start).Milliseconds()
		in.mu.Lock()
		in.log = append([]LogEntry{entry}, in.log...)
		if len(in.log) > 200 {
			in.log = in.log[:200]
		}
		in.mu.Unlock()
	}
	if r.Method == http.MethodGet && r.URL.RawQuery == "" {
		finish(200, "text/plain; charset=utf-8", "SoapDeck mock service. POST SOAP requests to this URL. Its WSDL is at "+cfg.Path+"?wsdl.")
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		finish(405, "text/plain", "POST only")
		return
	}
	if cfg.Path != "/" && r.URL.Path != cfg.Path {
		finish(404, "text/plain", "no mock at this path; use "+strings.Join(paths, " or "))
		return
	}
	if r.Method == http.MethodGet {
		text, err := in.wsdl(cfg, r)
		if err != nil { // the log says why; the client may be on another computer
			const answer = "the mock has no such WSDL document"
			finishRaw(404, "text/plain; charset=utf-8", []byte(answer), answer+": "+err.Error())
			return
		}
		finish(200, "text/xml; charset=utf-8", text)
		return
	}
	ver := "1.1"
	if multi {
		entry.Parts = parts
		entry.Request = clip(string(envelope))
		body = soapclient.Inflate(envelope, parts)
	}
	if cfg.Decrypt != nil && cfg.Decrypt.Enabled {
		pt, info, err := soapclient.Decrypt(body, *cfg.Decrypt, soapclient.TLSConfig{})
		if err != nil || (info != nil && info.Encrypted && !info.Success) {
			msg := "mock: cannot decrypt request"
			if err != nil {
				msg += ": " + err.Error()
			}
			finish(500, "text/xml; charset=utf-8", faultXML(ver, "Client", msg))
			return
		}
		body = pt
	}
	var root *xmldom.Node
	if n, err := xmldom.Parse(bytes.NewReader(body)); err == nil {
		root = n
		if n.Space == env12 {
			ver = "1.2"
		}
	}
	action := strings.Trim(r.Header.Get("SOAPAction"), `" `)
	if m := regexp.MustCompile(`action="?([^";]+)"?`).FindStringSubmatch(r.Header.Get("Content-Type")); m != nil && action == "" {
		action = m[1]
	}
	if root != nil && action == "" {
		if h := root.First("Header"); h != nil {
			if a := h.First("Action"); a != nil && strings.Contains(a.Space, "/addressing") {
				action = a.TrimText()
			}
		}
	}
	entry.Action = action
	ct := "text/xml; charset=utf-8"
	if ver == "1.2" {
		ct = "application/soap+xml; charset=utf-8"
	}
	if root == nil {
		finish(400, ct, faultXML(ver, "Client", "request is not well-formed XML"))
		return
	}
	var bns, bname string
	if b := root.First("Body"); b != nil && len(b.Children) > 0 {
		bns, bname = b.Children[0].Space, b.Children[0].Local
	}
	rt := pick(cfg.Routes, bns, bname, action)
	if rt == nil {
		finish(500, ct, faultXML(ver, "Client", fmt.Sprintf("mock: no operation matches {%s}%s (SOAPAction %q)", bns, bname, action)))
		return
	}
	entry.Operation = rt.OpKey
	resp, dispatchErr := in.choose(rt, string(body), root)
	if dispatchErr != nil {
		finish(500, ct, faultXML(ver, "Server", "mock dispatch: "+dispatchErr.Error()))
		return
	}
	if resp == nil {
		finish(500, ct, faultXML(ver, "Server", "mock: operation has no response matching this request"))
		return
	}
	entry.Response = resp.Name
	if resp.DelayMs > 0 {
		time.Sleep(time.Duration(resp.DelayMs) * time.Millisecond)
	}
	st := resp.Status
	if st == 0 {
		st = 200
	}
	if st < 200 || st > 999 { // not a status of a reply: Go would drop the connection
		finish(500, ct, faultXML(ver, "Server", fmt.Sprintf("mock: the response %q has %d as its HTTP status", resp.Name, st)))
		return
	}
	own := ""
	for k, v := range resp.Headers {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "content-type":
			own = v
		case "content-length", "transfer-encoding", "connection": // these describe the reply as it is sent
		default:
			w.Header().Set(k, v)
		}
	}
	out := expand(resp.Body, root)
	if resp.Packaging != "" && strings.HasPrefix(strings.TrimSpace(out), "<") {
		var err error
		if out, err = soapclient.ExpandAttachments(out, resp.Packaging, resp.Attachments); err != nil {
			finish(500, ct, faultXML(ver, "Server", "mock: "+err.Error()))
			return
		}
	}
	if cfg.Sign != nil && (cfg.Sign.Sign || cfg.Sign.Timestamp || cfg.Sign.UsernameToken || cfg.Sign.Encrypt) && strings.HasPrefix(strings.TrimSpace(out), "<") {
		secured, err := soapclient.SecureEnvelope(out, *cfg.Sign, soapclient.TLSConfig{}, action, "")
		if err != nil {
			finish(500, ct, faultXML(ver, "Server", "mock: cannot secure response: "+err.Error()))
			return
		}
		out = secured
	}
	if resp.Packaging != "" && strings.HasPrefix(strings.TrimSpace(out), "<") {
		pk, err := soapclient.Package(out, resp.Packaging, ver, action, resp.Attachments, 0)
		if err != nil {
			finish(500, ct, faultXML(ver, "Server", "mock: "+err.Error()))
			return
		}
		finishRaw(st, pk.ContentType, pk.Body, pk.Root)
		return
	}
	if own == "" {
		finish(st, ct, out)
		return
	}
	finishRaw(st, own, soapclient.EncodeText(out, own), out)
}

// wsdl returns the document of the mock's WSDL that a query such as ?wsdl or ?wsdl=2 asks for.
func (in *instance) wsdl(cfg Config, r *http.Request) (string, error) {
	n := 0
	if name, number, numbered := strings.Cut(r.URL.RawQuery, "="); strings.EqualFold(name, "wsdl") && numbered && number != "" {
		var err error
		if n, err = strconv.Atoi(number); err != nil {
			return "", errors.New("not a number: " + number)
		}
	} else if !strings.EqualFold(name, "wsdl") && !strings.EqualFold(name, "singleWsdl") {
		return "", errors.New("ask for it with ?wsdl")
	}
	if cfg.WSDL == nil {
		return "", errors.New("the mock was started without one")
	}
	pub, err := cfg.WSDL()
	if err != nil {
		return "", err
	}
	scheme := "http://"
	if r.TLS != nil {
		scheme = "https://"
	}
	text, ok := pub.Doc(n, scheme+r.Host+cfg.Path) // the name the client reached it by
	if !ok {
		return "", errors.New("no such document")
	}
	return text, nil
}

func clip(s string) string {
	if len(s) > 256<<10 {
		return s[:256<<10] + "…(truncated)"
	}
	return s
}

func pick(routes []Route, ns, name, action string) *Route {
	if name != "" {
		var first *Route
		for i := range routes {
			if routes[i].InputName == name && (routes[i].InputNS == ns || routes[i].InputNS == "") {
				if routes[i].Action == action && action != "" { // several operations can take the same element
					return &routes[i]
				}
				if first == nil {
					first = &routes[i]
				}
			}
		}
		if first != nil {
			return first
		}
		for i := range routes { // namespace mismatch tolerated if the name is unique
			if routes[i].InputName == name {
				return &routes[i]
			}
		}
	}
	if action != "" {
		for i := range routes {
			if routes[i].Action == action {
				return &routes[i]
			}
		}
	}
	return nil
}

func (in *instance) choose(rt *Route, body string, root *xmldom.Node) (*Response, error) {
	if len(rt.Responses) == 0 {
		return nil, nil
	}
	if rt.Dispatch == "xpath" || rt.Dispatch == "script" {
		name, err := query.Eval(body, rt.Expression, rt.Dispatch)
		if err != nil {
			return nil, err
		}
		var fallback *Response
		for i := range rt.Responses {
			r := &rt.Responses[i]
			if r.Name == name {
				return r, nil
			}
			if r.Name == rt.DefaultResponse {
				fallback = r
			}
		}
		return fallback, nil
	}
	if rt.Dispatch == "sequence" {
		in.mu.Lock()
		i := in.seq[rt.OpKey] % len(rt.Responses)
		in.seq[rt.OpKey]++
		in.mu.Unlock()
		return &rt.Responses[i], nil
	}
	// Conditions come first, wherever they stand: behind a response that always answers they would never be used.
	// One that is still empty says nothing, so it answers only when there is nothing else.
	var always, empty *Response
	for i := range rt.Responses {
		r := &rt.Responses[i]
		if r.MatchType == "" {
			if always == nil {
				always = r
			}
			continue
		}
		if strings.TrimSpace(r.MatchValue) == "" {
			if empty == nil {
				empty = r
			}
			continue
		}
		switch r.MatchType {
		case "xpath":
			value, err := query.Eval(body, r.MatchValue, "xpath")
			if err != nil {
				return nil, err
			}
			if value == r.Expected {
				return r, nil
			}
		case "contains":
			if strings.Contains(body, r.MatchValue) {
				return r, nil
			}
		case "regex":
			if re, err := regexp.Compile(r.MatchValue); err == nil && re.MatchString(body) {
				return r, nil
			}
		case "element":
			if root.Find(r.MatchValue) != nil {
				return r, nil
			}
		}
	}
	if always != nil {
		return always, nil
	}
	return empty, nil
}

var reVar = regexp.MustCompile(`\$\{([^}]+)\}`)

// expand supports ${=uuid} ${=now} ${=date} ${=epoch} ${=random} and ${req.Name} (text of first <Name> in the request).
func expand(s string, req *xmldom.Node) string {
	return reVar.ReplaceAllStringFunc(s, func(m string) string {
		k := m[2 : len(m)-1]
		switch {
		case k == "=uuid":
			b := make([]byte, 16)
			_, _ = rand.Read(b)
			b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
			h := hex.EncodeToString(b)
			return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
		case k == "=now":
			return time.Now().UTC().Format("2006-01-02T15:04:05Z")
		case k == "=date":
			return time.Now().UTC().Format("2006-01-02")
		case k == "=epoch":
			return strconv.FormatInt(time.Now().Unix(), 10)
		case k == "=random":
			n, _ := rand.Int(rand.Reader, big.NewInt(1000000))
			return n.String()
		case strings.HasPrefix(k, "req."):
			if n := req.Find(k[4:]); n != nil {
				return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;", "\r", "&#xD;").Replace(n.TrimText())
			}
			return ""
		}
		return m
	})
}

func faultXML(ver, code, msg string) string {
	var b strings.Builder
	_ = xmlEscape(&b, msg)
	if ver == "1.2" {
		return `<env:Envelope xmlns:env="` + env12 + `"><env:Body><env:Fault><env:Code><env:Value>env:` + map[string]string{"Client": "Sender", "Server": "Receiver"}[code] + `</env:Value></env:Code><env:Reason><env:Text xml:lang="en">` + b.String() + `</env:Text></env:Reason></env:Fault></env:Body></env:Envelope>`
	}
	return `<soapenv:Envelope xmlns:soapenv="` + env11 + `"><soapenv:Body><soapenv:Fault><faultcode>soapenv:` + code + `</faultcode><faultstring>` + b.String() + `</faultstring></soapenv:Fault></soapenv:Body></soapenv:Envelope>`
}

func xmlEscape(b *strings.Builder, s string) error {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	_, err := b.WriteString(r.Replace(s))
	return err
}
