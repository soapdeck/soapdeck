package xmldom

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/unicode"
)

var declaredEncoding = regexp.MustCompile(`^(<\?xml\s[^>]*?\bencoding\s*=\s*["'])([^"'<>]*)`)

// ParseBytes parses a document as it is stored in a file or sent by a server, in the encoding it declares.
// Parse is for text that has been decoded already, whatever its declaration still says.
func ParseBytes(data []byte) (*Node, error) {
	b, err := UTF8(data)
	if err != nil {
		return nil, err
	}
	return Parse(bytes.NewReader(b))
}

// UTF8 returns an XML document in UTF-8, without a byte order mark. If it had to be converted, or if it already was UTF-8
// under another name, the declaration says UTF-8 too.
func UTF8(data []byte) ([]byte, error) {
	switch {
	case bytes.HasPrefix(data, []byte("\xef\xbb\xbf")):
		return declareUTF8(data[3:]), nil
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}), bytes.HasPrefix(data, []byte{'<', 0}):
		return convert(data, unicode.UTF16(unicode.LittleEndian, unicode.UseBOM))
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}), bytes.HasPrefix(data, []byte{0, '<'}):
		return convert(data, unicode.UTF16(unicode.BigEndian, unicode.UseBOM))
	}
	// Text in another encoding is practically never valid UTF-8 by chance. A file that is valid was converted by a
	// program that left the declaration alone, as an editor or SoapUI does. ISO-2022-JP
	// passes too, but it has escape characters, which XML does not allow.
	if utf8.Valid(data) && bytes.IndexByte(data, 0x1b) < 0 {
		return declareUTF8(data), nil
	}
	m := declaredEncoding.FindSubmatch(data[:min(len(data), 1024)])
	if m == nil {
		return data, nil // the XML parser reports it
	}
	name := string(m[2])
	switch strings.ToLower(name) {
	case "", "utf-8", "utf8":
		return data, nil
	}
	enc, _ := ianaindex.IANA.Encoding(name)
	if enc == nil {
		return nil, fmt.Errorf("SoapDeck cannot read the encoding %q; save the file as UTF-8", name)
	}
	return convert(data, enc)
}

// DecodeAs is UTF8 for a document that comes with the name of its encoding, which counts more than the declaration. Without
// a name, or with a wrong one, the document says it itself. "utf-8" and "us-ascii" are often sent whatever the text is in.
func DecodeAs(data []byte, name string) ([]byte, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	marked := len(data) > 1 && (data[0] == 0xff && data[1] == 0xfe || data[0] == 0xfe && data[1] == 0xff || data[0] == '<' && data[1] == 0 || data[0] == 0 && data[1] == '<')
	if marked || bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) || name == "utf-8" || name == "utf8" || name == "us-ascii" {
		return UTF8(data)
	}
	if name == "utf-16" {
		return convert(data, unicode.UTF16(unicode.LittleEndian, unicode.UseBOM))
	}
	if enc, _ := ianaindex.IANA.Encoding(name); enc != nil {
		return convert(data, enc)
	}
	return UTF8(data)
}

func convert(data []byte, enc encoding.Encoding) ([]byte, error) {
	b, err := enc.NewDecoder().Bytes(data)
	if err != nil {
		return nil, err
	}
	return declareUTF8(b), nil
}

func declareUTF8(data []byte) []byte {
	loc := declaredEncoding.FindSubmatchIndex(data[:min(len(data), 1024)])
	if loc == nil || strings.EqualFold(string(data[loc[4]:loc[5]]), "utf-8") {
		return data
	}
	return append(append(append(make([]byte, 0, len(data)+8), data[:loc[4]]...), "UTF-8"...), data[loc[5]:]...)
}
