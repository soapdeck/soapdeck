package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
)

// accessState decides who gets the token that the API asks for. Any account on the computer can connect to a loopback
// port, so the page itself holds no secret. It gets the token in exchange for a key in the part of its address after
// the #, which browsers send to nobody.
type accessState struct {
	mu      sync.Mutex
	session string          // the token pages get, new in every run
	link    string          // the key in LinkURL
	launch  map[string]bool // keys in LaunchURLs that are still unused
}

func randomKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// LaunchURL is the address to start a browser with. It works once, and only for a browser of the account SoapDeck runs
// in: on Linux and macOS, other accounts can see the address in the browser's command line and might be faster.
func (s *Server) LaunchURL(base string) string {
	k := randomKey()
	s.access.mu.Lock()
	defer s.access.mu.Unlock()
	s.access.launch[k] = true
	return base + "#key=" + k
}

// LinkURL is the address to show to the user, for a browser of their choice. It works until SoapDeck stops.
func (s *Server) LinkURL(base string) string { return base + "#key=" + s.access.link }

func same(a, b string) bool { return b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// authorized says whether a request may use the API: with the token of a page, or with the one SoapDeck was started with.
func (s *Server) authorized(token string) bool {
	return same(token, s.access.session) || same(token, s.Token)
}

// open gives a page the token in exchange for the key from its address.
func (s *Server) open(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	if !same(in.Key, s.access.link) && !same(in.Key, s.Token) && !s.redeem(in.Key, r) {
		jsonErr(w, 403, "this link was already used, or belongs to an earlier start of SoapDeck")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOut(w, map[string]string{"token": s.access.session})
}

func (s *Server) redeem(key string, r *http.Request) bool {
	s.access.mu.Lock()
	known := s.access.launch[key]
	s.access.mu.Unlock()
	if !known {
		return false
	}
	server, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if server == nil || !sameAccount(r.RemoteAddr, server.String()) { // the key stays valid for the browser it was made for
		log.Print("refused to open SoapDeck for a program that does not run in your account")
		return false
	}
	s.access.mu.Lock()
	defer s.access.mu.Unlock()
	known = s.access.launch[key]
	delete(s.access.launch, key)
	return known
}

// wslVersion says whether the text of /proc/version is that of the Windows Subsystem for Linux.
func wslVersion(s string) bool { return strings.Contains(strings.ToLower(s), "microsoft") }
