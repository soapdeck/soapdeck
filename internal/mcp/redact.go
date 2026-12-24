package mcp

import (
	"encoding/base64"
	"fmt"
	"html"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/soapdeck/soapdeck/internal/secrets"
	"github.com/soapdeck/soapdeck/internal/suite"
)

// This file keeps stored values out of what the agent reads. SoapDeck fills them in when it sends, so they can come
// back in a response, an error or the history. There the agent sees ${name} instead of a variable's value, and
// (hidden) instead of a saved password, token or key.

const hidden = "(hidden)"

// sentCredentials are words in the names of elements and attributes that hold a password, token or key.
const sentCredentials = `passw|passphrase|passcode|pwd|secret|token|api_?key|credential`

var (
	// credential matches names of headers and variables whose value is probably a password, token or key.
	credential = regexp.MustCompile(`(?i)auth|cookie|jwt|key|pin$|session|signature|` + sentCredentials)
	// sentCredential matches a value in a sent message that probably is one, by the name of its element or attribute.
	sentCredential = regexp.MustCompile(`(?i)(<(?:[\w.-]+:)?[\w.-]*(?:` + sentCredentials + `)[\w.-]*(?:\s[^<>]*)?>|\s[\w.:-]*(?:` + sentCredentials + `)[\w.-]*\s*=\s*["'])([^<"']+)`)
	// onlyVariable matches a value that is just a variable, maybe after a word such as Bearer. It gives nothing away.
	onlyVariable = regexp.MustCompile(`(?i)^\s*(?:(?:apikey|basic|bearer|key|token)\s+)?\$\{[^}]+\}\s*$`)
	// login matches user name and password in an address such as http://user:password@host.
	login = regexp.MustCompile(`://([^/?#\s:@<>"']*):([^/?#\s@<>"']+)@`)
	// harmless matches values that would only make results hard to read if they were hidden: yes and no, and web
	// addresses without a login, a query or something like a token in the path.
	harmless = regexp.MustCompile(`(?i)^(?:true|false|null|none|https?://[^/?#@\s]+(?:/(?:[a-z._~-]*|[\w.~-]{0,15}))*)$`)
	// smallNumber matches numbers of up to five digits. They are harmless too, unless the name says otherwise.
	smallNumber = regexp.MustCompile(`^[.,:/+ -]*(?:\d[.,:/+ -]*){0,5}$`)
)

// vault collects the stored values from the documents of a workspace.
type vault struct {
	secrets []string    // these two can contain variables
	logins  [][2]string // user name and password
	envs    []suite.Env
}

func (c *vault) add(doc any) {
	switch t := doc.(type) {
	case []any:
		for _, x := range t {
			c.add(x)
		}
	case map[string]any:
		str := func(k string) string { s, _ := t[k].(string); return s }
		if credential.MatchString(str("k")) { // a header, or a variable of a suite
			c.addHeader(str("v"))
		}
		if str("password") != "" {
			c.logins = append(c.logins, [2]string{str("username"), str("password")})
		}
		for k, x := range t {
			if vars, ok := x.(map[string]any); ok && k == "vars" {
				e := suite.Env{ID: str("id"), Vars: map[string]string{}}
				for name, v := range vars {
					e.Vars[name] = fmt.Sprint(v)
				}
				c.envs = append(c.envs, e)
			} else if s, ok := x.(string); !ok {
				c.add(x)
			} else if secrets.IsSecretKey(k) {
				c.secrets = append(c.secrets, s)
			} else {
				for _, m := range login.FindAllStringSubmatch(s, -1) {
					user, _ := url.PathUnescape(m[1])
					pass, _ := url.PathUnescape(m[2])
					c.secrets, c.logins = append(c.secrets, pass), append(c.logins, [2]string{user, pass})
				}
			}
		}
	}
}

// addHeader adds the secret part of a header's value: what follows a word such as Bearer, and the login in Basic.
func (c *vault) addHeader(v string) {
	c.secrets = append(c.secrets, v)
	scheme, rest, ok := strings.Cut(strings.TrimSpace(v), " ")
	if !ok {
		return
	}
	c.secrets = append(c.secrets, rest)
	if plain, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rest)); err == nil && strings.EqualFold(scheme, "Basic") {
		if user, pass, ok := strings.Cut(string(plain), ":"); ok {
			c.secrets, c.logins = append(c.secrets, pass), append(c.logins, [2]string{user, pass})
		}
	}
}

// redactor replaces stored values in text.
type redactor struct {
	values map[rune][]value // by first character, the longest first
	first  [256]bool        // the first bytes of all values
}

type value struct {
	text []rune
	show string // what the agent sees instead
	word bool   // so short or plain that it is only looked for as a word of its own
}

func (c *vault) redactor(activeEnv string) *redactor {
	r := &redactor{values: map[rune][]value{}}
	sort.SliceStable(c.envs, func(i, j int) bool { return c.envs[i].ID == activeEnv && c.envs[j].ID != activeEnv })
	seen := map[string]bool{}
	add := func(s, show string, isSecret bool) {
		s = strings.TrimSpace(s)
		text := []rune(s)
		if len(text) < 4 || seen[s] || harmless.MatchString(s) || !isSecret && smallNumber.MatchString(s) {
			return // shorter values would be found all over the place
		}
		seen[s] = true
		plain := strings.IndexFunc(s, func(c rune) bool { return !wordChar(c) }) < 0
		r.values[text[0]] = append(r.values[text[0]], value{text, show, plain && (len(text) < 8 || !isSecret)})
		r.first[s[0]] = true
	}
	// fill returns the texts that SoapDeck makes of s, one for each environment if s contains variables
	fill := func(s string) []string {
		if !strings.Contains(s, "${") {
			return []string{s}
		}
		var out []string
		for _, e := range c.envs {
			out = append(out, suite.Substitute(s, e.Vars))
		}
		return out
	}
	for _, s := range c.secrets {
		if !onlyVariable.MatchString(s) {
			for _, f := range fill(s) {
				add(f, hidden, true)
			}
		}
	}
	for _, l := range c.logins {
		for _, f := range fill(l[0] + ":" + l[1]) {
			add(base64.StdEncoding.EncodeToString([]byte(f)), hidden, true)
		}
	}
	for _, e := range c.envs {
		names := make([]string, 0, len(e.Vars))
		for name := range e.Vars {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			add(e.Vars[name], "${"+name+"}", credential.MatchString(name))
		}
	}
	for _, vs := range r.values {
		sort.SliceStable(vs, func(i, j int) bool { return len(vs[i].text) > len(vs[j].text) })
	}
	return r
}

// text returns s without stored values.
func (r *redactor) text(s string) string { return r.clip(s, math.MaxInt) }

// clip is text cut off after about n bytes.
func (r *redactor) clip(s string, n int) string {
	var b strings.Builder
	from := 0 // s[from:i] is not written yet
	rest := ""
	for i := 0; i < len(s); {
		if b.Len()+i-from >= n && utf8.RuneStart(s[i]) {
			rest = fmt.Sprintf("\n… (%d more bytes not shown)", len(s)-i)
			s = s[:i]
			break
		}
		v, used := r.at(s, i)
		if used == 0 {
			i++
			continue
		}
		b.WriteString(s[from:i])
		b.WriteString(v.show)
		i += used
		from = i
	}
	if from == 0 && b.Len() == 0 {
		b.WriteString(s)
	} else {
		b.WriteString(s[from:])
	}
	// a login in an address is hidden by its form too: it may be shorter or older than what is stored now
	return login.ReplaceAllStringFunc(b.String(), func(m string) string {
		if sub := login.FindStringSubmatch(m); !onlyVariable.MatchString(sub[2]) {
			return "://" + sub[1] + ":" + hidden + "@"
		}
		return m
	}) + rest
}

// at finds the longest stored value that starts at s[i], and how many bytes it takes there.
func (r *redactor) at(s string, i int) (found *value, used int) {
	if c := s[i]; !r.first[c] && c != '&' && c != '%' && c != '\\' && c != '+' {
		return nil, 0
	}
	var buf [8]reading
	for _, c := range readings(s[i:], buf[:0]) {
		vs := r.values[c.char]
		for k := range vs {
			if n := vs[k].length(s[i:]); n > used && (!vs[k].word || alone(s, i, i+n)) {
				found, used = &vs[k], n
			}
		}
	}
	return found, used
}

// length is how many bytes at the start of s say v, however its characters are escaped there. 0 means they do not.
func (v *value) length(s string) int {
	var a, b [8]int
	ends := append(a[:0], 0) // where the characters so far can end: \\ is one backslash or two
	next := b[:0]
	for _, want := range v.text {
		next = next[:0]
		for _, e := range ends {
			var buf [8]reading
			for _, c := range readings(s[e:], buf[:0]) {
				if c.char == want && len(next) < cap(next) {
					next = append(next, e+c.size)
				}
			}
		}
		if len(next) == 0 {
			return 0
		}
		ends, next = next, ends
	}
	longest := 0
	for _, e := range ends {
		longest = max(longest, e)
	}
	return longest
}

// reading is one way to read the first character of a text, and how many bytes it takes.
type reading struct {
	char rune
	size int
}

// readings adds the ways to read the first character of s: as it stands, or escaped as in XML (&lt;), addresses (%3C)
// and JSON (\u003c), also when that was done more than once (&amp;lt;).
func readings(s string, out []reading) []reading {
	if s == "" {
		return out
	}
	c, size := utf8.DecodeRuneInString(s)
	out = append(out, reading{c, size})
	if c == '+' {
		return append(out, reading{' ', 1})
	}
	for size = 0; (c == '&' || c == '%' || c == '\\') && len(out) < 6; {
		char, n := unescape(string(c) + s[max(size, 1):min(len(s), max(size, 1)+12)])
		if n == 0 {
			break
		}
		c, size = char, max(size, 1)+n-1
		out = append(out, reading{c, size})
	}
	return out
}

// unescape decodes the escaped character at the start of s. It returns 0 bytes when there is none.
func unescape(s string) (rune, int) {
	switch s[0] {
	case '&':
		if end := strings.IndexByte(s, ';') + 1; end > 0 {
			plain := html.UnescapeString(s[:end])
			if c, size := utf8.DecodeRuneInString(plain); size == len(plain) && plain != s[:end] {
				return c, end
			}
		}
	case '%': // the bytes of one UTF-8 character
		var b []byte
		for len(b) < 4 && len(s) >= 3*len(b)+3 && s[3*len(b)] == '%' {
			x, err := strconv.ParseUint(s[3*len(b)+1:3*len(b)+3], 16, 8)
			if err != nil {
				break
			}
			if b = append(b, byte(x)); utf8.FullRune(b) {
				c, _ := utf8.DecodeRune(b)
				return c, 3 * len(b)
			}
		}
	case '\\':
		if strings.HasPrefix(s, `\/`) {
			return '/', 2
		}
		if c, _, tail, err := strconv.UnquoteChar(s, '"'); err == nil {
			return c, len(s) - len(tail)
		}
	}
	return 0, 0
}

func wordChar(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }

var endsEscaped = regexp.MustCompile(`(?:%[0-9A-Fa-f]{2}|\\u[0-9A-Fa-f]{4}|\\x[0-9A-Fa-f]{2}|\\[nrt])$`)

// alone reports whether s[i:j] is not part of a longer word.
func alone(s string, i, j int) bool {
	before, _ := utf8.DecodeLastRuneInString(s[:i])
	after, _ := utf8.DecodeRuneInString(s[j:])
	return !wordChar(after) && (!wordChar(before) || endsEscaped.MatchString(s[max(0, i-6):i]))
}

// header is a request header's value for the agent. Typed-in credentials are hidden by the header's name.
func (r *redactor) header(name, v string) string {
	if v = r.text(v); v != "" && credential.MatchString(name) && !onlyVariable.MatchString(v) {
		return hidden
	}
	return v
}

// sent is the body of a message from the history. It may hold values that were changed or deleted since, so what looks
// like a credential by its name is hidden as well.
func (r *redactor) sent(body string) string {
	return sentCredential.ReplaceAllStringFunc(scrubXML(r.text(body)), func(m string) string {
		sub := sentCredential.FindStringSubmatch(m)
		if onlyVariable.MatchString(sub[2]) || strings.TrimSpace(sub[2]) == "" {
			return m
		}
		return sub[1] + hidden
	})
}

// ownWords is an error that only quotes what the agent asked for. It is shown as it is: hiding a stored value in it
// would tell the agent that it guessed right.
type ownWords struct{ error }

func unknown(format string, a ...any) error { return ownWords{fmt.Errorf(format, a...)} }
