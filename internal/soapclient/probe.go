package soapclient

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ProbeCert describes one certificate in the server's chain.
type ProbeCert struct {
	CertInfo
	SHA256     string `json:"sha256"`
	IsCA       bool   `json:"isCa"`
	SelfSigned bool   `json:"selfSigned"`
	PEM        string `json:"pem"`
}

// ProbeResult is the outcome of a connection test: what the server presented,
// whether it is trusted with the profile's settings, and whether it wants mTLS.
type ProbeResult struct {
	URL                  string      `json:"url"`
	Reached              bool        `json:"reached"` // TCP+TLS handshake completed
	TLSVersion           string      `json:"tlsVersion,omitempty"`
	Cipher               string      `json:"cipher,omitempty"`
	Chain                []ProbeCert `json:"chain,omitempty"`
	Verified             bool        `json:"verified"`
	ChainTrusted         bool        `json:"chainTrusted"`
	ChainError           string      `json:"chainError,omitempty"`
	NameMismatch         bool        `json:"nameMismatch,omitempty"` // host name does not match the certificate
	NoSAN                bool        `json:"noSan,omitempty"`        // certificate has no Subject Alternative Names (CN-only, legacy)
	VerifyError          string      `json:"verifyError,omitempty"`
	ClientCertRequested  bool        `json:"clientCertRequested"`
	ClientCertConfigured bool        `json:"clientCertConfigured"`
	AcceptableCAs        []string    `json:"acceptableCAs,omitempty"`
	HTTPStatus           int         `json:"httpStatus,omitempty"`
	Error                string      `json:"error,omitempty"`
	Hints                []string    `json:"hints"`
}

func tlsVersionName(v uint16) string {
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
	return fmt.Sprintf("0x%04x", v)
}

// Probe connects to the endpoint with the request's TLS settings but with certificate
// verification deferred, so the chain can be inspected even when it is not trusted.
func Probe(ctx context.Context, r Request) (*ProbeResult, error) {
	u, err := url.Parse(strings.TrimSpace(r.Endpoint))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("enter an https:// URL to test")
	}
	cfg, err := r.TLS.Build()
	if err != nil {
		return nil, err // bad key/password/file: surface it verbatim
	}
	res := &ProbeResult{URL: u.String(), Hints: []string{}, ClientCertConfigured: len(cfg.Certificates) > 0}
	wantVerify := !r.TLS.InsecureSkipVerify
	roots, serverName := cfg.RootCAs, cfg.ServerName
	if serverName == "" {
		serverName = u.Hostname()
	}
	if r.TLS.SkipHostnameCheck {
		serverName = ""
	}
	have := cfg.Certificates
	cfg.InsecureSkipVerify = true // verified by hand below so the chain is always captured
	cfg.Certificates = nil
	cfg.GetClientCertificate = func(ci *tls.CertificateRequestInfo) (*tls.Certificate, error) {
		res.ClientCertRequested = true
		for _, a := range ci.AcceptableCAs {
			res.AcceptableCAs = append(res.AcceptableCAs, dnString(a))
		}
		if len(have) > 0 {
			return &have[0], nil
		}
		return &tls.Certificate{}, nil
	}
	var peers []*x509.Certificate
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		peers = cs.PeerCertificates
		res.TLSVersion, res.Cipher = tlsVersionName(cs.Version), tls.CipherSuiteName(cs.CipherSuite)
		res.Reached = true
		return nil
	}
	tr := &http.Transport{TLSClientConfig: cfg, TLSHandshakeTimeout: 15 * time.Second, DisableKeepAlives: true}
	if !r.TLS.AllowHTTP2 {
		tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	}
	switch strings.TrimSpace(r.Proxy) {
	case "":
		tr.Proxy = http.ProxyFromEnvironment
	case "none":
	default:
		pu, err := url.Parse(r.Proxy)
		if err != nil {
			return nil, fmt.Errorf("bad proxy URL: %w", err)
		}
		tr.Proxy = http.ProxyURL(pu)
	}
	tr.DialContext = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	defer tr.CloseIdleConnections()
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(cctx, http.MethodGet, u.String(), nil)
	resp, herr := (&http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if herr == nil {
		res.HTTPStatus = resp.StatusCode
		resp.Body.Close()
	} else {
		res.Error = herr.Error()
	}

	// Describe the chain and verify it the way a normal request would.
	for _, c := range peers {
		sum := sha256.Sum256(c.Raw)
		res.Chain = append(res.Chain, ProbeCert{CertInfo: describe(c), SHA256: strings.ToUpper(hex.EncodeToString(sum[:])), IsCA: c.IsCA,
			SelfSigned: c.Subject.String() == c.Issuer.String(), PEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))})
	}
	if len(peers) > 0 {
		inter := x509.NewCertPool()
		for _, c := range peers[1:] {
			inter.AddCert(c)
		}
		// Two independent questions: is the chain signed by a trusted CA, and does the name match?
		_, cerr := peers[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
		res.ChainTrusted = cerr == nil
		if cerr != nil {
			res.ChainError = cerr.Error()
		}
		var herr error
		if serverName != "" {
			if herr = peers[0].VerifyHostname(serverName); herr != nil {
				res.NameMismatch = true
				res.NoSAN = len(peers[0].DNSNames) == 0 && len(peers[0].IPAddresses) == 0
			}
		}
		res.Verified = cerr == nil && herr == nil
		switch {
		case cerr != nil:
			res.VerifyError = cerr.Error()
		case herr != nil:
			res.VerifyError = herr.Error()
		}
		if !wantVerify {
			res.Hints = append(res.Hints, "“Skip verification” is on for this profile, so the certificate problems above are being ignored. Turn it off once the CA is trusted.")
		}
	}
	res.hints(wantVerify)
	return res, nil
}

func dnString(raw []byte) string {
	var seq pkix.RDNSequence
	if _, err := asn1.Unmarshal(raw, &seq); err != nil {
		return "(unparsable CA name)"
	}
	return seq.String()
}

func untrustedIssuer(message string) bool {
	// macOS uses the native trust evaluator's wording instead of Go's.
	return strings.Contains(message, "unknown authority") || strings.Contains(message, "certificate is not trusted")
}

func (p *ProbeResult) hints(wantVerify bool) {
	add := func(s string) { p.Hints = append(p.Hints, s) }
	if !p.Reached {
		add("Could not complete a TLS handshake. Check the host/port, your proxy setting and that the service uses HTTPS.")
		if strings.Contains(p.Error, "protocol version") || strings.Contains(p.Error, "unsupported versions") {
			add("The server may only speak an old TLS version — set “Minimum TLS” to 1.0 or 1.1 on the profile.")
		}
		return
	}
	if !p.ChainTrusted && len(p.Chain) > 0 {
		switch {
		case untrustedIssuer(p.ChainError):
			add("The certificate is not signed by a CA that this computer trusts. Trust the CA under “Server trust” (the button below does it for you).")
			if len(p.Chain) == 1 && !p.Chain[0].SelfSigned {
				add("The server sent only its own certificate, not the CA that signed it, so the button trusts the server certificate itself. If you have the CA file (“" + p.Chain[0].Issuer + "”), adding that is better.")
			}
		case strings.Contains(p.ChainError, "expired") || strings.Contains(p.ChainError, "not yet valid"):
			add("A certificate in the chain is expired or not valid yet — check this computer’s clock, or ask the service owner to renew it.")
		default:
			add("The certificate chain could not be validated: " + p.ChainError)
		}
	}
	if p.NameMismatch {
		if p.NoSAN {
			add("This certificate has no Subject Alternative Names — only a legacy “CN” (common name), which modern TLS libraries, SoapDeck’s included, do not accept for host-name matching. Once its CA is trusted, turn on “Ignore host name mismatch” for this profile (the button below does both).")
		} else {
			add("The certificate does not match the host name in the URL. Either set “Server name (SNI)” to a name it was issued for, or turn on “Ignore host name mismatch” for this profile.")
		}
	}
	if p.ClientCertRequested && !p.ClientCertConfigured {
		add("The server asks for a client certificate (mutual TLS). Configure a PKCS#12 file, or a PEM certificate + key, under “Client identity”.")
	}
	if p.ClientCertRequested && p.ClientCertConfigured && p.Error != "" {
		if strings.Contains(p.Error, "bad certificate") || strings.Contains(p.Error, "certificate required") || strings.Contains(p.Error, "unknown certificate") || strings.Contains(p.Error, "access denied") {
			add("The server rejected the client certificate. It must be issued by a CA the server trusts, be within its validity period, and its private key must match.")
		}
	}
	if len(p.AcceptableCAs) > 0 && p.ClientCertConfigured {
		add("The server only accepts client certificates issued by: " + strings.Join(p.AcceptableCAs, "; "))
	}
	if strings.Contains(p.Error, "no renegotiation") {
		add("The server tried to renegotiate TLS and it was refused. This build allows it, so if you still see this, update SoapDeck.")
	}
	if p.Error != "" && p.HTTPStatus == 0 && p.VerifyError == "" && len(p.Hints) == 0 {
		add("The TLS handshake worked but the HTTP request failed: " + p.Error)
	}
	if p.Verified && p.HTTPStatus != 0 && (!p.ClientCertRequested || p.ClientCertConfigured) {
		add("TLS looks good. You can send requests with this profile.")
	}
}
