package secrets

import (
	"net/url"
	"regexp"
	"strings"
)

// This file finds the secrets people type in places that also hold other things: headers and variables, addresses and
// messages. The database encrypts more than is needed when in doubt, because nobody notices. Project files and the
// history leave values out, so the rules for them are narrower.

const words = `passw|passphrase|passcode|pwd|secret|credential`

var (
	secretName = regexp.MustCompile(`(?i)` + words + `|jwt|(?:^|[-_. ])pin$|tokens?$|^(?:proxy-?)?authorization$|^(?:set-?)?cookie$|` +
		`(?:api|access|account|auth|client|encryption|functions?|master|private|shared|signing|subscription)[-_. ]?key$`)
	secretHeader = regexp.MustCompile(`(?i)auth(?:$|[^o]|ori[sz])|cookie|session|signature|token|key$`)
	publicHeader = regexp.MustCompile(`(?i)idempotency|sec-websocket`)

	variable = regexp.MustCompile(`\$\{[^{}\r\n]+\}`)
	scheme   = regexp.MustCompile(`(?i)^\s*(?:api-?key|basic|bearer|digest|key|negotiate|ntlm|token)(?:\s+|$)`)

	address   = regexp.MustCompile(`^\s*[A-Za-z][A-Za-z0-9+.-]*://\S+\s*$`)
	login     = regexp.MustCompile(`^(\s*(?:[A-Za-z][A-Za-z0-9+.-]*://)?[^/?#\s:@]*):([^/?#\s@]+)@`)
	parameter = regexp.MustCompile(`([?&])([^=&#\s]+)=([^&#\s]+)`)

	// element and attribute match values in a message by the name they have there
	element   = regexp.MustCompile(`(?i)<(?:[\w.-]+:)?[\w.-]*(?:` + words + `|token|api_?key)[\w.-]*(?:\s[^<>]*)?>([^<]+)</`)
	attribute = regexp.MustCompile(`(?i)\s[\w.:-]*(?:` + words + `|token|api_?key)[\w.-]*\s*=\s*["']([^"'<]+)["']`)
	cdata     = regexp.MustCompile(`(?i)<(?:[\w.-]+:)?[\w.-]*(?:` + words + `|token|api_?key)[\w.-]*(?:\s[^<>]*)?>\s*<!\[CDATA\[`)

	usernameToken = regexp.MustCompile(`(?s)<(?:[\w.-]+:)?UsernameToken\b.*?</(?:[\w.-]+:)?UsernameToken\s*>`)
	password      = regexp.MustCompile(`(?s)(<(?:[\w.-]+:)?Password\b[^<>]*[^<>/]>|<(?:[\w.-]+:)?Password>)(.*?)(</(?:[\w.-]+:)?Password\s*>)`)
)

// IsSecretName reports whether a variable of this name usually holds a password, token or key.
func IsSecretName(name string) bool { return secretName.MatchString(strings.TrimSpace(name)) }

// IsSecretHeader reports whether an HTTP header of this name usually carries a credential.
func IsSecretHeader(name string) bool {
	name = strings.TrimSpace(name)
	return IsSecretName(name) || secretHeader.MatchString(name) && !publicHeader.MatchString(name)
}

// Literal reports whether a value has more in it than ${variables} and the word in front of a credential (Bearer).
func Literal(v string) bool {
	v = variable.ReplaceAllString(v, "")
	return strings.Trim(scheme.ReplaceAllString(v, ""), " \t\r\n:;,=\"'") != ""
}

var cookieName = regexp.MustCompile(`(^|;)[^=;]*=`)

// SecretHeader reports whether a header carries a credential that is typed in, not just a ${variable}.
func SecretHeader(name, v string) bool {
	if strings.EqualFold(strings.TrimSpace(name), "Cookie") {
		v = cookieName.ReplaceAllString(v, "$1")
	}
	return IsSecretHeader(name) && Literal(v)
}

// Holds reports whether a text field with the given JSON name has a secret somewhere in it.
func Holds(field, s string) bool {
	if StripText(field, s) != s {
		return true
	}
	if field == "data" { // a table with the names of its columns in the first line
		return SecretColumn(s) != ""
	}
	if !strings.Contains(s, "<") || !mentions(s) {
		return false
	}
	for _, re := range []*regexp.Regexp{element, attribute} {
		for _, m := range re.FindAllStringSubmatch(s, -1) {
			if Literal(m[1]) {
				return true
			}
		}
	}
	return cdata.MatchString(s)
}

// mentions is a quick check for the words that element, attribute and cdata look for: messages can be large, and the
// workspace is saved after every change.
func mentions(s string) bool {
	s = strings.ToLower(s)
	for _, w := range strings.Split(words+"|token|apikey|api_key", "|") {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// SecretColumn returns the name of the first column in a data table that is named like a secret.
func SecretColumn(table string) string {
	head, _, _ := strings.Cut(strings.TrimLeft(table, "\ufeff\r\n"), "\n")
	for _, c := range strings.FieldsFunc(head, func(r rune) bool { return strings.ContainsRune(",;\t\r\"", r) }) {
		if IsSecretName(c) {
			return strings.TrimSpace(c)
		}
	}
	return ""
}

// StripText returns the text of a field without the secrets that are sure to be ones: the password and named
// parameters of an address, and the password of a WS-Security UsernameToken.
func StripText(field, s string) string {
	if address.MatchString(s) || field == "proxy" {
		s = login.ReplaceAllStringFunc(s, func(m string) string {
			if sub := login.FindStringSubmatch(m); Literal(sub[2]) {
				return sub[1] + "@"
			}
			return m
		})
		return parameter.ReplaceAllStringFunc(s, func(m string) string {
			sub := parameter.FindStringSubmatch(m)
			if name, err := url.QueryUnescape(sub[2]); err == nil && IsSecretName(name) && Literal(sub[3]) {
				return sub[1] + sub[2] + "="
			}
			return m
		})
	}
	if !strings.Contains(s, "UsernameToken") {
		return s
	}
	return usernameToken.ReplaceAllStringFunc(s, func(t string) string { return eachPassword(t, func(string) string { return "" }) })
}

// eachPassword replaces the text of every typed password in a message. A digest is no password and stays.
func eachPassword(s string, f func(string) string) string {
	return password.ReplaceAllStringFunc(s, func(m string) string {
		sub := password.FindStringSubmatch(m)
		if strings.Contains(sub[1], "#PasswordDigest") || !Literal(sub[2]) {
			return m
		}
		return sub[1] + f(sub[2]) + sub[3]
	})
}

// said matches a password, token or key in a text for people: a description such as "User: demo, password: abc".
var said = regexp.MustCompile(`(?i)([\w-]*(?:` + words + `|passwort|kennwort|token|api[-_ ]?key)[\w-]*["']?[ \t]*(?:[:=]|\bis\b)[ \t]*["']?)([^\s"',;]+)`)

// HideSaid replaces the passwords, tokens and keys that a text for people gives away with (hidden).
func HideSaid(s string) string {
	return said.ReplaceAllStringFunc(s, func(m string) string {
		sub := said.FindStringSubmatch(m)
		plain := !strings.ContainsAny(sub[1], ":=") && !strings.ContainsAny(sub[2], "0123456789") // "the password is wrong"
		if Literal(sub[2]) && !plain {
			return sub[1] + Hidden
		}
		return m
	})
}

// Hidden stands for a password in a message of the history.
const Hidden = "(hidden)"

// HidePasswords replaces every password in a message with (hidden).
func HidePasswords(s string) string {
	if !strings.Contains(s, "Password") {
		return s
	}
	return eachPassword(s, func(string) string { return Hidden })
}

// RestoreText puts the secrets of old back into text that StripText or HidePasswords took them out of. An address gets
// them only when it still has the same user and host. In a message, the first password goes to the first place for one,
// and so on; places that old has nothing for are left empty.
func RestoreText(field, s, old string) string {
	if s == old {
		return s
	}
	if address.MatchString(s) || field == "proxy" {
		a, err1 := url.Parse(strings.TrimSpace(s))
		b, err2 := url.Parse(strings.TrimSpace(old))
		if StripText(field, old) == s {
			return old
		}
		if err1 != nil || err2 != nil || a.Scheme != b.Scheme || a.Host != b.Host || a.User.Username() != b.User.Username() {
			return s
		}
		if m := login.FindStringSubmatch(old); m != nil && a.User != nil {
			if _, has := a.User.Password(); !has {
				s = strings.Replace(s, "@", ":"+m[2]+"@", 1)
			}
		}
		values := map[string]string{}
		for _, m := range parameter.FindAllStringSubmatch(old, -1) {
			values[m[2]] = m[3]
		}
		return regexp.MustCompile(`([?&])([^=&#\s]+)=(&|#|$)`).ReplaceAllStringFunc(s, func(m string) string {
			name, end, _ := strings.Cut(m[1:], "=")
			if IsSecretName(name) {
				return m[:1] + name + "=" + values[name] + end
			}
			return m
		})
	}
	if !strings.Contains(s, "Password") {
		return s
	}
	var typed []string
	eachPassword(old, func(p string) string { typed = append(typed, p); return "" })
	return password.ReplaceAllStringFunc(s, func(m string) string {
		sub := password.FindStringSubmatch(m)
		if t := strings.TrimSpace(sub[2]); t != "" && t != Hidden {
			return m
		}
		p := ""
		if len(typed) > 0 {
			p, typed = typed[0], typed[1:]
		}
		return sub[1] + p + sub[3]
	})
}
