package soapclient

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"mime"
	"mime/multipart"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/beevik/etree"
)

const nsXOP = "http://www.w3.org/2004/08/xop/include"

// Attachment is a binary part referenced from the message as ${attachment:Name}.
type Attachment struct {
	Name        string `json:"name"`
	ContentID   string `json:"contentId,omitempty"` // default: <Name@soapdeck.org>
	ContentType string `json:"contentType,omitempty"`
	File        string `json:"file,omitempty"`   // read at send time
	Base64      string `json:"base64,omitempty"` // or inline data
}

// PartInfo describes one MIME part for display.
type PartInfo struct {
	ContentID   string `json:"contentId"`
	ContentType string `json:"contentType"`
	Size        int    `json:"size"`
	Root        bool   `json:"root,omitempty"`
	Data        string `json:"data,omitempty"` // base64, only for received attachments up to 8 MB
	XOP         bool   `json:"xop,omitempty"`  // referenced by an xop:Include in the root part
	large       []byte // the data when Data leaves it out: a signature covers it too
}

// cid returns the Content-ID of the part. Names with other characters than a Content-ID may have get one of their own, with a
// part of their hash, so that two similar names stay different.
func (a Attachment) cid() string {
	id := strings.Trim(a.ContentID, "<> ")
	if id == "" {
		id = a.Name + "@soapdeck.org"
	}
	if plain := reNotID.ReplaceAllString(id, "_"); plain != id {
		name, host, ok := strings.Cut(plain, "@")
		if !ok {
			host = "soapdeck.org"
		}
		sum := sha256.Sum256([]byte(id))
		return name + "-" + hex.EncodeToString(sum[:4]) + "@" + host
	}
	return id
}

var reNotID = regexp.MustCompile("[^A-Za-z0-9!#$%&'*+/=?^_`{|}~.@:-]")

// cidURL is the link to a part (RFC 2392).
func cidURL(id string) string {
	return "cid:" + strings.NewReplacer("/", "%2F", "'", "%27", "&", "%26").Replace(url.PathEscape(id))
}

// oneLine keeps a value from adding headers to the part it is for.
func oneLine(s string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(s) }

func (a Attachment) data() ([]byte, error) {
	if a.File != "" {
		b, err := os.ReadFile(a.File)
		if err != nil {
			return nil, fmt.Errorf("attachment %q: %w", a.Name, err)
		}
		return b, nil
	}
	b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(a.Base64), ""))
	if err != nil {
		return nil, fmt.Errorf("attachment %q: data is not valid base64", a.Name)
	}
	return b, nil
}

func (a Attachment) mediaType() string {
	if a.ContentType != "" {
		return a.ContentType
	}
	name := a.File
	if name == "" {
		name = a.Name
	}
	if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); t != "" {
		return t
	}
	return "application/octet-stream"
}

var rePlaceholder = regexp.MustCompile(`\$\{attachment:([^}]+)\}`)

// ExpandAttachments resolves ${attachment:Name} placeholders: base64 text for MTOM (optimized later, after any
// signing/encryption), or a cid: reference for SwA.
func ExpandAttachments(env, mode string, atts []Attachment) (string, error) {
	var firstErr error
	out := rePlaceholder.ReplaceAllStringFunc(env, func(m string) string {
		name := strings.TrimSpace(m[len("${attachment:") : len(m)-1])
		for _, a := range atts {
			if a.Name == name {
				if mode == "mtom" {
					b, err := a.data()
					if err != nil {
						if firstErr == nil {
							firstErr = err
						}
						return m
					}
					return base64.StdEncoding.EncodeToString(b)
				}
				return cidURL(a.cid())
			}
		}
		if firstErr == nil {
			firstErr = fmt.Errorf("no attachment named %q (placeholder %s)", name, m)
		}
		return m
	})
	return out, firstErr
}

// Packaged is a ready-to-send MIME message.
type Packaged struct {
	ContentType string
	Body        []byte
	Root        string // the SOAP envelope as sent (with xop:Include for optimized content)
	Parts       []PartInfo
}

func newBoundary() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "uuid:" + hex.EncodeToString(b)
}

func looksBase64(s string) bool {
	if len(s) < 8 {
		return false
	}
	for _, c := range s {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '=' || c == '\r' || c == '\n' || c == ' ') {
			return false
		}
	}
	return true
}

// Package builds an MTOM (XOP) or SOAP-with-Attachments message.
// For MTOM it replaces base64 text equal to an attachment's data, plus any other base64 text of at least
// threshold characters (when threshold > 0), by xop:Include elements.
func Package(env, mode, ver, action string, atts []Attachment, threshold int) (*Packaged, error) {
	type part struct {
		cid, ctype string
		data       []byte
		xop        bool
	}
	var parts []part
	used := map[string]bool{}
	root := env
	datas := map[string][]byte{}
	for _, a := range atts {
		b, err := a.data()
		if err != nil {
			return nil, err
		}
		datas[a.Name] = b
	}
	if mode == "mtom" {
		doc := newDocument()
		if err := doc.ReadFromString(env); err != nil {
			return nil, fmt.Errorf("MTOM: envelope is not well-formed XML: %w", err)
		}
		byText := map[string]Attachment{}
		for _, a := range atts {
			byText[base64.StdEncoding.EncodeToString(datas[a.Name])] = a
		}
		auto := 0
		var walk func(*etree.Element)
		walk = func(e *etree.Element) {
			kids := e.ChildElements()
			for _, c := range kids {
				walk(c)
			}
			if len(kids) > 0 {
				return
			}
			txt := strings.Join(strings.Fields(e.Text()), "")
			if txt == "" {
				return
			}
			var p part
			if a, ok := byText[txt]; ok {
				p = part{a.cid(), a.mediaType(), datas[a.Name], true}
				used[a.Name] = true
			} else if threshold > 0 && len(txt) >= threshold && looksBase64(txt) {
				raw, err := base64.StdEncoding.DecodeString(txt)
				if err != nil {
					return
				}
				auto++
				p = part{fmt.Sprintf("auto%d@soapdeck.org", auto), "application/octet-stream", raw, true}
			} else {
				return
			}
			for len(e.Child) > 0 {
				e.RemoveChildAt(0)
			}
			inc := e.CreateElement("xop:Include")
			inc.CreateAttr("xmlns:xop", nsXOP)
			inc.CreateAttr("href", cidURL(p.cid))
			parts = append(parts, p)
		}
		walk(doc.Root())
		out, err := doc.WriteToString()
		if err != nil {
			return nil, err
		}
		root = strings.TrimSpace(out)
	}
	for _, a := range atts { // unreferenced attachments travel as plain extra parts
		if mode == "mtom" && used[a.Name] {
			continue
		}
		parts = append(parts, part{a.cid(), a.mediaType(), datas[a.Name], false})
	}

	rootCID := "rootpart@soapdeck.org"
	rootType, startInfo := "text/xml", "text/xml"
	if ver == "1.2" {
		rootType, startInfo = "application/soap+xml", "application/soap+xml"
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	boundary := newBoundary()
	_ = mw.SetBoundary(boundary)
	rootCT := rootType + "; charset=UTF-8"
	outerType := "text/xml"
	if mode == "mtom" {
		rootCT = `application/xop+xml; charset=UTF-8; type="` + rootType + `"`
		outerType = "application/xop+xml"
	} else if ver == "1.2" {
		outerType = "application/soap+xml"
	}
	if ver == "1.2" && action != "" {
		rootCT += `; action="` + oneLine(action) + `"`
	}
	w, err := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {rootCT}, "Content-Transfer-Encoding": {"8bit"}, "Content-ID": {"<" + rootCID + ">"}})
	if err != nil {
		return nil, err
	}
	_, _ = w.Write([]byte(root))
	pk := &Packaged{Root: root, Parts: []PartInfo{{ContentID: rootCID, ContentType: rootCT, Size: len(root), Root: true}}}
	for _, p := range parts {
		w, err := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {oneLine(p.ctype)}, "Content-Transfer-Encoding": {"binary"}, "Content-ID": {"<" + p.cid + ">"}})
		if err != nil {
			return nil, err
		}
		_, _ = w.Write(p.data)
		pk.Parts = append(pk.Parts, PartInfo{ContentID: p.cid, ContentType: p.ctype, Size: len(p.data), XOP: p.xop})
	}
	_ = mw.Close()
	pk.Body = buf.Bytes()
	pk.ContentType = `multipart/related; type="` + outerType + `"; start="<` + rootCID + `>"; start-info="` + startInfo + `"; boundary="` + boundary + `"`
	return pk, nil
}

// ParseMultipart splits a multipart/related message into its root part, in UTF-8, and attachments.
// ok is false when contentType is not multipart/related (or cannot be parsed).
func ParseMultipart(contentType string, data []byte) (root []byte, parts []PartInfo, ok bool) {
	mt, params := mediaType(contentType)
	if !strings.HasPrefix(mt, "multipart/") || params["boundary"] == "" {
		return nil, nil, false
	}
	start := strings.Trim(params["start"], "<> ")
	mr := multipart.NewReader(bytes.NewReader(data), params["boundary"])
	var rootIdx = -1
	var datas [][]byte
	for {
		p, err := mr.NextRawPart()
		if err != nil {
			break
		}
		b := new(bytes.Buffer)
		_, _ = b.ReadFrom(p)
		raw := b.Bytes()
		switch strings.ToLower(p.Header.Get("Content-Transfer-Encoding")) {
		case "base64":
			if d, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(raw)), "")); err == nil {
				raw = d
			}
		case "quoted-printable":
			if d, err := decodeQP(raw); err == nil {
				raw = d
			}
		}
		cid := strings.Trim(p.Header.Get("Content-Id"), "<> ")
		info := PartInfo{ContentID: cid, ContentType: p.Header.Get("Content-Type"), Size: len(raw)}
		if rootIdx < 0 && (start == "" || cid == start) {
			rootIdx = len(parts)
			info.Root = true
		}
		parts = append(parts, info)
		datas = append(datas, raw)
	}
	if rootIdx < 0 && len(parts) > 0 {
		rootIdx = 0
		parts[0].Root = true
	}
	if rootIdx < 0 {
		return nil, nil, false
	}
	root = DecodeText(datas[rootIdx], parts[rootIdx].ContentType)
	var atts []PartInfo
	for i, p := range parts {
		if i == rootIdx {
			continue
		}
		if len(datas[i]) <= 8<<20 {
			p.Data = base64.StdEncoding.EncodeToString(datas[i])
		} else {
			p.large = datas[i]
		}
		atts = append(atts, p)
	}
	// mark XOP-referenced parts
	if strings.Contains(string(root), "xop/include") {
		for i := range atts {
			if strings.Contains(string(root), "cid:"+atts[i].ContentID) || strings.Contains(string(root), "cid:"+url.PathEscape(atts[i].ContentID)) || strings.Contains(string(root), cidURL(atts[i].ContentID)) {
				atts[i].XOP = true
			}
		}
	}
	return root, atts, true
}

func decodeQP(b []byte) ([]byte, error) {
	var out []byte
	for i := 0; i < len(b); i++ {
		if b[i] == '=' && i+2 < len(b) {
			if b[i+1] == '\r' || b[i+1] == '\n' {
				i++
				if b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n' {
					i++
				}
				continue
			}
			var v byte
			if _, err := fmt.Sscanf(string(b[i+1:i+3]), "%02X", &v); err == nil {
				out = append(out, v)
				i += 2
				continue
			}
		}
		out = append(out, b[i])
	}
	return out, nil
}

// Inflate replaces xop:Include elements with the base64 of the referenced part, restoring the original infoset
// (needed before verifying signatures or decrypting).
func Inflate(root []byte, atts []PartInfo) []byte {
	if !bytes.Contains(root, []byte("xop/include")) {
		return root
	}
	doc := newDocument()
	if err := doc.ReadFromBytes(root); err != nil || doc.Root() == nil {
		return root
	}
	byID := map[string]string{}
	for _, a := range atts {
		if byID[a.ContentID] = a.Data; a.large != nil {
			byID[a.ContentID] = base64.StdEncoding.EncodeToString(a.large)
		}
	}
	var incs []*etree.Element
	var walk func(*etree.Element)
	walk = func(e *etree.Element) {
		if e.Tag == "Include" && e.NamespaceURI() == nsXOP {
			incs = append(incs, e)
		}
		for _, c := range e.ChildElements() {
			walk(c)
		}
	}
	walk(doc.Root())
	for _, inc := range incs {
		href := inc.SelectAttrValue("href", "")
		id := strings.TrimPrefix(href, "cid:")
		if u, err := url.PathUnescape(id); err == nil {
			id = u
		}
		d, ok := byID[id]
		if !ok {
			continue
		}
		p := inc.Parent()
		for len(p.Child) > 0 {
			p.RemoveChildAt(0)
		}
		p.SetText(d)
	}
	out, err := doc.WriteToString()
	if err != nil {
		return root
	}
	return []byte(out)
}
