package soapclient

import (
	"net/http"
	"net/url"
	"strings"
	"time"
)

// HTTPClient is a plain HTTP client with a connection profile's TLS settings and proxy, for fetching WSDLs
// and probing. proxy: "" = from the environment, "none" = direct, else a proxy URL.
func HTTPClient(t TLSConfig, proxy string) (*http.Client, error) {
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment, TLSHandshakeTimeout: 30 * time.Second}
	switch strings.TrimSpace(proxy) {
	case "":
	case "none":
		tr.Proxy = nil
	default:
		pu, err := url.Parse(proxy)
		if err != nil {
			return nil, err
		}
		tr.Proxy = http.ProxyURL(pu)
	}
	if !t.IsZero() {
		c, err := t.Build()
		if err != nil {
			return nil, err
		}
		tr.TLSClientConfig = c
	}
	return &http.Client{Transport: tr, Timeout: 45 * time.Second}, nil
}
