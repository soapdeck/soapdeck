package soapclient

import (
	"fmt"
	"mime"
	"regexp"
	"strings"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"

	"github.com/soapdeck/soapdeck/internal/xmldom"
)

type RequestOptions struct {
	Encoding        string `json:"encoding,omitempty"`
	SkipAction      bool   `json:"skipAction,omitempty"`
	EscapeXML       bool   `json:"escapeXml,omitempty"`
	TimeoutSec      int    `json:"timeoutSec,omitempty"`
	FollowRedirects *bool  `json:"followRedirects,omitempty"`
}

var declaration = regexp.MustCompile(`(?i)^(<\?xml\s+[^?]*?encoding\s*=\s*["'])[^"']+`)

func charset(name string) encoding.Encoding {
	switch strings.ToLower(name) {
	case "iso-8859-1":
		return charmap.ISO8859_1
	case "windows-1252":
		return charmap.Windows1252
	case "utf-16":
		return unicode.UTF16(unicode.LittleEndian, unicode.UseBOM)
	}
	return nil
}
func encodeEnvelope(body, name, packaging string) ([]byte, string, error) {
	name = strings.ToLower(name)
	if name == "" || name == "utf-8" {
		return []byte(body), "utf-8", nil
	}
	if packaging != "" {
		return nil, "", fmt.Errorf("attachment packaging requires UTF-8")
	}
	enc := charset(name)
	if enc == nil {
		return nil, "", fmt.Errorf("unsupported XML encoding %q", name)
	}
	body = declaration.ReplaceAllString(body, "${1}"+name)
	if !strings.HasPrefix(body, "<?xml") {
		body = `<?xml version="1.0" encoding="` + name + `"?>` + body
	}
	b, err := enc.NewEncoder().Bytes([]byte(body))
	return b, name, err
}

// DecodeText returns a received message in UTF-8. The Content-Type names its encoding, or else the message itself does. What
// cannot be decoded stays as it is.
func DecodeText(data []byte, contentType string) []byte {
	_, params, _ := mime.ParseMediaType(contentType)
	if b, err := xmldom.DecodeAs(data, params["charset"]); err == nil {
		return b
	}
	return data
}
