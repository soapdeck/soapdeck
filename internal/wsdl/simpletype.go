package wsdl

import (
	"encoding/base64"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soapdeck/soapdeck/internal/xmldom"
)

// stype is a simple type with its restrictions resolved. Values are compared by what they mean: 1 is 1.0, and 12:00Z is
// 13:00+01:00.
type stype struct {
	builtin string // the built-in type it comes from; "" when that is not known, and nothing is checked
	item    *stype // a list
	union   []*stype
	steps   []*xmldom.Node // the restrictions, base first
	space   string         // white space: preserve, replace or collapse
}

const (
	maxTypeDepth  = 50
	maxUnionTries = 10_000 // for one value: unions of unions grow quickly
)

func builtinType(name string) *stype {
	t := &stype{builtin: name, space: "collapse"}
	switch name {
	case "string", "anySimpleType", "anyType":
		t.space = "preserve"
	case "normalizedString":
		t.space = "replace"
	case "NMTOKENS", "IDREFS", "ENTITIES":
		t.builtin, t.item = "", builtinType(strings.TrimSuffix(name, "S"))
		if name == "ENTITIES" {
			t.item = builtinType("ENTITY")
		}
	}
	return t
}

func (v *validator) typeNamed(q qn, depth int) *stype {
	if q.ns == nsXSD {
		return builtinType(q.local)
	}
	if it := v.l.stypes[q]; it != nil {
		return v.typeOf(it.n, depth+1)
	}
	return &stype{space: "preserve"}
}

// typeOf resolves a simpleType element.
func (v *validator) typeOf(st *xmldom.Node, depth int) *stype {
	t, ok := v.types[st]
	if !ok {
		if v.types == nil {
			v.types = map[*xmldom.Node]*stype{}
		}
		v.types[st] = &stype{space: "preserve"} // in case the type is made of itself
		t = v.resolve(st, depth)
		v.types[st] = t
	}
	return t
}

func (v *validator) resolve(st *xmldom.Node, depth int) *stype {
	named := func(c *xmldom.Node, name string) *stype {
		q := qn{}
		q.ns, q.local = c.QName(name)
		return v.typeNamed(q, depth)
	}
	if depth <= maxTypeDepth {
		for _, c := range st.Children {
			switch c.Local {
			case "restriction":
				t := &stype{space: "preserve"}
				if b := c.Attr("base"); b != "" {
					t = named(c, b)
				} else if in := c.First("simpleType"); in != nil {
					t = v.typeOf(in, depth+1)
				}
				return t.restricted(c)
			case "list":
				item := &stype{space: "collapse"}
				if n := c.Attr("itemType"); n != "" {
					item = named(c, n)
				} else if in := c.First("simpleType"); in != nil {
					item = v.typeOf(in, depth+1)
				}
				return &stype{item: item, space: "collapse"}
			case "union":
				t := &stype{space: "preserve"} // each member has its own rule
				for _, n := range strings.Fields(c.Attr("memberTypes")) {
					t.union = append(t.union, named(c, n))
				}
				for _, in := range c.Elems("simpleType") {
					t.union = append(t.union, v.typeOf(in, depth+1))
				}
				return t
			}
		}
	}
	return &stype{space: "preserve"}
}

func (t *stype) restricted(r *xmldom.Node) *stype {
	out := *t
	out.steps = append(append([]*xmldom.Node{}, t.steps...), r)
	if w := r.First("whiteSpace"); w != nil {
		out.space = w.Attr("value")
	}
	return &out
}

var replaceSpace = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ")

func (t *stype) normalize(val string) string {
	switch t.space {
	case "replace":
		return replaceSpace.Replace(val)
	case "collapse":
		return strings.Join(strings.FieldsFunc(val, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }), " ")
	}
	return val
}

// value checks the text of an element or attribute, as it is in the message.
func (v *validator) value(val string, t *stype, path string) {
	v.tries = 0
	v.check(val, t, path)
}

func (v *validator) check(val string, t *stype, path string) {
	val = t.normalize(val)
	switch {
	case t.item != nil:
		for _, item := range strings.Fields(val) {
			if len(v.errs) > 25 {
				return
			}
			v.check(item, t.item, path)
		}
	case t.union != nil:
		if !v.anyOf(val, t.union, path) {
			v.errf(path, "value %q matches none of the union's member types", clip(val))
			return
		}
	case !validBuiltin(t.builtin, val):
		v.errf(path, "value %q is not a valid xs:%s", clip(val), t.builtin)
		return
	}
	for _, r := range t.steps {
		v.facets(val, t, r, path)
	}
}

func (v *validator) anyOf(val string, members []*stype, path string) bool {
	saved := v.errs
	defer func() { v.errs = saved }()
	for _, m := range members {
		if v.tries++; v.tries > maxUnionTries {
			return true
		}
		v.errs = nil
		if v.check(val, m, path); len(v.errs) == 0 {
			return true
		}
	}
	return false
}

// length is what the length facets count, or -1 where they do not apply.
func (t *stype) length(val string) (n int, unit string) {
	switch {
	case t.item != nil:
		return len(strings.Fields(val)), "items"
	case t.union != nil:
		return -1, ""
	case t.builtin == "hexBinary":
		return len(val) / 2, "bytes"
	case t.builtin == "base64Binary":
		b, _ := base64.StdEncoding.DecodeString(strings.ReplaceAll(val, " ", ""))
		return len(b), "bytes"
	case t.builtin == "QName" || t.builtin == "NOTATION" || kind(t.builtin) != "":
		return -1, ""
	}
	return utf8.RuneCountInString(val), "characters"
}

func (v *validator) facets(val string, t *stype, r *xmldom.Node, path string) {
	var enums, patterns []string
	length, unit := t.length(val)
	for _, f := range r.Children {
		fv := f.Attr("value")
		switch f.Local {
		case "enumeration":
			enums = append(enums, fv)
		case "pattern":
			patterns = append(patterns, fv)
		case "length", "minLength", "maxLength":
			n := atoiDefault(strings.TrimSpace(fv), -1)
			switch {
			case n < 0 || length < 0:
			case f.Local == "length" && length != n:
				v.errf(path, "value %q must be exactly %d %s", clip(val), n, unit)
			case f.Local == "minLength" && length < n:
				v.errf(path, "value %q is shorter than %d %s", clip(val), n, unit)
			case f.Local == "maxLength" && length > n:
				v.errf(path, "value %q is longer than %d %s", clip(val), n, unit)
			}
		case "totalDigits", "fractionDigits":
			n := atoiDefault(strings.TrimSpace(fv), -1)
			if n < 0 || kind(t.builtin) != "decimal" {
				continue
			}
			d := parseDecimal(val)
			if f.Local == "fractionDigits" && len(d.frac) > n {
				v.errf(path, "value %s has more than %d digits after the decimal point", clip(val), n)
			}
			if f.Local == "totalDigits" && len(d.int)+len(d.frac) > n {
				v.errf(path, "value %s has more than %d digits", clip(val), n)
			}
		case "minInclusive", "maxInclusive", "minExclusive", "maxExclusive":
			c, ok := compare(t.builtin, val, strings.TrimSpace(fv))
			if !ok {
				continue
			}
			if (f.Local == "minInclusive" && c < 0) || (f.Local == "maxInclusive" && c > 0) || (f.Local == "minExclusive" && c <= 0) ||
				(f.Local == "maxExclusive" && c >= 0) || c == unordered {
				v.errf(path, "value %s violates %s %s", clip(val), f.Local, clip(fv))
			}
		}
	}
	if len(enums) > 0 {
		found := false
		for _, e := range enums {
			if t.equal(val, t.normalize(e)) {
				found = true
				break
			}
		}
		if !found {
			for i := range enums {
				enums[i] = clip(enums[i])
			}
			v.errf(path, "value %q is not one of %s", clip(val), strings.Join(uniq(enums), ", "))
		}
	}
	if len(patterns) > 0 { // several patterns in one restriction are alternatives
		for _, p := range patterns {
			if re := compilePattern(p); re == nil || re.match(val) {
				return
			}
		}
		v.errf(path, "value %q does not match pattern %s", clip(val), clip(patterns[0]))
	}
}

// equal compares two values of a type.
func (t *stype) equal(a, b string) bool {
	if a == b {
		return true
	}
	switch {
	case t.item != nil:
		x, y := strings.Fields(a), strings.Fields(b)
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if !t.item.equal(x[i], y[i]) {
				return false
			}
		}
		return true
	case t.union != nil:
		for _, m := range t.union {
			if x, y := m.normalize(a), m.normalize(b); validBuiltin(m.builtin, x) && validBuiltin(m.builtin, y) && m.equal(x, y) {
				return true
			}
		}
		return false
	}
	switch t.builtin {
	case "hexBinary":
		return strings.EqualFold(a, b)
	case "base64Binary":
		return strings.ReplaceAll(a, " ", "") == strings.ReplaceAll(b, " ", "")
	case "boolean":
		return (a == "true" || a == "1") == (b == "true" || b == "1")
	case "QName": // the prefixes belong to different documents
		return a[strings.IndexByte(a, ':')+1:] == b[strings.IndexByte(b, ':')+1:]
	}
	if kind(t.builtin) != "" {
		c, ok := compare(t.builtin, a, b)
		return ok && c == 0
	}
	return false
}

// kind is how values of a built-in type are compared: decimal, float, date or duration; "" for text.
func kind(builtin string) string {
	if _, ok := intRanges[builtin]; ok {
		return "decimal"
	}
	switch builtin {
	case "decimal", "duration":
		return builtin
	case "float", "double":
		return "float"
	}
	if dateLayouts[builtin] != nil {
		return "date"
	}
	return ""
}

const unordered = 2 // the values cannot be compared, as with NaN

// compare returns -1, 0, 1 or unordered. ok is false when it cannot tell.
func compare(builtin, a, b string) (c int, ok bool) {
	switch kind(builtin) {
	case "decimal":
		if !reDecimal.MatchString(a) || !reDecimal.MatchString(b) {
			return 0, false
		}
		return parseDecimal(a).cmp(parseDecimal(b)), true
	case "float":
		x, ok1 := parseFloat(builtin, a)
		y, ok2 := parseFloat(builtin, b)
		if !ok1 || !ok2 {
			return 0, false
		}
		return cmpFloat(x, y), true
	case "date":
		x, xz, ok1 := parseDate(builtin, a)
		y, yz, ok2 := parseDate(builtin, b)
		if !ok1 || !ok2 {
			return 0, false
		}
		if xz == yz {
			return x.Compare(y), true
		}
		// without a time zone it could be up to 14 hours earlier or later
		if d := x.Sub(y); d > 14*time.Hour {
			return 1, true
		} else if d < -14*time.Hour {
			return -1, true
		}
	case "duration":
		x, ok1 := parseDuration(a)
		y, ok2 := parseDuration(b)
		if !ok1 || !ok2 {
			return 0, false
		}
		// a month has 28 to 31 days, so the order is only sure if it is the same for both
		lo, hi := cmpFloat(x.at(28), y.at(28)), cmpFloat(x.at(31), y.at(31))
		return lo, lo == hi
	}
	return 0, false
}

func cmpFloat(x, y float64) int {
	switch {
	case x < y:
		return -1
	case x > y:
		return 1
	case x == y || math.IsNaN(x) && math.IsNaN(y):
		return 0
	}
	return unordered
}

func parseFloat(builtin, s string) (float64, bool) {
	if !reFloat.MatchString(s) {
		return 0, false
	}
	bits := 64
	if builtin == "float" {
		bits = 32
	}
	f, _ := strconv.ParseFloat(s, bits) // out of range: infinity
	return f, true
}

// decimal is a number as its digits, without zeros that do not count. Numbers can be of any length.
type decimal struct {
	neg       bool
	int, frac string
}

func parseDecimal(s string) decimal {
	d := decimal{neg: strings.HasPrefix(s, "-")}
	d.int, d.frac, _ = strings.Cut(strings.TrimLeft(s, "+-"), ".")
	d.int, d.frac = strings.TrimLeft(d.int, "0"), strings.TrimRight(d.frac, "0")
	d.neg = d.neg && d.int+d.frac != ""
	return d
}

func (d decimal) cmp(e decimal) int {
	if d.neg != e.neg {
		if d.neg {
			return -1
		}
		return 1
	}
	c := len(d.int) - len(e.int)
	if c == 0 {
		c = strings.Compare(d.int, e.int)
	}
	if c == 0 {
		c = strings.Compare(d.frac, e.frac)
	}
	if d.neg {
		c = -c
	}
	return max(-1, min(1, c))
}

var dateLayouts = map[string][]string{
	"dateTime": {"2006-01-02T15:04:05"}, "date": {"2006-01-02"}, "time": {"15:04:05"}, "gYear": {"2006"}, "gYearMonth": {"2006-01"},
	"gMonth": {"--01"}, "gDay": {"---02"}, "gMonthDay": {"2006--01-02"},
}

var reZone = regexp.MustCompile(`(?:Z|[+-]\d{2}:\d{2})$`)

// parseDate returns the moment (in UTC when it has a time zone). It covers the years 0 to 9999.
func parseDate(builtin, s string) (t time.Time, zone, ok bool) {
	z := ""
	if builtin != "gYear" && builtin != "gYearMonth" && builtin != "date" || len(s) > 0 && (s[len(s)-1] == 'Z' || len(s) > 6 && s[len(s)-3] == ':') {
		z = reZone.FindString(s)
	}
	s = s[:len(s)-len(z)]
	if builtin == "gMonthDay" {
		s = "2024" + s // a leap year
	}
	days := 0
	if day, isMidnight := strings.CutSuffix(strings.TrimRight(strings.TrimSuffix(s, "."), "0"), "T24:00:"); isMidnight && builtin == "dateTime" {
		s, days = day+"T00:00:00", 1
	}
	t, err := time.Parse(dateLayouts[builtin][0], s)
	if err != nil {
		return t, false, false
	}
	t = t.AddDate(0, 0, days)
	if z != "" && z != "Z" {
		h, _ := strconv.Atoi(z[1:3])
		m, _ := strconv.Atoi(z[4:])
		off := time.Duration(h*60+m) * time.Minute
		if z[0] == '+' {
			off = -off
		}
		t = t.Add(off)
	}
	return t, z != "", true
}

// validDate checks what the form of a date leaves open: that there is such a day and time.
func validDate(builtin, s string) bool {
	if z := reZone.FindString(s); z != "" && z != "Z" && strings.Contains(z, ":") && (builtin != "time" || len(s) > 8) {
		if z[1:] > "14:00" || z[4:] > "59" {
			return false
		}
	}
	date, clock, both := strings.Cut(s, "T")
	if builtin == "time" {
		date, clock, both = "", s, true
	}
	if both {
		h, m, sec := clock[:2], clock[3:5], clock[6:8]
		if h > "24" || m > "59" || sec > "59" || h == "24" && strings.Trim(reZone.ReplaceAllString(clock[2:], ""), ":0.") != "" {
			return false
		}
	}
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	month, day, leap := 1, 1, true
	switch builtin {
	case "gMonth":
		month = num(date[2:4])
	case "gDay":
		day = num(date[3:5])
	case "gMonthDay":
		month, day = num(date[2:4]), num(date[5:7])
	case "date", "dateTime", "gYearMonth":
		rest := strings.TrimPrefix(date, "-")
		i := strings.IndexByte(rest, '-')
		year := rest[:i]
		month = num(rest[i+1 : i+3])
		if builtin != "gYearMonth" {
			day = num(rest[i+4 : i+6])
		}
		if len(year) > 9 { // only the end decides
			year = year[len(year)-4:]
		}
		y := num(year)
		leap = y%4 == 0 && (y%100 != 0 || y%400 == 0) || date[0] == '-' // how years before 1 count differs between XSD versions
	}
	if month < 1 || month > 12 || day < 1 {
		return false
	}
	days := [...]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}[month-1]
	if month == 2 && leap {
		days = 29
	}
	return day <= days
}

type duration struct{ months, seconds float64 }

func (d duration) at(days float64) float64 { return d.months*days*86400 + d.seconds }

var reDurationParts = regexp.MustCompile(`(\d+(?:\.\d+)?)([YMDHS])`)

func parseDuration(s string) (d duration, ok bool) {
	if !validBuiltin("duration", s) {
		return d, false
	}
	date, clock, _ := strings.Cut(s, "T")
	for i, part := range []string{date, clock} {
		for _, m := range reDurationParts.FindAllStringSubmatch(part, 6) {
			n, _ := strconv.ParseFloat(m[1], 64)
			switch m[2] {
			case "Y":
				d.months += 12 * n
			case "M":
				if i == 0 {
					d.months += n
				} else {
					d.seconds += 60 * n
				}
			case "D":
				d.seconds += 86400 * n
			case "H":
				d.seconds += 3600 * n
			case "S":
				d.seconds += n
			}
		}
	}
	if strings.HasPrefix(s, "-") {
		d.months, d.seconds = -d.months, -d.seconds
	}
	return d, true
}
