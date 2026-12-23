// Package soapclient sends SOAP requests with mTLS, WS-Security and friends.
package soapclient

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"strings"

	"software.sslmate.com/src/go-pkcs12"
)

// TLSConfig describes transport security, including mutual TLS.
type TLSConfig struct {
	ClientCertFile     string `json:"clientCertFile,omitempty"` // PEM certificate (chain)
	ClientKeyFile      string `json:"clientKeyFile,omitempty"`  // PEM private key
	ClientCertPEM      string `json:"clientCertPem,omitempty"`  // inline alternative
	ClientKeyPEM       string `json:"clientKeyPem,omitempty"`
	ClientKeyPassword  string `json:"clientKeyPassword,omitempty"` // for an encrypted PEM private key
	PKCS12File         string `json:"pkcs12File,omitempty"`
	PKCS12Password     string `json:"pkcs12Password,omitempty"`
	CAFile             string `json:"caFile,omitempty"`
	CAPEM              string `json:"caPem,omitempty"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify,omitempty"`
	// SkipHostnameCheck still validates the certificate chain against the trusted CAs but ignores the
	// host name. Needed for legacy certificates that only carry a CN and no Subject Alternative Names.
	SkipHostnameCheck bool `json:"skipHostnameCheck,omitempty"`
	// AllowHTTP2 lets the client negotiate HTTP/2. Off by default: SOAP servers speak HTTP/1.1, and some
	// (IIS/WCF with TLS renegotiation) answer HTTP/2 requests with HTTP_1_1_REQUIRED.
	AllowHTTP2 bool   `json:"allowHttp2,omitempty"`
	ServerName string `json:"serverName,omitempty"`
	MinVersion string `json:"minVersion,omitempty"` // 1.0 1.1 1.2 1.3
}

func (t TLSConfig) IsZero() bool { return t == TLSConfig{} }

func (t TLSConfig) Build() (*tls.Config, error) {
	// Renegotiation: older servers (IIS/WCF, some appliances) renegotiate TLS 1.2 after the first request,
	// typically to ask for the client certificate. Go refuses by default ("tls: no renegotiation").
	cfg := &tls.Config{InsecureSkipVerify: t.InsecureSkipVerify, ServerName: t.ServerName, MinVersion: tls.VersionTLS12, Renegotiation: tls.RenegotiateOnceAsClient}
	switch strings.TrimSpace(t.MinVersion) {
	case "1.0":
		cfg.MinVersion = tls.VersionTLS10
	case "1.1":
		cfg.MinVersion = tls.VersionTLS11
	case "1.3":
		cfg.MinVersion = tls.VersionTLS13
	}
	// Client identity
	switch {
	case t.PKCS12File != "":
		data, err := os.ReadFile(t.PKCS12File)
		if err != nil {
			return nil, fmt.Errorf("read PKCS#12: %w", err)
		}
		key, cert, chain, err := pkcs12.DecodeChain(data, t.PKCS12Password)
		if err != nil {
			return nil, fmt.Errorf("decode PKCS#12 (wrong password?): %w", err)
		}
		c := tls.Certificate{PrivateKey: key, Leaf: cert, Certificate: [][]byte{cert.Raw}}
		for _, x := range chain {
			c.Certificate = append(c.Certificate, x.Raw)
		}
		cfg.Certificates = []tls.Certificate{c}
	case t.ClientCertFile != "" || t.ClientCertPEM != "":
		certPEM, keyPEM := []byte(t.ClientCertPEM), []byte(t.ClientKeyPEM)
		var err error
		if t.ClientCertFile != "" {
			if certPEM, err = os.ReadFile(t.ClientCertFile); err != nil {
				return nil, fmt.Errorf("read client cert: %w", err)
			}
		}
		if t.ClientKeyFile != "" {
			if keyPEM, err = os.ReadFile(t.ClientKeyFile); err != nil {
				return nil, fmt.Errorf("read client key: %w", err)
			}
		}
		if len(keyPEM) == 0 { // key may live in the same PEM bundle
			keyPEM = certPEM
		}
		if keyPEM, err = UnlockPEM(keyPEM, t.ClientKeyPassword); err != nil {
			return nil, fmt.Errorf("client key: %w", err)
		}
		c, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			return nil, fmt.Errorf("client certificate/key: %w", err)
		}
		cfg.Certificates = []tls.Certificate{c}
	}
	// Send the configured certificate whenever the server asks for one. Go's default sends nothing
	// when the certificate's issuer isn't in the server's acceptable-CA list, so the handshake went
	// ahead anonymously while the connection test (which always sends it) passed. curl and OpenSSL
	// send it too; whether it's acceptable is the server's call, and its error says so.
	if len(cfg.Certificates) > 0 {
		c := &cfg.Certificates[0]
		cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return c, nil }
	}
	// Trust anchors: system pool plus any extra CA.
	if t.CAFile != "" || t.CAPEM != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		pemData := []byte(t.CAPEM)
		if t.CAFile != "" {
			b, err := os.ReadFile(t.CAFile)
			if err != nil {
				return nil, fmt.Errorf("read CA file: %w", err)
			}
			pemData = append(pemData, b...)
		}
		if !pool.AppendCertsFromPEM(pemData) {
			return nil, fmt.Errorf("no certificates found in CA bundle")
		}
		cfg.RootCAs = pool
	}
	if t.SkipHostnameCheck && !t.InsecureSkipVerify {
		roots := cfg.RootCAs // nil = system roots
		cfg.InsecureSkipVerify = true
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return fmt.Errorf("server sent no certificate")
			}
			inter := x509.NewCertPool()
			for _, c := range cs.PeerCertificates[1:] {
				inter.AddCert(c)
			}
			_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
			return err
		}
	}
	return cfg, nil
}

// CertInfo is a short description of a certificate for display.
type CertInfo struct {
	Subject   string   `json:"subject"`
	Issuer    string   `json:"issuer"`
	NotBefore string   `json:"notBefore"`
	NotAfter  string   `json:"notAfter"`
	DNSNames  []string `json:"dnsNames,omitempty"`
}

func describe(c *x509.Certificate) CertInfo {
	return CertInfo{Subject: c.Subject.String(), Issuer: c.Issuer.String(),
		NotBefore: c.NotBefore.UTC().Format("2006-01-02 15:04:05Z"), NotAfter: c.NotAfter.UTC().Format("2006-01-02 15:04:05Z"), DNSNames: c.DNSNames}
}
