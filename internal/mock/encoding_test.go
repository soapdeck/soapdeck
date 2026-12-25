package mock

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

func TestRequestEncodings(t *testing.T) {
	mg := NewManager()
	defer mg.StopAll()
	st, err := mg.Start(Config{ID: "enc", Routes: []Route{{OpKey: "S/P/Find", InputNS: "http://x", InputName: "Find", Responses: []Response{
		{Name: "city", MatchType: "xpath", MatchValue: "string(//*:name)", Expected: "Žalec", Body: `<e:Envelope xmlns:e="http://schemas.xmlsoap.org/soap/envelope/"><e:Body><r>found ${req.name}</r></e:Body></e:Envelope>`},
		{Name: "other", Body: `<e:Envelope xmlns:e="http://schemas.xmlsoap.org/soap/envelope/"><e:Body><r>other</r></e:Body></e:Envelope>`},
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	const body = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Find xmlns="http://x"><name>Žalec</name></Find></s:Body></s:Envelope>`
	utf16 := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM)
	for name, tc := range map[string]struct {
		ct, decl string
		enc      encoding.Encoding
	}{
		"UTF-8":                       {"text/xml; charset=utf-8", "", encoding.Nop},
		"ISO-8859-2 in the header":    {"text/xml; charset=ISO-8859-2", "", charmap.ISO8859_2},
		"ISO-8859-2 declared":         {"text/xml", `<?xml version="1.0" encoding="ISO-8859-2"?>`, charmap.ISO8859_2},
		"windows-1250":                {"text/xml; charset=windows-1250", `<?xml version="1.0" encoding="windows-1250"?>`, charmap.Windows1250},
		"windows-1252":                {"text/xml; charset=windows-1252", `<?xml version="1.0" encoding="windows-1252"?>`, charmap.Windows1252},
		"UTF-16":                      {"text/xml; charset=utf-16", `<?xml version="1.0" encoding="UTF-16"?>`, utf16},
		"UTF-16, nothing in a header": {"text/xml", "", utf16},
	} {
		t.Run(name, func(t *testing.T) {
			b, err := tc.enc.NewEncoder().String(tc.decl + body)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := http.Post(st.URL, tc.ct, strings.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			out, _ := io.ReadAll(resp.Body)
			if !strings.Contains(string(out), "found Žalec") {
				t.Errorf("%d %s", resp.StatusCode, out)
			}
		})
	}
	if log := mg.Log("enc", false); len(log) == 0 || !strings.Contains(log[0].Request, "Žalec") {
		t.Errorf("the log does not show the text: %+v", log)
	}
}
