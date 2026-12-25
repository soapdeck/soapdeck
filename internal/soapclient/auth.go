package soapclient

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	le "encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/md4" //nolint:staticcheck // NTLM is defined on MD4
)

// doAuth sends req with the challenge-response schemes (NTLM, Digest) handled; other schemes were set as
// headers already. payload is the request body, re-sent for every leg.
func doAuth(client *http.Client, req *http.Request, payload []byte, a Auth) (*http.Response, error) {
	again := func(authz string) *http.Request {
		r := req.Clone(req.Context())
		r.Body = io.NopCloser(bytes.NewReader(payload))
		r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(payload)), nil }
		r.ContentLength = int64(len(payload))
		if authz != "" {
			r.Header.Set("Authorization", authz)
		}
		return r
	}
	switch a.Type {
	case "kerberos":
		if err := setKerberos(req, a); err != nil {
			return nil, fmt.Errorf("Kerberos: %w", err)
		}
		// A service ticket is only valid for the original target.
		c := *client
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return c.Do(req)
	case "ntlm":
		resp, moved, err := ntlmLogin(client, again, a, false)
		if err == nil && moved && resp.StatusCode == http.StatusUnauthorized {
			drain(resp)
			resp, _, err = ntlmLogin(client, again, a, true)
		}
		return resp, err
	case "digest":
		resp, err := client.Do(again(""))
		if err != nil || resp.StatusCode != http.StatusUnauthorized {
			return resp, err
		}
		offers := challengesFor(resp, "Digest")
		if len(offers) == 0 {
			return resp, nil // not a Digest server: let the caller see the 401
		}
		drain(resp)
		cn := make([]byte, 8)
		_, _ = rand.Read(cn)
		var first error
		target := *req.URL
		target.Opaque = ""         // the server sees the path, also behind a proxy
		for _, o := range offers { // the server's favourite comes first, but it may not be one we know
			h, err := digestAuthorization(parseAuthParams(o), a.Username, a.Password, req.Method, target.RequestURI(), hex.EncodeToString(cn), 1)
			if err == nil {
				return client.Do(again(h))
			}
			if first == nil {
				first = err
			}
		}
		return nil, first
	}
	return client.Do(req)
}

// ntlmLogin sends a message with an NTLM login, which has two halves that count only on the same connection. moved
// says that the second one went out on another. That happens when the server closes the first, and also when it
// answers before it has read a large message: net/http does not use such a connection again. With bare, the first half
// goes without the message, so there is nothing left to read.
func ntlmLogin(client *http.Client, again func(string) *http.Request, a Auth, bare bool) (resp *http.Response, moved bool, err error) {
	var conn net.Conn
	send := func(half []byte, empty bool) (*http.Response, error) {
		r := again("NTLM " + base64.StdEncoding.EncodeToString(half))
		if empty {
			r.Body, r.GetBody, r.ContentLength = http.NoBody, nil, 0
		}
		return client.Do(r.WithContext(httptrace.WithClientTrace(r.Context(), &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) { conn = i.Conn }})))
	}
	if resp, err = send(ntlmNegotiate(), bare); err != nil {
		return nil, false, err
	}
	if resp.StatusCode != http.StatusUnauthorized {
		if bare { // no login is needed after all, but the message has not been sent
			drain(resp)
			resp, err = client.Do(again(""))
		}
		return resp, false, err
	}
	first, chal := conn, ""
	if offers := challengesFor(resp, "NTLM"); len(offers) > 0 {
		chal = offers[0]
	}
	drain(resp) // the login must continue on the same connection
	if chal == "" {
		return nil, false, errors.New("NTLM: the server answered 401 without an NTLM challenge (WWW-Authenticate: " + strings.Join(resp.Header.Values("WWW-Authenticate"), ", ") + ")")
	}
	raw, err := base64.StdEncoding.DecodeString(chal)
	if err != nil {
		return nil, false, fmt.Errorf("NTLM: bad challenge: %w", err)
	}
	domain, user := splitDomain(a.Username, a.Domain)
	msg, err := ntlmAuthenticate(raw, domain, user, a.Password)
	if err != nil {
		return nil, false, err
	}
	resp, err = send(msg, false)
	return resp, conn != first, err
}

func drain(r *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
	_ = r.Body.Close()
}

// splitDomain accepts DOMAIN\user and user@domain as well as a separate domain.
func splitDomain(user, domain string) (string, string) {
	if d, u, ok := strings.Cut(user, `\`); ok {
		return d, u
	}
	if domain == "" {
		if u, d, ok := strings.Cut(user, "@"); ok {
			return d, u
		}
	}
	return domain, user
}

// challengesFor returns what follows the scheme's name in each WWW-Authenticate challenge for it.
func challengesFor(resp *http.Response, scheme string) []string {
	var out []string
	for _, v := range resp.Header.Values("WWW-Authenticate") {
		for _, c := range splitChallenges(v) {
			if name, rest, _ := strings.Cut(c, " "); strings.EqualFold(name, scheme) {
				out = append(out, strings.TrimSpace(rest))
			}
		}
	}
	return out
}

// splitChallenges splits a header that holds several challenges, such as "Negotiate, Digest realm="a, b", nonce="c"". A
// comma also separates the parameters of one challenge: those have a = after their name.
func splitChallenges(v string) []string {
	var out []string
	for start, i, quoted := 0, 0, false; i <= len(v); i++ {
		if i < len(v) && (quoted || v[i] != ',') {
			switch v[i] {
			case '\\':
				if quoted {
					i++
				}
			case '"':
				quoted = !quoted
			}
			continue
		}
		p := strings.TrimSpace(v[start:min(i, len(v))])
		start = i + 1
		name, rest, _ := strings.Cut(p, " ")
		if len(out) > 0 && (strings.Contains(name, "=") || strings.HasPrefix(strings.TrimSpace(rest), "=")) {
			out[len(out)-1] += ", " + p
		} else if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ---------- NTLM (NTLMv2 only, per MS-NLMP) ----------

const (
	ntlmUnicode       = 0x00000001
	ntlmRequestTarget = 0x00000004
	ntlmNTLM          = 0x00000200
	ntlmAlwaysSign    = 0x00008000
	ntlmExtendedSec   = 0x00080000
	ntlmTargetInfo    = 0x00800000
	ntlm128           = 0x20000000
	ntlm56            = 0x80000000
	ntlmFlags         = ntlmUnicode | ntlmRequestTarget | ntlmNTLM | ntlmAlwaysSign | ntlmExtendedSec | ntlmTargetInfo | ntlm128 | ntlm56
)

var ntlmSig = []byte("NTLMSSP\x00")

func ntlmNegotiate() []byte {
	b := make([]byte, 32)
	copy(b, ntlmSig)
	le.LittleEndian.PutUint32(b[8:], 1)
	le.LittleEndian.PutUint32(b[12:], ntlmFlags)
	return b // empty domain and workstation fields
}

func utf16le(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		le.LittleEndian.PutUint16(b[2*i:], c)
	}
	return b
}

func hmacMD5(key []byte, parts ...[]byte) []byte {
	m := hmac.New(md5.New, key)
	for _, p := range parts {
		m.Write(p)
	}
	return m.Sum(nil)
}

// ntowfv2 is NTOWFv2: HMAC-MD5 keyed with MD4(password) over UPPER(user)+domain, all UTF-16LE.
func ntowfv2(user, domain, password string) []byte {
	h := md4.New()
	h.Write(utf16le(password))
	return hmacMD5(h.Sum(nil), utf16le(strings.ToUpper(user)+domain))
}

// ntlmv2Responses computes the LMv2 and NTLMv2 challenge responses.
func ntlmv2Responses(key, serverChal, clientChal []byte, filetime uint64, targetInfo []byte) (lm, nt []byte) {
	lm = append(hmacMD5(key, serverChal, clientChal), clientChal...)
	temp := make([]byte, 0, 28+len(targetInfo)+4)
	temp = append(temp, 1, 1, 0, 0, 0, 0, 0, 0)
	temp = le.LittleEndian.AppendUint64(temp, filetime)
	temp = append(temp, clientChal...)
	temp = append(temp, 0, 0, 0, 0)
	temp = append(temp, targetInfo...)
	temp = append(temp, 0, 0, 0, 0)
	proof := hmacMD5(key, serverChal, temp)
	return lm, append(proof, temp...)
}

func field(b []byte, off int) ([]byte, error) {
	if len(b) < off+8 {
		return nil, errors.New("NTLM: challenge too short")
	}
	l, o := int(le.LittleEndian.Uint16(b[off:])), int(le.LittleEndian.Uint32(b[off+4:]))
	if o+l > len(b) {
		return nil, errors.New("NTLM: challenge field out of range")
	}
	return b[o : o+l], nil
}

func ntlmAuthenticate(chal []byte, domain, user, password string) ([]byte, error) {
	if len(chal) < 48 || !bytes.Equal(chal[:8], ntlmSig) || le.LittleEndian.Uint32(chal[8:]) != 2 {
		return nil, errors.New("NTLM: the server's challenge is not an NTLM CHALLENGE_MESSAGE")
	}
	flags := le.LittleEndian.Uint32(chal[20:])
	serverChal := chal[24:32]
	info, err := field(chal, 40)
	if err != nil {
		return nil, err
	}
	// use the server's time when it sends one (MsvAvTimestamp), as Windows does
	ft := uint64(time.Now().UnixNano()/100) + 116444736000000000
	hasTS := false
	for p := info; len(p) >= 4; {
		id, l := le.LittleEndian.Uint16(p), int(le.LittleEndian.Uint16(p[2:]))
		if id == 0 || len(p) < 4+l {
			break
		}
		if id == 7 && l == 8 {
			ft, hasTS = le.LittleEndian.Uint64(p[4:]), true
		}
		p = p[4+l:]
	}
	cc := make([]byte, 8)
	if _, err := rand.Read(cc); err != nil {
		return nil, err
	}
	key := ntowfv2(user, domain, password)
	lm, nt := ntlmv2Responses(key, serverChal, cc, ft, info)
	if hasTS {
		lm = make([]byte, 24) // MS-NLMP: no LMv2 response when the server sent a timestamp
	}
	payloads := [][]byte{lm, nt, utf16le(domain), utf16le(user), utf16le(""), nil}
	const head = 64
	b := make([]byte, head)
	copy(b, ntlmSig)
	le.LittleEndian.PutUint32(b[8:], 3)
	off := head
	for i, p := range payloads {
		at := 12 + 8*i
		le.LittleEndian.PutUint16(b[at:], uint16(len(p)))
		le.LittleEndian.PutUint16(b[at+2:], uint16(len(p)))
		le.LittleEndian.PutUint32(b[at+4:], uint32(off))
		off += len(p)
	}
	le.LittleEndian.PutUint32(b[60:], flags&ntlmFlags|ntlmUnicode)
	for _, p := range payloads {
		b = append(b, p...)
	}
	return b, nil
}

// ---------- HTTP Digest (RFC 7616 / 2617) ----------

func parseAuthParams(s string) map[string]string {
	out := map[string]string{}
	for len(s) > 0 {
		s = strings.TrimLeft(s, " ,")
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			break
		}
		k := strings.ToLower(strings.TrimSpace(s[:eq]))
		s = strings.TrimLeft(s[eq+1:], " ")
		var v string
		if strings.HasPrefix(s, `"`) {
			end := 1
			for end < len(s) && s[end] != '"' {
				if s[end] == '\\' {
					end++
				}
				end++
			}
			v = strings.ReplaceAll(s[1:min(end, len(s))], `\"`, `"`)
			s = s[min(end+1, len(s)):]
		} else {
			end := strings.IndexByte(s, ',')
			if end < 0 {
				end = len(s)
			}
			v, s = strings.TrimSpace(s[:end]), s[end:]
		}
		out[k] = v
	}
	return out
}

func digestAuthorization(p map[string]string, user, pass, method, uri, cnonce string, nc int) (string, error) {
	alg := p["algorithm"]
	var newH func() hash.Hash
	switch strings.ToUpper(strings.TrimSuffix(strings.ToUpper(alg), "-SESS")) {
	case "", "MD5":
		newH = md5.New
	case "SHA-256":
		newH = sha256.New
	case "SHA-512-256":
		newH = sha512.New512_256
	default:
		return "", fmt.Errorf("digest algorithm %s is not supported", alg)
	}
	H := func(s string) string { h := newH(); h.Write([]byte(s)); return hex.EncodeToString(h.Sum(nil)) }
	ha1 := H(user + ":" + p["realm"] + ":" + pass)
	if strings.HasSuffix(strings.ToUpper(alg), "-SESS") {
		ha1 = H(ha1 + ":" + p["nonce"] + ":" + cnonce)
	}
	ha2 := H(method + ":" + uri)
	qop := ""
	for _, q := range strings.Split(p["qop"], ",") {
		if strings.TrimSpace(q) == "auth" {
			qop = "auth"
		}
	}
	if p["qop"] != "" && qop == "" {
		return "", fmt.Errorf("digest qop %q is not supported (only auth)", p["qop"])
	}
	ncs := fmt.Sprintf("%08x", nc)
	var resp string
	if qop != "" {
		resp = H(ha1 + ":" + p["nonce"] + ":" + ncs + ":" + cnonce + ":" + qop + ":" + ha2)
	} else {
		resp = H(ha1 + ":" + p["nonce"] + ":" + ha2)
	}
	q := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }
	h := "Digest username=" + q(user) + ", realm=" + q(p["realm"]) + ", nonce=" + q(p["nonce"]) + ", uri=" + q(uri) + ", response=" + q(resp)
	if alg != "" {
		h += ", algorithm=" + alg
	}
	if qop != "" {
		h += ", qop=" + qop + ", nc=" + ncs + ", cnonce=" + q(cnonce)
	}
	if p["opaque"] != "" {
		h += ", opaque=" + q(p["opaque"])
	}
	return h, nil
}
