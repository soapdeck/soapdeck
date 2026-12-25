package xmldom

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/unicode"
)

func TestTextIsCollectedAcrossChildren(t *testing.T) {
	n, err := Parse(strings.NewReader("<a> one <b>x<![CDATA[<y>]]></b> two<c/> three </a>"))
	if err != nil {
		t.Fatal(err)
	}
	if n.Text != " one  two three " || n.Children[0].Text != "x<y>" || n.Children[1].Text != "" {
		t.Fatalf("%q %q %q", n.Text, n.Children[0].Text, n.Children[1].Text)
	}
}

// 100,000 rows on lines of their own took ten seconds or more when every line break copied the text collected so far.
func TestManyRowsTakeLinearTime(t *testing.T) {
	src := "<rows>" + strings.Repeat("\n  <row>1</row>", 100_000) + "\n</rows>"
	start := time.Now()
	n, err := Parse(strings.NewReader(src))
	if err != nil || len(n.Children) != 100_000 || len(n.Text) != 100_000*3+1 {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("took %s", d)
	}
}

func TestParseBytesReadsTheDeclaredEncoding(t *testing.T) {
	const text = "Müller"
	enc := func(e encoding.Encoding, s string) []byte {
		b, err := e.NewEncoder().Bytes([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	doc := func(name, text string) string {
		return `<?xml version="1.0" encoding="` + name + `"?><a n="` + text + `">` + text + `</a>`
	}
	utf16 := func(e unicode.Endianness, b unicode.BOMPolicy) encoding.Encoding { return unicode.UTF16(e, b) }
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"UTF-8":                       {[]byte(doc("UTF-8", text)), text},
		"no declaration":              {[]byte("<a>" + text + "</a>"), text},
		"UTF-8 with a mark":           {[]byte("\ufeff" + doc("utf-8", text)), text},
		"a mark beats the name":       {[]byte("\ufeff" + doc("iso-8859-1", text)), text},
		"ISO-8859-1":                  {enc(charmap.ISO8859_1, doc("ISO-8859-1", text)), text},
		"single quotes":               {enc(charmap.ISO8859_1, `<?xml version='1.0' encoding='iso-8859-1' ?><a>`+text+`</a>`), text},
		"windows-1252":                {enc(charmap.Windows1252, doc("windows-1252", "Preis €")), "Preis €"},
		"ISO-8859-2":                  {enc(charmap.ISO8859_2, doc("ISO-8859-2", "Čaščić")), "Čaščić"},
		"windows-1250":                {enc(charmap.Windows1250, doc("Windows-1250", "Žižek")), "Žižek"},
		"Shift_JIS":                   {enc(japanese.ShiftJIS, doc("Shift_JIS", "注文")), "注文"},
		"ISO-2022-JP":                 {enc(japanese.ISO2022JP, doc("ISO-2022-JP", "注文")), "注文"},
		"says ISO-8859-1 but isn't":   {[]byte(doc("ISO-8859-1", text)), text},
		"UTF-16 LE":                   {enc(utf16(unicode.LittleEndian, unicode.UseBOM), doc("UTF-16", text)), text},
		"UTF-16 BE":                   {enc(utf16(unicode.BigEndian, unicode.UseBOM), doc("utf-16", text)), text},
		"UTF-16 LE without a mark":    {enc(utf16(unicode.LittleEndian, unicode.IgnoreBOM), doc("UTF-16LE", text)), text},
		"UTF-16 BE without a mark":    {enc(utf16(unicode.BigEndian, unicode.IgnoreBOM), doc("UTF-16BE", text)), text},
		"says UTF-16 but isn't":       {[]byte(doc("UTF-16", text)), text},
		"unknown name, plain letters": {[]byte(doc("x-odd", "Mueller")), "Mueller"},
	} {
		n, err := ParseBytes(c.data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if n.Text != c.want || (n.Attr("n") != "" && n.Attr("n") != c.want) {
			t.Errorf("%s: %q %q", name, n.Text, n.Attr("n"))
		}
		b, err := UTF8(c.data)
		if err != nil {
			t.Fatal(err)
		}
		again, err := ParseBytes(b)
		if err != nil || again.Text != c.want { // a converted file must not be converted a second time
			t.Errorf("%s: converted twice: %v %q", name, err, b)
		}
	}
	if _, err := ParseBytes([]byte("<?xml version=\"1.0\" encoding=\"x-odd\"?><a>M\xfcller</a>")); err == nil || !strings.Contains(err.Error(), "x-odd") {
		t.Errorf("an unknown encoding must be named: %v", err)
	}
	for _, b := range [][]byte{nil, {0xff, 0xfe}, {0xfe, 0xff, 0}, {'<', 0}, {0, '<'}, []byte(`<?xml encoding="`)} {
		if _, err := ParseBytes(b); err == nil {
			t.Errorf("%q: no error", b)
		}
	}
}
