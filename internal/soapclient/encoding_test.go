package soapclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/unicode"
)

// replyEnvelope has a fault, so that the text is also read out of the message.
func replyEnvelope(declaration, text string) string {
	return declaration + `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Server</faultcode><faultstring>` + text + `</faultstring></s:Fault></s:Body></s:Envelope>`
}

func TestReplyEncodings(t *testing.T) {
	decl := func(name string) string { return `<?xml version="1.0" encoding="` + name + `"?>` }
	enc := func(e encoding.Encoding, s string) string {
		b, err := e.NewEncoder().String(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	le, be := unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM), unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM)
	for name, tc := range map[string]struct{ ct, body, want string }{
		"Latin-1, only declared":           {"text/xml", enc(charmap.ISO8859_1, replyEnvelope(decl("ISO-8859-1"), "café")), "café"},
		"Latin-1, only in the header":      {"text/xml; charset=ISO-8859-1", enc(charmap.ISO8859_1, replyEnvelope("", "café")), "café"},
		"Latin-1, header says UTF-8":       {"text/xml; charset=utf-8", enc(charmap.ISO8859_1, replyEnvelope(decl("ISO-8859-1"), "café")), "café"},
		"Latin-1, header says ASCII":       {"text/xml; charset=us-ascii", enc(charmap.ISO8859_1, replyEnvelope(decl("ISO-8859-1"), "café")), "café"},
		"ISO-8859-2, header":               {"text/xml; charset=iso-8859-2", enc(charmap.ISO8859_2, replyEnvelope(decl("ISO-8859-2"), "Žižek")), "Žižek"},
		"ISO-8859-2, only declared":        {"text/xml", enc(charmap.ISO8859_2, replyEnvelope(decl("ISO-8859-2"), "Žižek")), "Žižek"},
		"windows-1250, header":             {`text/xml; charset="windows-1250"`, enc(charmap.Windows1250, replyEnvelope("", "Žižek")), "Žižek"},
		"Shift_JIS, declared":              {"text/xml", enc(japanese.ShiftJIS, replyEnvelope(decl("Shift_JIS"), "東京")), "東京"},
		"UTF-16 with a mark":               {"text/xml; charset=utf-16", "\xff\xfe" + enc(le, replyEnvelope(decl("UTF-16"), "Žižek")), "Žižek"},
		"UTF-16 big-endian without a mark": {"text/xml", enc(be, replyEnvelope(decl("UTF-16"), "Žižek")), "Žižek"},
		"UTF-16BE, header":                 {"text/xml; charset=utf-16be", enc(be, replyEnvelope("", "Žižek")), "Žižek"},
		"UTF-8":                            {"text/xml; charset=utf-8", replyEnvelope(decl("UTF-8"), "Žižek 東京"), "Žižek 東京"},
		"UTF-8 with a mark":                {"text/xml", "\xef\xbb\xbf" + replyEnvelope(decl("utf-8"), "Žižek"), "Žižek"},
		"unknown name in the header":       {"text/xml; charset=nonsense", replyEnvelope("", "Žižek"), "Žižek"},
		"unknown name declared":            {"text/xml", replyEnvelope(decl("nonsense"), "Žižek"), "Žižek"},
		"multipart, declared in the part": {`multipart/related; boundary=b; type="text/xml"`,
			"--b\r\nContent-Type: text/xml; charset=iso-8859-2\r\n\r\n" + enc(charmap.ISO8859_2, replyEnvelope("", "Žižek")) + "\r\n--b--\r\n", "Žižek"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.ct)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			resp, err := Send(context.Background(), Request{Endpoint: srv.URL, Body: "<x/>"})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(resp.Body, ">"+tc.want+"<") {
				t.Errorf("shown as %q", resp.Body)
			}
			if resp.Fault == nil || resp.Fault.Reason != tc.want {
				t.Errorf("fault: %+v", resp.Fault)
			}
		})
	}
}

// What cannot be decoded is shown as it came.
func TestReplyThatIsNotText(t *testing.T) {
	for _, tc := range []struct{ ct, body string }{
		{"application/pdf", "%PDF-1.4 \xff\xfa\x00"}, {"text/xml", `<?xml version="1.0" encoding="EBCDIC-X"?><a>` + "\xe9</a>"}, {"text/plain; charset=iso-8859-1", ""}, {"", ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", tc.ct)
			_, _ = w.Write([]byte(tc.body))
		}))
		resp, err := Send(context.Background(), Request{Endpoint: srv.URL, Body: "<x/>"})
		srv.Close()
		if err != nil || resp.Body != tc.body {
			t.Errorf("%s: %+v, %v", tc.ct, resp, err)
		}
	}
}
