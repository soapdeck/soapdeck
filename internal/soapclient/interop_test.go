package soapclient

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const plainEnvelope = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Header/><s:Body><a>1</a></s:Body></s:Envelope>`

// rawServer answers one request and returns its head exactly as it arrived.
func rawServer(t *testing.T) (addr string, head <-chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r, h, n := bufio.NewReader(c), "", 0
		for {
			line, err := r.ReadString('\n')
			if err != nil || line == "\r\n" {
				break
			}
			_, _ = fmt.Sscanf(line, "Content-Length: %d", &n)
			h += line
		}
		_, _ = io.CopyN(io.Discard, r, int64(n))
		got <- h
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: text/xml\r\nContent-Length: 4\r\nConnection: close\r\n\r\n<a/>")
	}()
	return ln.Addr().String(), got
}

func TestHeadersGoOutAsShown(t *testing.T) {
	addr, head := rawServer(t)
	r, err := Send(context.Background(), Request{Endpoint: "http://" + addr + "/x", Action: "urn:a", Body: plainEnvelope, Headers: map[string]string{"Host": "service.example"}})
	if err != nil {
		t.Fatal(err)
	}
	h := <-head
	if !strings.Contains(h, "\nHost: service.example\r\n") || strings.Count(h, "Host:") != 1 || r.SentHeaders["Host"] != "service.example" {
		t.Errorf("own Host header: sent %q, shown %q", h, r.SentHeaders["Host"])
	}
	if !strings.Contains(h, "\nSOAPAction: \"urn:a\"\r\n") || r.SentHeaders["SOAPAction"] != `"urn:a"` {
		t.Errorf("SOAPAction: sent %q, shown %v", h, r.SentHeaders)
	}
	for name, change := range map[string]func(*Request){
		"own":  func(r *Request) { r.Headers = map[string]string{"soapaction": "mine"} },
		"none": func(r *Request) { r.Transport.SkipAction = true },
	} {
		addr, head := rawServer(t)
		r := Request{Endpoint: "http://" + addr, Action: "urn:a", Body: plainEnvelope}
		change(&r)
		if _, err := Send(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		want := map[string]int{"own": 1, "none": 0}[name]
		if h := <-head; strings.Count(strings.ToLower(h), "soapaction") != want || (want == 1 && !strings.Contains(h, "SOAPAction: mine\r\n")) {
			t.Errorf("%s: sent %q", name, h)
		}
	}
}

func TestCompressedReplies(t *testing.T) {
	pack := func(kind string, s string) []byte {
		var b bytes.Buffer
		var w io.WriteCloser
		switch kind {
		case "gzip":
			w = gzip.NewWriter(&b)
		case "zlib":
			w = zlib.NewWriter(&b)
		case "raw":
			w, _ = flate.NewWriter(&b, 5)
		}
		_, _ = io.WriteString(w, s)
		w.Close()
		return b.Bytes()
	}
	for _, c := range []struct {
		name, coding string
		body         []byte
		want, err    string
	}{
		{"gzip", "gzip", pack("gzip", plainEnvelope), plainEnvelope, ""},
		{"x-gzip", "X-GZIP", pack("gzip", plainEnvelope), plainEnvelope, ""},
		{"deflate", "deflate", pack("zlib", plainEnvelope), plainEnvelope, ""},
		{"deflate without its header, as IIS sends it", "deflate", pack("raw", plainEnvelope), plainEnvelope, ""},
		{"named, but not compressed", "gzip", []byte(plainEnvelope), plainEnvelope, ""},
		{"deflate named, but not compressed", "deflate", []byte(plainEnvelope), plainEnvelope, ""},
		{"not a coding", "utf-8", []byte(plainEnvelope), plainEnvelope, ""},
		{"empty", "gzip", nil, "", ""},
		{"unknown", "br", []byte("\x0b\x02\x80"), "", "br"},
		{"cut off", "gzip", pack("gzip", plainEnvelope)[:40], "", "reading response"},
		{"a compression bomb", "gzip", pack("gzip", strings.Repeat("a", maxResponse+1)), "", "64 MB"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/xml")
			w.Header().Set("Content-Encoding", c.coding)
			_, _ = w.Write(c.body)
		}))
		for _, own := range []map[string]string{nil, {"Accept-Encoding": "gzip, deflate"}} {
			r, err := Send(context.Background(), Request{Endpoint: srv.URL, Body: plainEnvelope, Headers: own})
			switch {
			case own == nil && c.coding == "gzip" && c.name != "a compression bomb": // Go's own client unpacks it, or says why not
			case c.err != "":
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Errorf("%s (%v): %v", c.name, own, err)
				}
			case err != nil:
				t.Errorf("%s (%v): %v", c.name, own, err)
			case r.Body != c.want:
				t.Errorf("%s (%v): %.60q", c.name, own, r.Body)
			}
		}
		srv.Close()
	}
}

func TestReplyOverTheLimitIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("a"), maxResponse+1))
	}))
	defer srv.Close()
	if r, err := Send(context.Background(), Request{Endpoint: srv.URL, Body: plainEnvelope}); err == nil || !strings.Contains(err.Error(), "64 MB") {
		t.Fatalf("a reply of %d bytes was cut to %d: %v", maxResponse+1, r.Size, err)
	}
}

func TestDigestUsesAnOfferItSupports(t *testing.T) {
	for name, offers := range map[string][]string{
		"two headers":      {`Digest realm="r", nonce="a, b", algorithm=SHA-512-Other, qop="auth"`, `Digest realm="r", nonce="n2", algorithm=MD5, qop="auth"`},
		"one header":       {`Basic realm="x, Digest y", Digest realm="r", nonce="n1", algorithm=SHA-999, qop="auth", Digest realm="r",nonce="n2",qop="auth"`},
		"unsupported qop":  {`Digest realm="r", nonce="n1", qop="auth-int"`, `Negotiate, NTLM`, `Digest realm = "r", nonce = "n2", qop="auth, auth-int"`},
		"after negotiate":  {`Negotiate, Digest realm="r", nonce="n2", qop="auth"`},
		"no spaces at all": {`NTLM,Digest realm="r",nonce="n2",qop=auth`},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.Header.Get("Authorization"), `nonce="n2"`) {
				_, _ = io.WriteString(w, "<ok/>")
				return
			}
			for _, o := range offers {
				w.Header().Add("WWW-Authenticate", o)
			}
			w.WriteHeader(401)
		}))
		r, err := Send(context.Background(), Request{Endpoint: srv.URL, Body: plainEnvelope, Auth: Auth{Type: "digest", Username: "u", Password: "p"}})
		if err != nil || r.Status != 200 {
			t.Errorf("%s: %v %+v", name, err, r)
		}
		srv.Close()
	}
}

// Many servers leave out quotes that the parameters of multipart/related need.
func TestMultipartWithoutQuotes(t *testing.T) {
	body := "--=_b:1\r\nContent-Type: text/xml; charset=iso-8859-1\r\nContent-ID: <root@x/1>\r\n\r\n<a>\xe9</a>\r\n--=_b:1\r\nContent-Type: image/png\r\nContent-ID: <i>\r\n\r\nPNG\r\n--=_b:1--\r\n"
	for _, ct := range []string{
		`multipart/related; type="text/xml"; boundary="=_b:1"; start="<root@x/1>"`,
		`multipart/related; type=text/xml; boundary="=_b:1"; start="<root@x/1>"`,
		`multipart/related;type=text/xml;start=<root@x/1>;boundary==_b:1`,
		`Multipart/Related ; Boundary = "=_b:1" ; type=application/xop+xml; start-info="text/xml; a=\"b\""`,
		`multipart/related; boundary="=_b:1"; boundary="=_b:1"; type=text/xml;`,
	} {
		root, parts, ok := ParseMultipart(ct, []byte(body))
		if !ok || string(root) != "<a>é</a>" || len(parts) != 1 || parts[0].ContentID != "i" {
			t.Errorf("%s: %v %q %v", ct, ok, root, parts)
		}
	}
	for _, ct := range []string{"", ";", "multipart/related", "multipart/related; boundary=", `multipart/related; boundary="`, "multipart/related; =x; boundary"} {
		if _, _, ok := ParseMultipart(ct, []byte(body)); ok {
			t.Errorf("%q should not be read as multipart", ct)
		}
	}
	if got := DecodeText([]byte("<a>\xe9</a>"), `text/xml; type=a/b; charset=iso-8859-1`); string(got) != "<a>é</a>" {
		t.Errorf("charset beside a bad parameter: %q", got)
	}
}

func signedBy(t *testing.T, env string, s Security, key crypto.Signer) (msg, cert string) {
	t.Helper()
	certPEM, keyPEM, _ := selfCert(t, key)
	s.Sign, s.SignBody, s.SignCertPEM, s.SignKeyPEM = true, true, certPEM, keyPEM
	msg, err := SecureEnvelope(env, s, TLSConfig{}, "urn:a", "http://h")
	if err != nil {
		t.Fatal(err)
	}
	return msg, certPEM
}

// wellFormed also refuses two attributes with the same name and namespace, which encoding/xml lets through.
func wellFormed(t *testing.T, msg string) {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(msg))
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("%v in %s", err, msg)
		}
		if e, ok := tok.(xml.StartElement); ok {
			seen := map[xml.Name]bool{}
			for _, a := range e.Attr {
				if seen[a.Name] {
					t.Fatalf("%s has %v twice in %s", e.Name.Local, a.Name, msg)
				}
				seen[a.Name] = true
			}
		}
	}
}

func TestSignatureWithSHA384Verifies(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	ek, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	for _, key := range []crypto.Signer{rk, ek} {
		msg, cert := signedBy(t, plainEnvelope, Security{DigestAlg: "sha384"}, key)
		if !strings.Contains(msg, "xmldsig-more#sha384") || !strings.Contains(msg, "-sha384") {
			t.Fatalf("not signed with SHA-384: %s", msg)
		}
		if r := Verify([]byte(msg), VerifyConfig{CertPEM: cert, RequireSignature: true, RequireBody: true}); !r.Valid {
			t.Errorf("%T: %+v", key, r.Checks)
		}
	}
}

func TestSignedReplyWithALargeAttachmentVerifies(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	big := bytes.Repeat([]byte{1, 2, 3, 4, 5}, 9<<20/5)
	att := []Attachment{{Name: "f", Base64: base64.StdEncoding.EncodeToString(big)}}
	env, err := ExpandAttachments(strings.Replace(plainEnvelope, "<a>1</a>", "<a>${attachment:f}</a>", 1), "mtom", att)
	if err != nil {
		t.Fatal(err)
	}
	msg, cert := signedBy(t, env, Security{}, rk)
	pk, err := Package(msg, "mtom", "1.1", "", att, 0)
	if err != nil {
		t.Fatal(err)
	}
	root, parts, ok := ParseMultipart(pk.ContentType, pk.Body)
	if !ok || len(parts) != 1 || parts[0].Data != "" || !parts[0].XOP {
		t.Fatalf("%v %d parts", ok, len(parts))
	}
	if r := Verify(Inflate(root, parts), VerifyConfig{CertPEM: cert, RequireBody: true}); !r.Valid {
		t.Errorf("%+v", r.Checks)
	}
}

func TestSigningAMessageThatAlreadyHasIds(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	const env = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"%s><s:Header/><s:Body%s><a%s>1</a></s:Body></s:Envelope>`
	for name, args := range map[string][]any{
		"with another prefix":            {` xmlns:u="` + nsWSU + `"`, ` u:Id="mine"`, ``},
		"with the same prefix":           {``, ` xmlns:wsu="` + nsWSU + `" wsu:Id="mine"`, ``},
		"without a namespace":            {``, ` Id="mine"`, ``},
		"the prefix is something else":   {``, ` xmlns:wsu="urn:other" wsu:x="1"`, ` wsu:y="2"`},
		"our name on another element":    {``, ``, ` Id="id-1"`},
		"the certificate's name is ours": {``, ``, ` Id="X509-1"`},
	} {
		msg, cert := signedBy(t, fmt.Sprintf(env, args...), Security{SignTimestamp: true, Addressing: true, SignAddressing: true}, rk)
		wellFormed(t, msg)
		if r := Verify([]byte(msg), VerifyConfig{CertPEM: cert, RequireBody: true}); !r.Valid {
			t.Errorf("%s: %+v\n%s", name, r.Checks, msg)
		}
		if name == "the prefix is something else" && !strings.Contains(msg, `xmlns:wsu="urn:other"`) {
			t.Errorf("%s: the message was changed: %s", name, msg)
		}
	}
}

// A carriage return written as &#xD; must reach the server as one: a bare one is read as a line feed.
func TestSigningKeepsCarriageReturns(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	ck, _ := rsa.GenerateKey(rand.Reader, 2048)
	encCert, encKey, _ := selfCert(t, ck)
	env := strings.Replace(plainEnvelope, "<a>1</a>", "<a b=\"x&#xD;&#xA;&#9;y\">one&#xD;\ntwo &lt;&#13;</a>", 1)
	for _, s := range []Security{{}, {Encrypt: true, EncryptBody: true, EncryptCertPEM: encCert}, {Encrypt: true, EncryptBody: true, EncryptFirst: true, EncryptCertPEM: encCert}} {
		msg, cert := signedBy(t, env, s, rk)
		if strings.Contains(msg, "\r") {
			t.Errorf("a bare carriage return in %q", msg)
		}
		plain := []byte(msg)
		if s.Encrypt {
			var err error
			if plain, _, err = Decrypt(plain, DecryptConfig{Enabled: true, CertPEM: encCert, KeyPEM: encKey}, TLSConfig{}); err != nil {
				t.Fatal(err)
			}
		}
		var got struct {
			A struct {
				B string `xml:"b,attr"`
				T string `xml:",chardata"`
			} `xml:"Body>a"`
		}
		if err := xml.Unmarshal(plain, &got); err != nil || got.A.B != "x\r\n\ty" || got.A.T != "one\r\ntwo <\r" {
			t.Errorf("arrived as %q %q (%v)", got.A.B, got.A.T, err)
		}
		if !s.EncryptFirst {
			if r := Verify(plain, VerifyConfig{CertPEM: cert, RequireBody: true}); !r.Valid {
				t.Errorf("%+v: %+v", s.Encrypt, r.Checks)
			}
		}
	}
	pk, err := Package(env, "mtom", "1.1", "", nil, 0)
	if err != nil || strings.Contains(pk.Root, "\r") {
		t.Errorf("MTOM: %v %q", err, pk.Root)
	}
}

func TestProxyWithoutScheme(t *testing.T) {
	asked := make(chan string, 9)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.URL.String() + " " + r.Header.Get("Proxy-Authorization")
		_, _ = io.WriteString(w, "<a/>")
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	_, port, _ := net.SplitHostPort(addr)
	for _, proxy := range []string{addr, " " + srv.URL + " ", "localhost:" + port, "u:p@" + addr} {
		if _, err := Send(context.Background(), Request{Endpoint: "http://service.example/x", Body: plainEnvelope, Proxy: proxy, TimeoutSec: 5}); err != nil {
			t.Errorf("%q: %v", proxy, err)
			continue
		}
		if got := <-asked; !strings.HasPrefix(got, "http://service.example/x") || strings.Contains(proxy, "@") != strings.Contains(got, "Basic") {
			t.Errorf("%q: asked for %q", proxy, got)
		}
		if c, err := HTTPClient(TLSConfig{}, proxy); err != nil {
			t.Errorf("%q: %v", proxy, err)
		} else if u, err := c.Transport.(*http.Transport).Proxy(&http.Request{URL: &url.URL{Scheme: "http", Host: "a"}}); err != nil || !strings.HasSuffix(u.Host, port) {
			t.Errorf("%q: %v %v", proxy, u, err)
		}
	}
	for _, proxy := range []string{"http://", "http:/host:1", "user:secret@", "ftp://user:secret@host", "ho st:1", "http://user:secret@host:port"} {
		for name, f := range map[string]func() error{
			"send": func() error {
				_, err := Send(context.Background(), Request{Endpoint: "http://a", Body: "<a/>", Proxy: proxy, TimeoutSec: 1})
				return err
			},
			"fetch": func() error { _, err := HTTPClient(TLSConfig{}, proxy); return err },
			"probe": func() error {
				_, err := Probe(context.Background(), Request{Endpoint: "https://a", Proxy: proxy})
				return err
			},
		} {
			if err := f(); err == nil || !strings.Contains(err.Error(), "proxy address") || strings.Contains(err.Error(), "secret") {
				t.Errorf("%s with proxy %q: %v", name, proxy, err)
			}
		}
	}
}

func TestAttachmentNamesThatNeedEscaping(t *testing.T) {
	names := []string{"plain.pdf", "año 2026.pdf", "ano 2026.pdf", "a_o_2026.pdf", "100%.txt", "<x>&\"\r\nX-Evil: 1", "Ünï"}
	for _, mode := range []string{"mtom", "swa"} {
		var atts []Attachment
		body := ""
		for i, n := range names {
			a := Attachment{Name: n, Base64: base64.StdEncoding.EncodeToString(fmt.Appendf(nil, "data %d", i))}
			if i == 0 {
				a.ContentID = "my id/é@x"
			}
			atts = append(atts, a)
			body += "<f>${attachment:" + n + "}</f>"
		}
		env, err := ExpandAttachments(strings.Replace(plainEnvelope, "<a>1</a>", body, 1), mode, atts)
		if err != nil {
			t.Fatal(err)
		}
		pk, err := Package(env, mode, "1.1", "", atts, 0)
		if err != nil {
			t.Fatal(err)
		}
		wellFormed(t, pk.Root)
		if bytes.Contains(pk.Body, []byte("\nX-Evil")) {
			t.Errorf("%s: a name added a header", mode)
		}
		_, parts, ok := ParseMultipart(pk.ContentType, pk.Body)
		if !ok || len(parts) != len(names) {
			t.Fatalf("%s: %v, %d parts", mode, ok, len(parts))
		}
		ids := map[string]string{}
		for _, p := range parts {
			if strings.ContainsFunc(p.ContentID, func(r rune) bool { return r <= ' ' || r > '~' }) || ids[p.ContentID] != "" {
				t.Errorf("%s: Content-ID %q", mode, p.ContentID)
			}
			b, _ := base64.StdEncoding.DecodeString(p.Data)
			ids[p.ContentID] = string(b)
		}
		n := 0
		for _, rest := range strings.Split(pk.Root, "cid:")[1:] {
			href := rest[:strings.IndexAny(rest, `"<`)]
			u, err := url.Parse("cid:" + href)
			id, _ := url.PathUnescape(href)
			if err != nil || u.Opaque != href || ids[id] != fmt.Sprintf("data %d", n) {
				t.Errorf("%s: cid:%s of %q does not lead to its part (%v)", mode, href, names[n], err)
			}
			n++
		}
		if n != len(names) {
			t.Errorf("%s: %d links in %s", mode, n, pk.Root)
		}
	}
	_ = time.Now
}
