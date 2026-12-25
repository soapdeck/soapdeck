package soapclient

import (
	"net/url"
	"strings"
)

// Targets are the addresses that decide who gets the message: the endpoint, and the same with the host of each Host
// header. A shared server, such as a CDN, passes the message on by that name. "" stands for a header that is not a host.
func (r Request) Targets() []string {
	out := []string{r.Endpoint}
	for k, v := range r.Headers {
		if !strings.EqualFold(strings.TrimSpace(k), "Host") {
			continue
		}
		scheme, _, _ := strings.Cut(r.Endpoint, "://")
		address := scheme + "://" + v
		if u, err := url.Parse(address); err != nil || u.Host != v || v == "" || strings.ContainsAny(v, `\@/?#`) {
			address = ""
		}
		out = append(out, address)
	}
	return out
}
