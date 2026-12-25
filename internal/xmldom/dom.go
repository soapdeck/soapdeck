// Package xmldom is a tiny namespace-aware XML tree used for WSDL/XSD processing.
package xmldom

import (
	"encoding/xml"
	"io"
	"strings"
)

const XMLNS = "http://www.w3.org/XML/1998/namespace"

type Attr struct{ Space, Local, Value string }

type Node struct {
	Space, Local string
	Attrs        []Attr
	NS           map[string]string // prefix -> uri declared on this element
	Children     []*Node
	Text         string
	Parent       *Node

	text []byte // collects Text while parsing
}

// Parse reads XML text that is in UTF-8, whatever encoding its declaration names. For files, see ParseBytes.
func Parse(r io.Reader) (*Node, error) {
	d := xml.NewDecoder(r)
	d.Strict = false
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	var root, cur *Node
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &Node{Space: t.Name.Space, Local: t.Name.Local, Parent: cur}
			for _, a := range t.Attr {
				switch {
				case a.Name.Space == "xmlns":
					if n.NS == nil {
						n.NS = map[string]string{}
					}
					n.NS[a.Name.Local] = a.Value
				case a.Name.Space == "" && a.Name.Local == "xmlns":
					if n.NS == nil {
						n.NS = map[string]string{}
					}
					n.NS[""] = a.Value
				default:
					n.Attrs = append(n.Attrs, Attr{a.Name.Space, a.Name.Local, a.Value})
				}
			}
			if cur != nil {
				cur.Children = append(cur.Children, n)
			} else if root == nil {
				root = n
			}
			cur = n
		case xml.EndElement:
			if cur != nil {
				cur.close()
				cur = cur.Parent
			}
		case xml.CharData:
			if cur != nil {
				cur.text = append(cur.text, t...)
			}
		}
	}
	for ; cur != nil; cur = cur.Parent { // elements left open
		cur.close()
	}
	if root == nil {
		return nil, io.ErrUnexpectedEOF
	}
	return root, nil
}

func (n *Node) close() { n.Text, n.text = string(n.text), nil }

// Attr returns the value of an un-namespaced attribute.
func (n *Node) Attr(local string) string {
	for _, a := range n.Attrs {
		if a.Space == "" && a.Local == local {
			return a.Value
		}
	}
	return ""
}

func (n *Node) HasAttr(local string) bool {
	for _, a := range n.Attrs {
		if a.Space == "" && a.Local == local {
			return true
		}
	}
	return false
}

// AttrNS returns a namespaced attribute value.
func (n *Node) AttrNS(space, local string) string {
	for _, a := range n.Attrs {
		if a.Space == space && a.Local == local {
			return a.Value
		}
	}
	return ""
}

func (n *Node) Elems(local string) []*Node {
	var out []*Node
	for _, c := range n.Children {
		if c.Local == local {
			out = append(out, c)
		}
	}
	return out
}

func (n *Node) First(local string) *Node {
	for _, c := range n.Children {
		if c.Local == local {
			return c
		}
	}
	return nil
}

// Lookup resolves a prefix to a namespace URI in this node's scope.
func (n *Node) Lookup(prefix string) string {
	for c := n; c != nil; c = c.Parent {
		if u, ok := c.NS[prefix]; ok {
			return u
		}
	}
	if prefix == "xml" {
		return XMLNS
	}
	return ""
}

// QName resolves "prefix:local" (or "local") in this node's scope.
func (n *Node) QName(v string) (space, local string) {
	v = strings.TrimSpace(v)
	if i := strings.IndexByte(v, ':'); i >= 0 {
		return n.Lookup(v[:i]), v[i+1:]
	}
	return n.Lookup(""), v
}

// Find returns the first descendant (depth-first) with the given local name.
func (n *Node) Find(local string) *Node {
	if n.Local == local {
		return n
	}
	for _, c := range n.Children {
		if r := c.Find(local); r != nil {
			return r
		}
	}
	return nil
}

func (n *Node) TrimText() string { return strings.TrimSpace(n.Text) }
