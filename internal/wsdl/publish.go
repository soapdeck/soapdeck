package wsdl

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/beevik/etree"

	"github.com/soapdeck/soapdeck/internal/xmldom"
)

// Published is a WSDL with its documents, ready to be served from another address.
type Published struct {
	docs []string // the WSDL first; here stands for the address
	seen *Seen
}

// here is replaced by the address when a document is served. A reserved name, so that no WSDL has it.
const here = "http://soapdeck-here.invalid/"

// Publish reads a WSDL as Load does. In the copy, every service is at the address it is served from, and so are the
// imports.
func Publish(source string, client *http.Client) (*Published, error) {
	l := newLoader(client)
	l.raw = map[string][]byte{}
	if err := l.load(source); err != nil {
		return nil, err
	}
	index := map[string]int{}
	for i, loc := range l.docs {
		index[loc] = i
	}
	p := &Published{seen: See(l.docs)}
	for i, loc := range l.docs {
		data, base := l.raw[loc], loc
		if i == 0 && IsText(source) {
			data, base = []byte(trimText(source)), ""
		}
		data, err := xmldom.UTF8(data)
		if err != nil {
			return nil, err
		}
		doc := etree.NewDocument()
		if err := doc.ReadFromBytes(data); err != nil {
			return nil, fmt.Errorf("%s: %w", loc, err)
		}
		if doc.Root() == nil {
			return nil, fmt.Errorf("%s: empty document", loc)
		}
		move(doc.Root(), base, index)
		text, err := doc.WriteToString()
		if err != nil {
			return nil, err
		}
		p.docs = append(p.docs, text)
	}
	return p, nil
}

func move(e *etree.Element, base string, index map[string]int) {
	set := func(name string, to func(string) (string, bool)) {
		if a := e.SelectAttr(name); a != nil && a.Space == "" {
			if v, ok := to(strings.TrimSpace(a.Value)); ok {
				a.Value = v
			}
		}
	}
	ns := e.NamespaceURI()
	switch {
	case e.Tag == "address" && (ns == nsSOAP11 || ns == nsSOAP12):
		set("location", func(string) (string, bool) { return here, true })
	case e.Tag == "endpoint" && ns == nsWSDL2:
		set("address", func(string) (string, bool) { return here, true })
	case ns == nsWSDL || ns == nsWSDL2 || ns == nsXSD:
		doc := func(ref string) (string, bool) {
			n, ok := index[normLoc(resolveLoc(base, ref))]
			if n == 0 { // one address for each, or a client reads it twice
				return here + "?wsdl", ok && ref != ""
			}
			return fmt.Sprintf("%s?wsdl=%d", here, n), ok && ref != ""
		}
		set("location", doc)
		set("schemaLocation", doc)
	}
	for _, c := range e.ChildElements() {
		move(c, base, index)
	}
}

// Doc returns document n (0 is the WSDL) for a service at address.
func (p *Published) Doc(n int, address string) (string, bool) {
	if n < 0 || n >= len(p.docs) {
		return "", false
	}
	return strings.ReplaceAll(p.docs[n], here, esc(address)), true
}

// Stale reports whether the documents have to be read again.
func (p *Published) Stale() bool { return p.seen.Stale(time.Minute) }

// Publisher publishes a WSDL that can change, and remembers it until it does. The zero value is ready to use.
type Publisher struct {
	mu     sync.Mutex
	source string
	pub    *Published
}

// Get returns the WSDL at source. client is only called when it has to be read.
func (p *Publisher) Get(source string, client func() (*http.Client, error)) (*Published, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pub != nil && p.source == source && !p.pub.Stale() {
		return p.pub, nil
	}
	c, err := client()
	if err != nil {
		return nil, err
	}
	pub, err := Publish(source, c)
	if err != nil {
		return nil, err
	}
	p.source, p.pub = source, pub
	return pub, nil
}
