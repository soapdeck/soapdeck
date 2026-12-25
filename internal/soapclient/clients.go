package soapclient

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/url"
	"sync"
)

// Clients keeps one HTTP client for each kind of connection (TLS settings, proxy, timeout and redirects), so requests
// sent one after the other reuse connections. The zero value is ready to use.
type Clients struct {
	mu   sync.Mutex
	made map[string]*http.Client
	keys []string // in the order they were made
}

// maxClients limits how many are kept: variables can give every request its own proxy or certificate.
const maxClients = 50

// For returns the client for a request, with the request's cookie jar.
func (c *Clients) For(r Request) (*http.Client, error) {
	u, err := url.Parse(r.Endpoint)
	if err != nil {
		return NewClient(r, true) // says what is wrong with it
	}
	var login *Auth
	if r.Auth.Type == "ntlm" { // it logs in the connection itself
		login = &r.Auth
	}
	b, err := json.Marshal([]any{u.Scheme, r.TLS, r.Proxy, r.TimeoutSec, r.Transport.TimeoutSec, r.FollowRedirects, r.Transport.FollowRedirects, login})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(b)
	key := string(sum[:])
	c.mu.Lock()
	defer c.mu.Unlock()
	made := c.made[key]
	if made == nil {
		if made, err = NewClient(r, true); err != nil {
			return nil, err
		}
		if c.made == nil {
			c.made = map[string]*http.Client{}
		}
		if len(c.keys) >= maxClients {
			c.made[c.keys[0]].CloseIdleConnections()
			delete(c.made, c.keys[0])
			c.keys = c.keys[1:]
		}
		c.made[key], c.keys = made, append(c.keys, key)
	}
	own := *made
	own.Jar = r.Jar
	return &own, nil
}

// Close closes the connections that are not in use.
func (c *Clients) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, x := range c.made {
		x.CloseIdleConnections()
	}
}
