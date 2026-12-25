package soapclient

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/soapdeck/soapdeck/internal/xmldom"

	"golang.org/x/net/idna"
)

type Auth struct {
	Type     string `json:"type"`               // none | basic | bearer | digest | ntlm | kerberos
	Username string `json:"username,omitempty"` // for NTLM also DOMAIN\user or user@domain
	Domain   string `json:"domain,omitempty"`   // NTLM
	Password string `json:"password,omitempty"`
	Token    string `json:"token,omitempty"`
}

// UserAgent is sent unless the request sets its own User-Agent header. main sets it to SoapDeck/<version>.
var UserAgent = "SoapDeck"

type Request struct {
	Transport       RequestOptions    `json:"transport"`
	Jar             http.CookieJar    `json:"-"`
	Endpoint        string            `json:"endpoint"`
	Action          string            `json:"action"`
	SOAPVersion     string            `json:"soapVersion"` // 1.1 | 1.2
	Body            string            `json:"body"`        // full envelope
	Headers         map[string]string `json:"headers"`
	Auth            Auth              `json:"auth"`
	Security        Security          `json:"security"`
	TLS             TLSConfig         `json:"tls"`
	Proxy           string            `json:"proxy"`      // "" = environment, "none" = direct, else URL
	TimeoutSec      int               `json:"timeoutSec"` // default 60
	FollowRedirects *bool             `json:"followRedirects,omitempty"`
	Verify          VerifyConfig      `json:"verify"`
	Decrypt         DecryptConfig     `json:"decrypt"`
	Attachments     []Attachment      `json:"attachments"`
	// Client, when set, is used instead of building one per call (shared, keep-alive connections).
	Client        *http.Client `json:"-"`
	Packaging     string       `json:"packaging"`     // "" | mtom | swa
	MTOMThreshold int          `json:"mtomThreshold"` // also optimize base64 text of at least this many characters (0 = only ${attachment:...})
}

type Fault struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

type TLSInfo struct {
	Version     string     `json:"version"`
	CipherSuite string     `json:"cipherSuite"`
	ALPN        string     `json:"alpn,omitempty"`
	ClientCert  bool       `json:"clientCertConfigured"`
	Peer        []CertInfo `json:"peerCertificates"`
}

type Response struct {
	Status        int               `json:"status"`
	StatusText    string            `json:"statusText"`
	Headers       map[string]string `json:"headers"`
	Body          string            `json:"body"`
	DurationMs    int64             `json:"durationMs"`
	Size          int               `json:"size"`
	Fault         *Fault            `json:"fault,omitempty"`
	SentURL       string            `json:"sentUrl"`
	SentHeaders   map[string]string `json:"sentHeaders"`
	SentBody      string            `json:"sentBody"`
	SentParts     []PartInfo        `json:"sentParts,omitempty"`
	Attachments   []PartInfo        `json:"attachments,omitempty"`
	TLS           *TLSInfo          `json:"tls,omitempty"`
	Signature     *VerifyResult     `json:"signature,omitempty"`
	Decryption    *DecryptResult    `json:"decryption,omitempty"`
	DecryptedBody string            `json:"decryptedBody,omitempty"`
}

const maxResponse = 64 << 20

// readReply reads a whole reply. A cut one would look like what the service sent.
func readReply(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxResponse+1))
	if err == nil && len(data) > maxResponse {
		err = fmt.Errorf("the reply is over %d MB, the most SoapDeck reads", maxResponse>>20)
	}
	return data, err
}

// decompress undoes the Content-Encoding of a reply. Go's client does it for gzip alone, and not when the request has its
// own Accept-Encoding header.
func decompress(data []byte, codings string) ([]byte, error) {
	if len(data) == 0 {
		return data, nil
	}
	list := strings.Split(strings.ToLower(codings), ",")
	for i := len(list) - 1; i >= 0; i-- {
		var r io.Reader
		var err error
		switch coding := strings.TrimSpace(list[i]); coding {
		case "gzip", "x-gzip":
			r, err = gzip.NewReader(bytes.NewReader(data))
		case "deflate":
			if r, err = zlib.NewReader(bytes.NewReader(data)); err != nil { // some servers leave out the zlib header
				b, ferr := readReply(flate.NewReader(bytes.NewReader(data)))
				r, err = bytes.NewReader(b), ferr
			}
		case "br", "zstd", "compress", "x-compress":
			return nil, fmt.Errorf("the server compressed it with %s, which SoapDeck cannot unpack: ask for gzip or deflate in your Accept-Encoding header, or remove the header", coding)
		default:
			continue
		}
		if err != nil {
			continue // named, but not compressed
		}
		if data, err = readReply(r); err != nil {
			return nil, err
		}
	}
	return data, nil
}

// ProxyURL completes the address of a proxy that was written as host:port.
func ProxyURL(proxy string) string {
	proxy = strings.TrimSpace(proxy)
	if proxy == "" || proxy == "none" || strings.Contains(proxy, "://") || strings.HasPrefix(proxy, "${") {
		return proxy
	}
	return "http://" + proxy
}

// setProxy uses a connection's proxy: "" = from the environment, "none" = direct, else its address, with or without http://.
func setProxy(tr *http.Transport, proxy string) error {
	switch proxy = strings.TrimSpace(proxy); proxy {
	case "":
		tr.Proxy = http.ProxyFromEnvironment
		return nil
	case "none":
		tr.Proxy = nil
		return nil
	}
	u, err := url.Parse(ProxyURL(proxy))
	if err == nil {
		switch u.Scheme {
		case "http", "https", "socks5", "socks5h":
			if u.Hostname() != "" && u.Hostname() != "http" {
				tr.Proxy = http.ProxyURL(u)
				return nil
			}
		}
	}
	return errors.New("the proxy address is not valid: write host:port, http://host:port or socks5://host:port") // it can hold a password
}

// NewClient builds the HTTP client for a request (TLS identity, proxy, timeout, redirects). With keepAlive the
// client reuses connections, so one client can be shared by many requests (load testing).
func NewClient(r Request, keepAlive bool) (*http.Client, error) {
	u, err := url.Parse(r.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("endpoint must be an http(s) URL")
	}
	if r.Transport.TimeoutSec > 0 {
		r.TimeoutSec = r.Transport.TimeoutSec
	}
	if r.Transport.FollowRedirects != nil {
		r.FollowRedirects = r.Transport.FollowRedirects
	}
	timeout := time.Duration(r.TimeoutSec) * time.Second
	if r.TimeoutSec <= 0 {
		timeout = 60 * time.Second
	}
	tr := &http.Transport{
		ForceAttemptHTTP2:     r.TLS.AllowHTTP2,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: timeout,
		DisableKeepAlives:     !keepAlive,
		MaxIdleConns:          1024,
		MaxIdleConnsPerHost:   1024,
		IdleConnTimeout:       90 * time.Second,
	}
	var tcfg *tls.Config
	if u.Scheme == "https" || !r.TLS.IsZero() {
		tcfg, err = r.TLS.Build()
		if err != nil {
			return nil, err
		}
		tr.TLSClientConfig = tcfg
	}
	if !r.TLS.AllowHTTP2 {
		tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{} // non-nil empty map disables HTTP/2
	}
	if err := setProxy(tr, r.Proxy); err != nil {
		return nil, err
	}
	client := &http.Client{Transport: tr, Timeout: timeout, Jar: r.Jar, CheckRedirect: sameHost}
	if r.FollowRedirects != nil && !*r.FollowRedirects {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	return client, nil
}

// redirectError says that a redirect was not followed.
type redirectError string

func (e redirectError) Error() string { return string(e) }

// sameHost follows a redirect only on the host the user chose. On another one, the message, its login and headers such
// as X-API-Key would go to whatever the server names; from https to http they would be readable on the way. It also stops
// where the message would be dropped, because the answer would look like one of the service.
func sameHost(req *http.Request, via []*http.Request) error {
	from, to := via[0].URL, req.URL
	reason := ""
	switch {
	case !strings.EqualFold(from.Hostname(), to.Hostname()):
		reason = "That is another host, so"
	case via[len(via)-1].URL.Scheme == "https" && to.Scheme != "https":
		reason = "That is an unencrypted address, so"
	case len(via) >= 10:
		return fmt.Errorf("stopped after 10 redirects")
	case via[0].Method == http.MethodPost && req.Method != http.MethodPost: // 301, 302 and 303
		reason = "Clients follow this kind of redirect without the message, so"
	default:
		if via[len(via)-1].URL.Opaque != "" && to.Scheme == "http" {
			nameServer(to)
		}
		return nil
	}
	code := 0
	if req.Response != nil {
		code = req.Response.StatusCode
	}
	target := url.URL{Scheme: to.Scheme, Host: to.Host, Path: to.Path} // without a login or a session in the query
	return redirectError(fmt.Sprintf("the server answered with a redirect (HTTP %d) to %s. %s SoapDeck did not send your message there. If the address is right, use it as the endpoint", code, target.String(), reason))
}

func Send(ctx context.Context, r Request) (*Response, error) {
	if r.Security.Reliable {
		return sendReliable(ctx, r)
	}
	if strings.TrimSpace(r.Endpoint) == "" {
		return nil, fmt.Errorf("endpoint is empty")
	}
	u, err := url.Parse(r.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("endpoint must be an http(s) URL")
	}
	body := r.Body
	if r.Packaging != "" {
		if body, err = ExpandAttachments(body, r.Packaging, r.Attachments); err != nil {
			return nil, err
		}
	}
	body, err = SecureEnvelope(body, r.Security, r.TLS, r.Action, r.Endpoint)
	if err != nil {
		return nil, err
	}
	payload, charset, err := encodeEnvelope(body, r.Transport.Encoding, r.Packaging)
	if err != nil {
		return nil, err
	}
	var pk *Packaged
	if r.Packaging != "" {
		action := r.Action
		if r.Transport.SkipAction {
			action = ""
		}
		if pk, err = Package(body, r.Packaging, r.SOAPVersion, action, r.Attachments, r.MTOMThreshold); err != nil {
			return nil, err
		}
		payload = pk.Body
	}

	client := r.Client
	if client == nil {
		// NTLM authenticates the connection, so its handshake needs keep-alive
		if client, err = NewClient(r, r.Auth.Type == "ntlm"); err != nil {
			return nil, err
		}
		if r.Auth.Type == "ntlm" {
			defer client.CloseIdleConnections()
		}
	}
	var tcfg *tls.Config
	if tr, ok := client.Transport.(*http.Transport); ok {
		tcfg = tr.TLSClientConfig
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	if r.SOAPVersion == "1.2" {
		ct := "application/soap+xml; charset=" + charset
		if r.Action != "" && !r.Transport.SkipAction {
			ct += `; action="` + r.Action + `"`
		}
		req.Header.Set("Content-Type", ct)
		req.Header.Set("Accept", "application/soap+xml, text/xml, */*")
	} else {
		req.Header.Set("Content-Type", "text/xml; charset="+charset)
		setAction(req.Header, `"`+r.Action+`"`)
		req.Header.Set("Accept", "text/xml, application/soap+xml, */*")
	}
	if pk != nil {
		req.Header.Set("Content-Type", pk.ContentType)
	}
	req.Header.Set("User-Agent", UserAgent)
	switch r.Auth.Type {
	case "basic":
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(r.Auth.Username+":"+r.Auth.Password)))
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+r.Auth.Token)
	}
	for k, v := range r.Headers {
		switch k = strings.TrimSpace(k); {
		case k == "":
		case strings.EqualFold(k, "Host"): // Go takes it from the request, not from the headers
			req.Host = v
		case strings.EqualFold(k, "SOAPAction"):
			setAction(req.Header, v)
		default:
			req.Header.Set(k, v)
		}
	}

	if tr, ok := client.Transport.(*http.Transport); ok && tr.Proxy != nil && req.Host != req.URL.Host && req.URL.Scheme == "http" {
		if p, err := tr.Proxy(req); err == nil && p != nil && strings.HasPrefix(p.Scheme, "http") {
			nameServer(req.URL)
		}
	}
	if r.Transport.SkipAction {
		delete(req.Header, "SOAPAction")
	}
	sent := map[string]string{"Host": req.Host}
	for k, vs := range req.Header {
		v := strings.Join(vs, ", ")
		if strings.EqualFold(k, "Authorization") {
			v = redactAuth(v)
		}
		sent[k] = v
	}

	start := time.Now()
	if r.Auth.Type == "kerberos" {
		sent["Authorization"] = "Negotiate ********"
	}
	resp, err := doAuth(client, req, payload, r.Auth)
	var stopped redirectError
	if errors.As(err, &stopped) { // without what net/http puts in front: the full address, as if it had been asked
		return nil, stopped
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := readReply(resp.Body)
	if err == nil {
		data, err = decompress(data, resp.Header.Get("Content-Encoding"))
	}
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}
	rootData := data
	var atts []PartInfo
	if rb, parts, ok := ParseMultipart(resp.Header.Get("Content-Type"), data); ok {
		rootData, atts = rb, parts
	} else {
		rootData = DecodeText(data, resp.Header.Get("Content-Type"))
	}
	out := &Response{Status: resp.StatusCode, StatusText: resp.Status, Headers: map[string]string{},
		Body: string(rootData), Attachments: atts, DurationMs: time.Since(start).Milliseconds(), Size: len(data),
		SentURL: r.Endpoint, SentHeaders: sent, SentBody: body}
	if pk != nil {
		out.SentBody, out.SentParts = pk.Root, pk.Parts
	}
	for k := range resp.Header {
		out.Headers[k] = strings.Join(resp.Header.Values(k), ", ")
	}
	plain := Inflate(rootData, atts)
	if r.Decrypt.Enabled {
		pt, info, derr := Decrypt(plain, r.Decrypt, r.TLS)
		out.Decryption = info
		if derr == nil && info != nil && info.Success {
			plain = pt
			out.DecryptedBody = string(pt)
		}
	}
	out.Fault = ParseFault(plain)
	if r.Verify.Enabled {
		out.Signature = Verify(plain, r.Verify)
	}
	if resp.TLS != nil {
		ti := &TLSInfo{Version: tlsVersion(resp.TLS.Version), CipherSuite: tls.CipherSuiteName(resp.TLS.CipherSuite),
			ALPN: resp.TLS.NegotiatedProtocol, ClientCert: tcfg != nil && len(tcfg.Certificates) > 0}
		for _, c := range resp.TLS.PeerCertificates {
			ti.Peer = append(ti.Peer, describe(c))
		}
		out.TLS = ti
	}
	return out, nil
}

// nameServer fixes what an HTTP proxy is asked for. Go would put the Host header there, and the proxy would send the
// message to that server.
func nameServer(u *url.URL) {
	host, path := u.Host, u.EscapedPath()
	if a, err := idna.Lookup.ToASCII(u.Hostname()); err == nil && a != u.Hostname() {
		if host = a; u.Port() != "" {
			host += ":" + u.Port()
		}
	}
	if path == "" {
		path = "/"
	}
	u.Opaque = "//" + host + path
}

// setAction writes the name as SOAP 1.1 does. Go would send Soapaction, and some servers look for the exact name.
func setAction(h http.Header, v string) { h["SOAPAction"] = []string{v} }

func redactAuth(v string) string {
	if i := strings.IndexByte(v, ' '); i > 0 {
		return v[:i] + " ********"
	}
	return "********"
}

func tlsVersion(v uint16) string {
	switch v {
	case tls.VersionTLS10:
		return "TLS 1.0"
	case tls.VersionTLS11:
		return "TLS 1.1"
	case tls.VersionTLS12:
		return "TLS 1.2"
	case tls.VersionTLS13:
		return "TLS 1.3"
	}
	return fmt.Sprintf("0x%x", v)
}

// ParseFault extracts a SOAP 1.1 or 1.2 Fault from a response body, if present.
func ParseFault(data []byte) *Fault {
	if !bytes.Contains(data, []byte("Fault")) {
		return nil
	}
	root, err := xmldom.Parse(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	f := root.Find("Fault")
	if f == nil || (f.Space != "http://schemas.xmlsoap.org/soap/envelope/" && f.Space != "http://www.w3.org/2003/05/soap-envelope") {
		return nil
	}
	out := &Fault{}
	if f.Space == "http://www.w3.org/2003/05/soap-envelope" {
		if c := f.First("Code"); c != nil {
			if v := c.First("Value"); v != nil {
				out.Code = v.TrimText()
			}
		}
		if r := f.First("Reason"); r != nil {
			if t := r.First("Text"); t != nil {
				out.Reason = t.TrimText()
			}
		}
		if d := f.First("Detail"); d != nil {
			out.Detail = flatten(d)
		}
		return out
	}
	if c := f.First("faultcode"); c != nil {
		out.Code = c.TrimText()
	}
	if c := f.First("faultstring"); c != nil {
		out.Reason = c.TrimText()
	}
	if d := f.First("detail"); d != nil {
		out.Detail = flatten(d)
	}
	return out
}

func flatten(n *xmldom.Node) string {
	var parts []string
	var walk func(*xmldom.Node)
	walk = func(x *xmldom.Node) {
		if t := x.TrimText(); t != "" {
			parts = append(parts, x.Local+": "+t)
		}
		for _, c := range x.Children {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(parts, "; ")
}
