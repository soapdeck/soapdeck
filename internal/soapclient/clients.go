package soapclient

import (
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
}

// For returns the client for a request, with the request's cookie jar.
func (c *Clients) For(r Request) (*http.Client, error) {
	u, err := url.Parse(r.Endpoint)
	if err != nil {
		return NewClient(r, true) // says what is wrong with it
	}
	b, err := json.Marshal([]any{u.Scheme, r.TLS, r.Proxy, r.TimeoutSec, r.Transport.TimeoutSec, r.FollowRedirects, r.Transport.FollowRedirects,
		r.Auth.Type, r.Auth.Domain, r.Auth.Username}) // NTLM logs in the connection itself
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	made := c.made[string(b)]
	if made == nil {
		if made, err = NewClient(r, true); err != nil {
			return nil, err
		}
		if c.made == nil {
			c.made = map[string]*http.Client{}
		}
		c.made[string(b)] = made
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
