package soapclient

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	le "encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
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
		domain, user := splitDomain(a.Username, a.Domain)
		resp, err := client.Do(again("NTLM " + base64.StdEncoding.EncodeToString(ntlmNegotiate())))
		if err != nil || resp.StatusCode != http.StatusUnauthorized {
			return resp, err
		}
		chal := challengeFor(resp, "NTLM")
		drain(resp) // the handshake must continue on the same connection
		if chal == "" {
			return nil, errors.New("NTLM: the server answered 401 without an NTLM challenge (WWW-Authenticate: " + strings.Join(resp.Header.Values("WWW-Authenticate"), ", ") + ")")
		}
		raw, err := base64.StdEncoding.DecodeString(chal)
		if err != nil {
			return nil, fmt.Errorf("NTLM: bad challenge: %w", err)
		}
		msg, err := ntlmAuthenticate(raw, domain, user, a.Password)
		if err != nil {
			return nil, err
		}
		return client.Do(again("NTLM " + base64.StdEncoding.EncodeToString(msg)))
	case "digest":
		resp, err := client.Do(again(""))
		if err != nil || resp.StatusCode != http.StatusUnauthorized {
			return resp, err
		}
		chal := challengeFor(resp, "Digest")
		if chal == "" {
			return resp, nil // not a Digest server: let the caller see the 401
		}
		drain(resp)
		cn := make([]byte, 8)
		_, _ = rand.Read(cn)
		h, err := digestAuthorization(parseAuthParams(chal), a.Username, a.Password, req.Method, req.URL.RequestURI(), hex.EncodeToString(cn), 1)
		if err != nil {
			return nil, err
		}
		return client.Do(again(h))
	}
	return client.Do(req)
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

// challengeFor returns the token of the scheme's WWW-Authenticate challenge.
func challengeFor(resp *http.Response, scheme string) string {
	for _, v := range resp.Header.Values("WWW-Authenticate") {
		for _, part := range splitChallenges(v) {
			if len(part) >= len(scheme) && strings.EqualFold(part[:len(scheme)], scheme) && (len(part) == len(scheme) || part[len(scheme)] == ' ') {
				return strings.TrimSpace(part[len(scheme):])
			}
		}
	}
	return ""
}

// splitChallenges splits a header holding several challenges ("Negotiate, NTLM") without breaking quoted
// Digest parameters.
func splitChallenges(v string) []string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(v)), "digest ") {
		return []string{strings.TrimSpace(v)}
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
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
		s = s[eq+1:]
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
