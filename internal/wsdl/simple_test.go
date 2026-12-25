package wsdl

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// simpleErrs checks a value against a type given as XSD, through the whole validator.
func simpleErrs(t *testing.T, typ, val string) []string {
	t.Helper()
	def := `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/" xmlns:t="urn:t" targetNamespace="urn:t">
<types><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t">` + typ + `</xs:schema></types>
<message name="In"><part name="p" element="t:v"/></message>
<portType name="P"><operation name="O"><input message="t:In"/></operation></portType>
<binding name="B" type="t:P"><soap:binding transport="http://schemas.xmlsoap.org/soap/http"/><operation name="O"><soap:operation soapAction=""/><input><soap:body use="literal"/></input></operation></binding>
<service name="S"><port name="Q" binding="t:B"><soap:address location="http://localhost/"/></port></service></definitions>`
	f := filepath.Join(t.TempDir(), "s.wsdl")
	if err := os.WriteFile(f, []byte(def), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSchema(f, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	errs, err := s.Validate("B", "O", `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><v xmlns="urn:t">`+val+`</v></s:Body></s:Envelope>`, true)
	if err != nil {
		t.Fatal(err)
	}
	return errs
}

func restriction(base, facets string) string {
	return `<xs:element name="v"><xs:simpleType><xs:restriction base="xs:` + base + `">` + facets + `</xs:restriction></xs:simpleType></xs:element>`
}

func facet(name, value string) string {
	return `<xs:` + name + ` value="` + strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;").Replace(value) + `"/>`
}

func TestSimpleValues(t *testing.T) {
	list := func(facets string) string {
		return `<xs:simpleType name="l"><xs:list itemType="xs:int"/></xs:simpleType><xs:element name="v"><xs:simpleType><xs:restriction base="t:l" xmlns:t="urn:t">` + facets + `</xs:restriction></xs:simpleType></xs:element>`
	}
	derived := `<xs:simpleType name="a"><xs:restriction base="xs:string"><xs:pattern value="[A-Z]+"/></xs:restriction></xs:simpleType><xs:simpleType name="b"><xs:restriction base="t:a" xmlns:t="urn:t"><xs:pattern value=".{2}"/></xs:restriction></xs:simpleType><xs:element name="v" type="t:b" xmlns:t="urn:t"/>`
	union := `<xs:element name="v"><xs:simpleType><xs:union memberTypes="xs:int xs:boolean"/></xs:simpleType></xs:element>`
	for _, c := range []struct {
		typ       string
		good, bad []string
	}{
		// patterns
		{restriction("string", facet("pattern", `\w+`)), []string{"Müller", "Čaščić", "注文", "a1", "10€"}, []string{"a b", "a-b", "a.b", ""}},
		{restriction("string", facet("pattern", `\d{2}`)), []string{"12", "٣٤"}, []string{"1", "1a"}},
		{restriction("string", facet("pattern", `^a$`)), []string{"^a$"}, []string{"a"}},
		{restriction("string", facet("pattern", `[^$]+\$[0-9.]+`)), []string{"US$1.5"}, []string{"$1", "US1"}},
		{restriction("string", facet("pattern", `[a-z-[aeiou]]+`)), []string{"xyz"}, []string{"xaz", "-"}},
		{restriction("string", facet("pattern", `[\w-[\d_]]+`)), []string{"abc"}, []string{"a1", "a_"}},
		{restriction("string", facet("pattern", `\i\c*`)), []string{"a-1.b:c", "_x"}, []string{"1a", "a b"}},
		{restriction("string", facet("pattern", `[\i-[:]][\c-[:]]*`)), []string{"a-1"}, []string{"a:b"}},
		{restriction("string", facet("pattern", `[\p{Lu}\s]+`)), []string{"Ä B"}, []string{"a"}},
		{restriction("string", facet("pattern", `\p{IsBasicLatin}*`)), []string{"abc", ""}, []string{"ä"}},
		{restriction("string", facet("pattern", `\P{IsBasicLatin}`)), []string{"ä"}, []string{"a"}},
		{restriction("string", facet("pattern", `a.c`)), []string{"abc"}, []string{"a\nc"}},
		{restriction("string", facet("pattern", `[A-Z0-9 ]{0,4000}`)), []string{"", "AB 1", strings.Repeat("A", 4000)}, []string{"a", strings.Repeat("A", 4001)}},
		{restriction("string", facet("pattern", `x[0-9]{1500}|y{2000,}`)), []string{"x" + strings.Repeat("7", 1500), strings.Repeat("y", 2500)}, []string{"x7", strings.Repeat("y", 1999), "x" + strings.Repeat("7", 1501)}},
		{restriction("string", facet("pattern", `.{1,100000}`)), []string{"a", strings.Repeat("a", 100000)}, []string{"", strings.Repeat("a", 100001)}},
		{restriction("string", facet("pattern", `(ab|c)+-?`)), []string{"abc-"}, []string{"a-"}},
		{restriction("string", facet("pattern", `[\-+*.\[\]\\^]+`)), []string{`-+*.[]\^`}, []string{"a"}},
		{restriction("string", facet("pattern", `a`)+facet("pattern", `b`)), []string{"a", "b"}, []string{"c"}},
		{restriction("int", facet("pattern", `\d+`)), []string{"5", " 5 "}, []string{"-5"}},
		{derived, []string{"AB"}, []string{"ABC", "ab"}},
		{restriction("string", facet("pattern", `(?=x)`)), []string{"not checked, as this is no XSD pattern"}, nil},
		// white space
		{restriction("string", facet("enumeration", "A")), []string{"A"}, []string{" A", "A ", "\nA"}},
		{restriction("string", facet("length", "5")), []string{"  abc", "Müler"}, []string{"abc"}},
		{restriction("token", facet("enumeration", "A B")), []string{"A B", "  A \n B "}, []string{"AB"}},
		{restriction("string", `<xs:whiteSpace value="collapse"/>`+facet("maxLength", "3")), []string{"  abc  "}, []string{"abcd"}},
		{restriction("normalizedString", facet("enumeration", "A B")), []string{"A\tB"}, []string{"A  B"}},
		// lengths count what the value is made of
		{restriction("base64Binary", facet("length", "4")), []string{"AAECAw==", "AAEC\n Aw=="}, []string{"AAEC", "AAECAw"}},
		{restriction("base64Binary", facet("maxLength", "3")), []string{"AAEC", ""}, []string{"AAECAw=="}},
		{restriction("hexBinary", facet("length", "2")), []string{"0aFF"}, []string{"0a", "0aF"}},
		{list(facet("length", "3")), []string{"1 2 3", " 10\n20 30 "}, []string{"1 2", "123"}},
		{list(facet("maxLength", "2")), []string{"1000 2000", ""}, []string{"1 2 3", "1 x"}},
		{list(facet("enumeration", "1 2")), []string{"1 2", "01  +2"}, []string{"2 1", "12"}},
		// values, not spellings
		{restriction("decimal", facet("enumeration", "1.0")+facet("enumeration", "-0.50")), []string{"1.0", "1", "+1.00", "01", "-.5"}, []string{"10", "0.5", ""}},
		{restriction("boolean", facet("pattern", `true|1`)), []string{"true", "1"}, []string{"false", "TRUE"}},
		{restriction("double", facet("enumeration", "1.5")+facet("enumeration", "INF")), []string{"15e-1", "INF"}, []string{"-INF", "1.6"}},
		{restriction("hexBinary", facet("enumeration", "0A")), []string{"0a"}, []string{"0b"}},
		{restriction("dateTime", facet("enumeration", "2026-01-01T12:00:00Z")), []string{"2026-01-01T13:00:00+01:00", "2026-01-01T12:00:00.000Z"}, []string{"2026-01-01T12:00:00+01:00"}},
		// numbers
		{restriction("decimal", facet("totalDigits", "4")+facet("fractionDigits", "2")), []string{"12.34", "0012.3400", "-99.99", "1234", "0"}, []string{"12.345", "123.45", "12345"}},
		{restriction("integer", facet("totalDigits", "3")), []string{"999", "-0999"}, []string{"1000"}},
		{restriction("decimal", facet("minInclusive", "-1.5")+facet("maxExclusive", "10")), []string{"-1.50", "9.999999999999999999999999", "0"}, []string{"-1.51", "10.0", "10", "11"}},
		{restriction("integer", facet("maxInclusive", "100000000000000000000000000000")), []string{"100000000000000000000000000000"}, []string{"100000000000000000000000000001"}},
		{restriction("double", facet("minExclusive", "0")), []string{"1e-300", "INF"}, []string{"0", "-1", "NaN"}},
		{`<xs:element name="v" type="xs:unsignedByte"/>`, []string{"0", "255", "+7", "-0", "007", " 7\n"}, []string{"256", "-1", "1.0", ""}},
		{`<xs:element name="v" type="xs:long"/>`, []string{"-9223372036854775808", "9223372036854775807"}, []string{"9223372036854775808", "-9223372036854775809"}},
		// dates
		{`<xs:element name="v" type="xs:date"/>`, []string{"2026-12-31", "2024-02-29", "2026-01-01Z", "2026-01-01+14:00", "12026-01-01", "-0044-03-15"}, []string{"2026-13-01", "2026-02-29", "2026-04-31", "2026-00-10", "2026-01-01+15:00", "2026-1-1"}},
		{`<xs:element name="v" type="xs:dateTime"/>`, []string{"2026-12-31T23:59:59.999", "2026-12-31T24:00:00"}, []string{"2026-12-31T25:00:00", "2026-12-31T24:00:01", "2026-12-31T10:60:00", "2026-12-31T10:00:60", "2026-12-31"}},
		{`<xs:element name="v" type="xs:gMonthDay"/>`, []string{"--02-29"}, []string{"--02-30", "--13-01"}},
		{restriction("date", facet("minInclusive", "2026-01-01")+facet("maxInclusive", "2026-12-31")), []string{"2026-01-01", "2026-06-01", "2026-12-31"}, []string{"2025-12-31", "2027-01-01", "1999-01-01"}},
		{restriction("dateTime", facet("maxExclusive", "2026-01-01T00:00:00Z")), []string{"2026-01-01T00:30:00+01:00", "2026-01-01T05:00:00"}, []string{"2026-01-01T00:00:00Z", "2025-12-31T23:30:00-01:00", "2026-01-02T00:00:00"}},
		{restriction("time", facet("minInclusive", "08:00:00")), []string{"08:00:00", "17:30:00"}, []string{"07:59:59"}},
		{restriction("gYear", facet("minInclusive", "2000")), []string{"2000", "2026"}, []string{"1999"}},
		{restriction("duration", facet("maxInclusive", "P1D")), []string{"PT24H", "PT5M", "-P5Y"}, []string{"P2D", "PT25H", "P1Y"}},
		// other built-in types
		{union, []string{"5", "true"}, []string{"x", "5.5"}},
		{`<xs:element name="v" type="xs:NMTOKENS"/>`, []string{"a 1 -b"}, []string{"a ,"}},
		{`<xs:element name="v" type="xs:Name"/>`, []string{"a:b"}, []string{"1a"}},
		{`<xs:element name="v" type="xs:string"/>`, []string{"", " a ", "x"}, nil},
		// a complex type with a simple value
		{`<xs:element name="v"><xs:complexType><xs:simpleContent><xs:extension base="xs:decimal"/></xs:simpleContent></xs:complexType></xs:element>`, []string{"1.5 "}, []string{"x"}},
		{`<xs:complexType name="c"><xs:simpleContent><xs:extension base="xs:decimal"/></xs:simpleContent></xs:complexType><xs:element name="v"><xs:complexType><xs:simpleContent><xs:restriction base="t:c" xmlns:t="urn:t"><xs:maxInclusive value="9"/></xs:restriction></xs:simpleContent></xs:complexType></xs:element>`, []string{"9.0"}, []string{"9.1", "x"}},
	} {
		for _, v := range c.good {
			if errs := simpleErrs(t, c.typ, v); len(errs) > 0 {
				t.Errorf("%s\n  %q is valid, but: %.300s", c.typ, clip(v), errs)
			}
		}
		for _, v := range c.bad {
			if errs := simpleErrs(t, c.typ, v); len(errs) == 0 {
				t.Errorf("%s\n  %q was accepted", c.typ, clip(v))
			}
		}
	}
}

// A schema or a reply made to keep the check busy.
func TestSimpleValuesOfAHostileSchema(t *testing.T) {
	digits := strings.Repeat("9", 2_000_000)
	for name, c := range map[string][2]string{
		"long number":       {restriction("decimal", facet("maxInclusive", digits)+facet("totalDigits", "5")+facet("enumeration", digits)), digits},
		"long integer":      {`<xs:element name="v" type="xs:int"/>`, digits},
		"huge exponent":     {restriction("double", facet("maxInclusive", "1e999999999")), "1e999999999"},
		"exponent in facet": {restriction("decimal", facet("maxInclusive", "1e999999999")), "5"},
		"nested repeats":    {restriction("string", facet("pattern", `((a{1000}){1000}){1000}`)), "a"},
		"huge repeat":       {restriction("string", facet("pattern", `(ab|a){1,2000000000}`)), strings.Repeat("a", 10000)},
		"many repeats":      {restriction("string", facet("pattern", strings.Repeat(`\w{0,4000}`, 200))), strings.Repeat("a", 10000)},
		"deep groups":       {restriction("string", facet("pattern", strings.Repeat("(", 5000)+"a"+strings.Repeat(")", 5000))), "a"},
		"bad patterns":      {restriction("string", facet("pattern", `[`)+facet("pattern", `a{`)+facet("pattern", `\`)+facet("pattern", `[a-`)+facet("pattern", `)`)+facet("pattern", `*`)+facet("pattern", `[z-a]`)+facet("pattern", `a{3,1}`)+facet("pattern", `[a-z-[`)+facet("pattern", `\p{`)+facet("pattern", `a{99999999999999999999}`)), "a"},
		"type of itself":    {`<xs:simpleType name="a"><xs:restriction base="t:a" xmlns:t="urn:t"/></xs:simpleType><xs:element name="v" type="t:a" xmlns:t="urn:t"/>`, "x"},
		"union of itself":   {`<xs:simpleType name="a"><xs:union memberTypes="t:a t:a t:a t:a" xmlns:t="urn:t"/></xs:simpleType><xs:element name="v" type="t:a" xmlns:t="urn:t"/>`, "x"},
		"wide unions": {func() string {
			var b strings.Builder
			for l := range 6 {
				for i := range 60 {
					var m []string
					for j := range 60 {
						m = append(m, fmt.Sprintf("t:u%d_%d", l+1, j))
					}
					if l == 5 {
						m = []string{"xs:int"}
					}
					fmt.Fprintf(&b, `<xs:simpleType name="u%d_%d"><xs:union xmlns:t="urn:t" memberTypes="%s"/></xs:simpleType>`, l, i, strings.Join(m, " "))
				}
			}
			return b.String() + `<xs:element name="v" type="t:u0_0" xmlns:t="urn:t"/>`
		}(), "x"},
		"list of itself": {`<xs:simpleType name="a"><xs:list itemType="t:a" xmlns:t="urn:t"/></xs:simpleType><xs:element name="v" type="t:a" xmlns:t="urn:t"/>`, "x y z"},
	} {
		start := time.Now()
		simpleErrs(t, c[0], c[1])
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: took %s", name, d)
		} else {
			t.Log(fmt.Sprintf("%-18s %s", name, d.Round(time.Millisecond)))
		}
	}
}

// A reply with many rows, each on a line of its own.
func TestLargeRepliesAreCheckedQuickly(t *testing.T) {
	typ := `<xs:element name="v"><xs:complexType><xs:sequence><xs:element name="row" maxOccurs="unbounded"><xs:complexType><xs:sequence><xs:element name="n"><xs:simpleType><xs:restriction base="xs:string"><xs:pattern value="[\w ]+"/></xs:restriction></xs:simpleType></xs:element></xs:sequence><xs:attribute name="id" type="xs:int"/></xs:complexType></xs:element></xs:sequence></xs:complexType></xs:element>`
	start := time.Now()
	errs := simpleErrs(t, typ, strings.Repeat("\n  <row xmlns=\"\" id=\"7\">\n    <n>Müller 1</n>\n  </row>", 50_000))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("took %s", d)
	} else {
		t.Log(d)
	}
}
