package wsdl

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// XSD patterns are regular expressions of their own: they always cover the whole value, ^ and $ are ordinary characters,
// \w and \d include the letters and digits of every script, and one class can be subtracted from another. compilePattern
// translates them to Go's.

type pattern struct {
	re *regexp.Regexp
	// for a pattern that is one character repeated many times, which would be too large for re: the number of times
	counted  bool
	min, max int // max < 0: any number
}

func (p *pattern) match(s string) bool {
	if p.counted {
		if n := utf8.RuneCountInString(s); n < p.min || p.max >= 0 && n > p.max {
			return false
		}
	}
	return p.re.MatchString(s)
}

var patternCache sync.Map

// compilePattern returns nil for something that is not an XSD pattern, or too large. It is not checked then.
func compilePattern(src string) *pattern {
	if p, ok := patternCache.Load(src); ok {
		return p.(*pattern)
	}
	var p *pattern
	if len(src) <= 64<<10 {
		x := &patternReader{in: []rune(src)}
		if out, ok := x.translate(); ok {
			if re, err := regexp.Compile(`^(?:` + out + `)$`); err == nil {
				p = &pattern{re: re, counted: x.counted, min: x.min, max: x.max}
			}
		}
	}
	patternCache.Store(src, p)
	return p
}

type patternReader struct {
	in       []rune
	at       int
	counted  bool
	min, max int
}

func (x *patternReader) translate() (string, bool) {
	var out strings.Builder
	atom, single := -1, false // where the last atom starts in out, and whether it is one character
	var groups []int
	set := func(s runeSet) { atom, single = out.Len(), true; out.WriteString(s.String()) }
	for x.at < len(x.in) {
		c := x.in[x.at]
		x.at++
		switch c {
		case '\\':
			s, ok := x.escape()
			if !ok {
				return "", false
			}
			set(s)
		case '[':
			s, ok := x.class(0)
			if !ok {
				return "", false
			}
			set(s)
		case '.':
			set(runeSet{{'\n', '\n'}, {'\r', '\r'}}.not())
		case '(':
			groups = append(groups, out.Len())
			out.WriteString("(?:")
			atom = -1
		case ')':
			if len(groups) == 0 {
				return "", false
			}
			atom, single, groups = groups[len(groups)-1], false, groups[:len(groups)-1]
			out.WriteByte(')')
		case '|':
			out.WriteByte('|')
			atom = -1
		case '?', '*', '+', '{':
			if atom < 0 {
				return "", false
			}
			lo, hi := 0, -1
			switch c {
			case '?':
				hi = 1
			case '+':
				lo = 1
			case '{':
				var ok bool
				if lo, hi, ok = x.quantity(); !ok {
					return "", false
				}
			}
			text := out.String()
			head, body := text[:atom], text[atom:]
			if single && head == "" && x.at == len(x.in) && max(lo, hi) > 1000 {
				x.counted, x.min, x.max = true, lo, hi
				return body + "*", true
			}
			rep, ok := repeat(body, lo, hi)
			if !ok {
				return "", false
			}
			out.Reset()
			out.WriteString(head)
			out.WriteString(rep)
			atom = -1 // no second quantifier: that means something else in Go
		case ']', '}':
			return "", false
		default:
			atom, single = out.Len(), true
			out.WriteString(regexp.QuoteMeta(string(c)))
		}
		if out.Len() > 1<<20 {
			return "", false
		}
	}
	return out.String(), len(groups) == 0
}

// repeat writes a quantifier. Go allows at most 1000 in one, so larger ones become several.
func repeat(atom string, lo, hi int) (string, bool) {
	switch {
	case lo == 0 && hi < 0:
		return atom + "*", true
	case lo == 1 && hi < 0:
		return atom + "+", true
	case lo == 0 && hi == 1:
		return atom + "?", true
	}
	if lo > 5000 || hi > 5000 {
		return "", false
	}
	var out strings.Builder
	out.WriteString("(?:")
	for n := lo; n > 0; n -= 1000 {
		out.WriteString(atom + "{" + strconv.Itoa(min(n, 1000)) + "}")
	}
	if hi < 0 {
		out.WriteString(atom + "*")
	}
	for n := hi - lo; n > 0; n -= 1000 {
		out.WriteString(atom + "{0," + strconv.Itoa(min(n, 1000)) + "}")
	}
	return out.String() + ")", true
}

// quantity reads the rest of {n}, {n,} or {n,m}.
func (x *patternReader) quantity() (lo, hi int, ok bool) {
	end := slices.Index(x.in[x.at:], '}')
	if end < 0 {
		return 0, 0, false
	}
	a, b, two := strings.Cut(string(x.in[x.at:x.at+end]), ",")
	x.at += end + 1
	num := func(s string) int {
		if s == "" || strings.Trim(s, "0123456789") != "" {
			return -1
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return 1<<31 - 1
		}
		return min(n, 1<<31-1)
	}
	lo = num(a)
	switch {
	case !two:
		hi = lo
	case b == "":
		return lo, -1, lo >= 0
	default:
		hi = num(b)
	}
	return lo, hi, lo >= 0 && hi >= lo
}

// class reads the rest of [...], with nested classes that are subtracted.
func (x *patternReader) class(depth int) (runeSet, bool) {
	if depth > 20 {
		return nil, false
	}
	var s runeSet
	negate := x.peek(0) == '^'
	if negate {
		x.at++
	}
	for first := true; x.at < len(x.in); first = false {
		c := x.in[x.at]
		x.at++
		if c == ']' && !first {
			if negate {
				s = s.not()
			}
			return s, true
		}
		if c == '-' && x.peek(0) == '[' && !first {
			x.at++
			sub, ok := x.class(depth + 1)
			if !ok || x.peek(0) != ']' {
				return nil, false
			}
			x.at++
			if negate {
				s = s.not()
			}
			return s.minus(sub), true
		}
		if c == '[' || c == ']' {
			return nil, false
		}
		if c == '\\' {
			e, ok := x.escape()
			if !ok {
				return nil, false
			}
			if len(e) != 1 || e[0][0] != e[0][1] { // a class such as \d cannot start a range
				s = append(s, e...)
				continue
			}
			c = e[0][0]
		}
		hi := c
		if x.peek(0) == '-' && x.peek(1) != ']' && x.peek(1) != '[' && x.peek(1) != 0 {
			x.at++
			hi = x.in[x.at]
			x.at++
			if hi == '\\' {
				e, ok := x.escape()
				if !ok || len(e) != 1 || e[0][0] != e[0][1] {
					return nil, false
				}
				hi = e[0][0]
			}
			if hi < c {
				return nil, false
			}
		}
		s = append(s, [2]rune{c, hi})
	}
	return nil, false
}

func (x *patternReader) peek(n int) rune {
	if x.at+n < len(x.in) {
		return x.in[x.at+n]
	}
	return 0
}

// escape reads what follows a backslash.
func (x *patternReader) escape() (runeSet, bool) {
	if x.at >= len(x.in) {
		return nil, false
	}
	c := x.in[x.at]
	x.at++
	one := func(r rune) (runeSet, bool) { return runeSet{{r, r}}, true }
	switch c {
	case 'n':
		return one('\n')
	case 'r':
		return one('\r')
	case 't':
		return one('\t')
	case 's':
		return spaceSet, true
	case 'S':
		return spaceSet.not(), true
	case 'd':
		return tableSet(unicode.Nd), true
	case 'D':
		return tableSet(unicode.Nd).not(), true
	case 'w':
		return wordSet(), true
	case 'W':
		return wordSet().not(), true
	case 'i':
		return nameStart, true
	case 'I':
		return nameStart.not(), true
	case 'c':
		return nameSet, true
	case 'C':
		return nameSet.not(), true
	case 'p', 'P':
		end := slices.Index(x.in[x.at:], '}')
		if x.peek(0) != '{' || end < 0 {
			return nil, false
		}
		name := string(x.in[x.at+1 : x.at+end])
		x.at += end + 1
		var s runeSet
		if block, ok := strings.CutPrefix(name, "Is"); ok {
			r, ok := blocks[block]
			if !ok {
				return nil, false
			}
			s = runeSet{r}
		} else {
			t := unicode.Categories[name]
			if t == nil {
				return nil, false
			}
			s = tableSet(t)
		}
		if c == 'P' {
			s = s.not()
		}
		return s, true
	}
	if strings.ContainsRune(`\|.-^?*+{}()[]$`, c) {
		return one(c)
	}
	return nil, false
}

// runeSet is a set of characters as ranges, in any order.
type runeSet [][2]rune

func (s runeSet) sorted() runeSet {
	s = slices.Clone(s)
	slices.SortFunc(s, func(a, b [2]rune) int { return int(a[0] - b[0]) })
	out := s[:0]
	for _, r := range s {
		if n := len(out); n > 0 && r[0] <= out[n-1][1]+1 {
			out[n-1][1] = max(out[n-1][1], r[1])
			continue
		}
		out = append(out, r)
	}
	return out
}

func (s runeSet) not() runeSet {
	var out runeSet
	next := rune(0)
	for _, r := range s.sorted() {
		if r[0] > next {
			out = append(out, [2]rune{next, r[0] - 1})
		}
		next = r[1] + 1
	}
	if next <= unicode.MaxRune {
		out = append(out, [2]rune{next, unicode.MaxRune})
	}
	return out
}

// minus is what is in s but not in t.
func (s runeSet) minus(t runeSet) runeSet { return append(slices.Clone(s.not()), t...).not() }

func (s runeSet) String() string {
	var b strings.Builder
	b.WriteByte('[')
	for _, r := range s.sorted() {
		b.WriteString(`\x{` + strconv.FormatInt(int64(r[0]), 16) + `}-\x{` + strconv.FormatInt(int64(r[1]), 16) + `}`)
	}
	if b.Len() == 1 {
		return `[^\x{0}-\x{10FFFF}]` // nothing
	}
	return b.String() + "]"
}

func tableSet(t *unicode.RangeTable) (s runeSet) {
	add := func(lo, hi, stride rune) {
		if stride == 1 {
			s = append(s, [2]rune{lo, hi})
			return
		}
		for r := lo; r <= hi; r += stride {
			s = append(s, [2]rune{r, r})
		}
	}
	for _, r := range t.R16 {
		add(rune(r.Lo), rune(r.Hi), rune(r.Stride))
	}
	for _, r := range t.R32 {
		add(rune(r.Lo), rune(r.Hi), rune(r.Stride))
	}
	return s.sorted()
}

var (
	spaceSet = runeSet{{' ', ' '}, {'\t', '\n'}, {'\r', '\r'}}
	// \w is everything except punctuation, separators and "other"
	wordSet = sync.OnceValue(func() runeSet {
		return append(append(tableSet(unicode.P), tableSet(unicode.Z)...), tableSet(unicode.C)...).not()
	})
	// the characters of XML names
	nameStart = runeSet{{':', ':'}, {'A', 'Z'}, {'_', '_'}, {'a', 'z'}, {0xC0, 0xD6}, {0xD8, 0xF6}, {0xF8, 0x2FF}, {0x370, 0x37D}, {0x37F, 0x1FFF},
		{0x200C, 0x200D}, {0x2070, 0x218F}, {0x2C00, 0x2FEF}, {0x3001, 0xD7FF}, {0xF900, 0xFDCF}, {0xFDF0, 0xFFFD}, {0x10000, 0xEFFFF}}
	nameSet = append(slices.Clone(nameStart), runeSet{{'-', '.'}, {'0', '9'}, {0xB7, 0xB7}, {0x300, 0x36F}, {0x203F, 0x2040}}...)
)

// blocks are the Unicode blocks that schemas name, as \p{IsBasicLatin}. A pattern with another one is not checked.
var blocks = map[string][2]rune{
	"BasicLatin": {0, 0x7F}, "Latin-1Supplement": {0x80, 0xFF}, "LatinExtended-A": {0x100, 0x17F}, "LatinExtended-B": {0x180, 0x24F},
	"IPAExtensions": {0x250, 0x2AF}, "SpacingModifierLetters": {0x2B0, 0x2FF}, "CombiningDiacriticalMarks": {0x300, 0x36F},
	"Greek": {0x370, 0x3FF}, "GreekandCoptic": {0x370, 0x3FF}, "Cyrillic": {0x400, 0x4FF}, "Armenian": {0x530, 0x58F}, "Hebrew": {0x590, 0x5FF},
	"Arabic": {0x600, 0x6FF}, "Devanagari": {0x900, 0x97F}, "Thai": {0xE00, 0xE7F}, "Georgian": {0x10A0, 0x10FF}, "HangulJamo": {0x1100, 0x11FF},
	"LatinExtendedAdditional": {0x1E00, 0x1EFF}, "GreekExtended": {0x1F00, 0x1FFF}, "GeneralPunctuation": {0x2000, 0x206F},
	"SuperscriptsandSubscripts": {0x2070, 0x209F}, "CurrencySymbols": {0x20A0, 0x20CF}, "LetterlikeSymbols": {0x2100, 0x214F}, "NumberForms": {0x2150, 0x218F},
	"Arrows": {0x2190, 0x21FF}, "MathematicalOperators": {0x2200, 0x22FF}, "BoxDrawing": {0x2500, 0x257F}, "CJKSymbolsandPunctuation": {0x3000, 0x303F},
	"Hiragana": {0x3040, 0x309F}, "Katakana": {0x30A0, 0x30FF}, "CJKUnifiedIdeographs": {0x4E00, 0x9FFF}, "HangulSyllables": {0xAC00, 0xD7A3},
	"HalfwidthandFullwidthForms": {0xFF00, 0xFFEF},
}
