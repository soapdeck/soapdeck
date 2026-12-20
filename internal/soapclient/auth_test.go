package soapclient

import (
	"bytes"
	"context"
	"encoding/base64"
	le "encoding/binary"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func unhex(s string) []byte { b, _ := hex.DecodeString(strings.ReplaceAll(s, " ", "")); return b }

// Test vectors from MS-NLMP section 4.2.4 (NTLMv2 authentication).
func TestNTLMv2SpecVectors(t *testing.T) {
	key := ntowfv2("User", "Domain", "Password")
	if got := hex.EncodeToString(key); got != "0c868a403bfd7a93a3001ef22ef02e3f" {
		t.Fatalf("NTOWFv2 = %s", got)
	}
	serverChal, clientChal := unhex("0123456789abcdef"), unhex("aaaaaaaaaaaaaaaa")
	info := append(append(append([]byte{2, 0, 12, 0}, utf16le("Domain")...), append([]byte{1, 0, 12, 0}, utf16le("Server")...)...), 0, 0, 0, 0)
	lm, nt := ntlmv2Responses(key, serverChal, clientChal, 0, info)
	if got := hex.EncodeToString(lm); got != "86c35097ac9cec102554764a57cccc19aaaaaaaaaaaaaaaa" {
		t.Errorf("LMv2 = %s", got)
	}
	if got := hex.EncodeToString(nt[:16]); got != "68cd0ab851e51c96aabc927bebef6a1c" {
		t.Errorf("NTProofStr = %s", got)
	}
}

// RFC 2617 section 3.5 example.
func TestDigestRFCVector(t *testing.T) {
	p := parseAuthParams(`realm="testrealm@host.com", qop="auth,auth-int", nonce="dcd98b7102dd2f0e8b11d0f600bfb0c093", opaque="5ccc069c403ebaf9f0171e9517f40e41"`)
	h, err := digestAuthorization(p, "Mufasa", "Circle Of Life", "GET", "/dir/index.html", "0a4f113b", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h, `response="6629fae49393a05397450978507c4ef1"`) || !strings.Contains(h, `opaque="5ccc069c403ebaf9f0171e9517f40e41"`) || !strings.Contains(h, "nc=00000001") {
		t.Fatalf("digest header: %s", h)
	}
}

func TestSplitDomain(t *testing.T) {
	for in, want := range map[[2]string][2]string{{`CORP\ann`, ""}: {"CORP", "ann"}, {"ann@corp.local", ""}: {"corp.local", "ann"}, {"ann", "CORP"}: {"CORP", "ann"}} {
		if d, u := splitDomain(in[0], in[1]); d != want[0] || u != want[1] {
			t.Errorf("%v: %s %s", in, d, u)
		}
	}
}

// A server that speaks NTLM the way IIS does: 401 + challenge on the negotiate, then checks the NTLMv2 proof
// on the same connection.
func TestNTLMHandshake(t *testing.T) {
	serverChal := unhex("1122334455667788")
	info := append(append([]byte{2, 0, 8, 0}, utf16le("CORP")...), 7, 0, 8, 0, 1, 2, 3, 4, 5, 6, 7, 8, 0, 0, 0, 0)
	var mu sync.Mutex
	conns := map[string]bool{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := new(bytes.Buffer)
		body.ReadFrom(r.Body)
		authz := r.Header.Get("Authorization")
		raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(authz, "NTLM "))
		switch {
		case len(raw) > 12 && le.LittleEndian.Uint32(raw[8:]) == 1:
			mu.Lock()
			conns[r.RemoteAddr] = true
			mu.Unlock()
			c := make([]byte, 48)
			copy(c, ntlmSig)
			le.LittleEndian.PutUint32(c[8:], 2)
			le.LittleEndian.PutUint32(c[20:], ntlmFlags)
			copy(c[24:], serverChal)
			le.LittleEndian.PutUint16(c[40:], uint16(len(info)))
			le.LittleEndian.PutUint16(c[42:], uint16(len(info)))
			le.LittleEndian.PutUint32(c[44:], 48)
			w.Header().Set("WWW-Authenticate", "NTLM "+base64.StdEncoding.EncodeToString(append(c, info...)))
			w.WriteHeader(401)
		case len(raw) > 12 && le.LittleEndian.Uint32(raw[8:]) == 3:
			mu.Lock()
			same := conns[r.RemoteAddr]
			mu.Unlock()
			nt, _ := field(raw, 20)
			dom, _ := field(raw, 28)
			usr, _ := field(raw, 36)
			lm, _ := field(raw, 12)
			key := ntowfv2("ann", "CORP", "pa55")
			proof := hmacMD5(key, serverChal, nt[16:])
			switch {
			case !same:
				http.Error(w, "authenticate on a different connection", 400)
			case !bytes.Equal(proof, nt[:16]) || !bytes.Equal(dom, utf16le("CORP")) || !bytes.Equal(usr, utf16le("ann")):
				http.Error(w, "bad proof", 401)
			case !bytes.Equal(lm, make([]byte, 24)) || !bytes.Equal(nt[24:32], []byte{1, 2, 3, 4, 5, 6, 7, 8}):
				http.Error(w, "server timestamp not used", 400)
			case !strings.Contains(body.String(), "<ping/>"):
				http.Error(w, "body lost", 400)
			default:
				w.Header().Set("Content-Type", "text/xml")
				w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><ok/></s:Body></s:Envelope>`))
			}
		default:
			w.Header().Add("WWW-Authenticate", "Negotiate")
			w.Header().Add("WWW-Authenticate", "NTLM")
			w.WriteHeader(401)
		}
	}))
	srv.Config.ConnState = func(net.Conn, http.ConnState) {}
	srv.Start()
	defer srv.Close()
	req := Request{Endpoint: srv.URL, SOAPVersion: "1.1", Body: "<ping/>", Auth: Auth{Type: "ntlm", Username: `CORP\ann`, Password: "pa55"}}
	resp, err := Send(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 200 {
		t.Fatalf("status %d: %s", resp.Status, resp.Body)
	}
	req.Auth.Password = "wrong"
	if resp, err := Send(context.Background(), req); err != nil || resp.Status != 401 {
		t.Fatalf("wrong password: %v %v", err, resp)
	}
}

func TestDigestHandshake(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		if !strings.HasPrefix(h, "Digest ") {
			w.Header().Set("WWW-Authenticate", `Digest realm="soap", qop="auth", nonce="abc123", algorithm=SHA-256, opaque="xyz"`)
			w.WriteHeader(401)
			return
		}
		p := parseAuthParams(strings.TrimPrefix(h, "Digest "))
		want, _ := digestAuthorization(map[string]string{"realm": "soap", "qop": "auth", "nonce": "abc123", "algorithm": "SHA-256", "opaque": "xyz"}, "ann", "pw", "POST", p["uri"], p["cnonce"], 1)
		if want != h || p["uri"] != "/svc?x=1" {
			http.Error(w, "bad digest", 401)
			return
		}
		w.Write([]byte("<ok/>"))
	}))
	defer srv.Close()
	resp, err := Send(context.Background(), Request{Endpoint: srv.URL + "/svc?x=1", SOAPVersion: "1.2", Body: "<x/>", Auth: Auth{Type: "digest", Username: "ann", Password: "pw"}})
	if err != nil || resp.Status != 200 {
		t.Fatalf("%v %+v", err, resp)
	}
}
