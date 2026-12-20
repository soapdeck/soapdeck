package soapclient

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Security configures WS-Security / WS-Addressing header injection.
type Security struct {
	UsernameToken  bool   `json:"usernameToken"`
	Username       string `json:"username,omitempty"`
	Password       string `json:"password,omitempty"`
	PasswordType   string `json:"passwordType,omitempty"` // "text" (default) or "digest"
	Nonce          bool   `json:"nonce"`
	Created        bool   `json:"created"`
	Timestamp      bool   `json:"timestamp"`
	TTLSeconds     int    `json:"ttlSeconds,omitempty"`
	MustUnderstand bool   `json:"mustUnderstand"`

	// XML signature (WS-Security X.509 token profile, exclusive c14n)
	Sign            bool   `json:"sign"`
	SignBody        bool   `json:"signBody"`
	SignTimestamp   bool   `json:"signTimestamp"`
	SignAddressing  bool   `json:"signAddressing"`
	UseTLSIdentity  bool   `json:"useTlsIdentity"` // reuse the connection profile's client certificate
	SignP12File     string `json:"signP12File,omitempty"`
	SignP12Password string `json:"signP12Password,omitempty"`
	SignCertFile    string `json:"signCertFile,omitempty"`
	SignKeyFile     string `json:"signKeyFile,omitempty"`
	SignCertPEM     string `json:"signCertPem,omitempty"`
	SignKeyPEM      string `json:"signKeyPem,omitempty"`
	SignKeyPassword string `json:"signKeyPassword,omitempty"` // for an encrypted PEM private key
	DigestAlg       string `json:"digestAlg,omitempty"`       // sha256 (default) | sha1 | sha512
	KeyRef          string `json:"keyRef,omitempty"`          // bst (default) | issuerSerial | ski | thumbprint

	// XML Encryption (recipient certificate encrypts a random AES key; the key is sent as EncryptedKey)
	Encrypt              bool   `json:"encrypt"`
	EncryptBody          bool   `json:"encryptBody"`
	EncryptUsernameToken bool   `json:"encryptUsernameToken"`
	EncryptCertFile      string `json:"encryptCertFile,omitempty"`
	EncryptCertPEM       string `json:"encryptCertPem,omitempty"`
	BlockAlg             string `json:"blockAlg,omitempty"`     // aes256-cbc (default) aes128-cbc aes192-cbc aes128-gcm aes256-gcm
	KeyTransport         string `json:"keyTransport,omitempty"` // rsa-oaep (default, SHA-2) | rsa-oaep-mgf1p (SHA-1) | rsa-1_5 (legacy)
	OAEPDigest           string `json:"oaepDigest,omitempty"`   // sha256 (default) sha1 sha512, for rsa-oaep
	EncKeyRef            string `json:"encKeyRef,omitempty"`    // bst (default) | issuerSerial | ski | thumbprint
	EncryptFirst         bool   `json:"encryptFirst"`           // default: sign, then encrypt

	Addressing bool   `json:"addressing"`         // WS-Addressing
	Reliable   bool   `json:"reliable,omitempty"` // one synchronous WS-RM 1.1 sequence per send
	To         string `json:"to,omitempty"`       // "" = the endpoint, "none" = no wsa:To
	// optional WS-Addressing overrides; empty means the default (Action = SOAPAction, a random MessageID,
	// anonymous ReplyTo)
	WSAAction         string `json:"wsaAction,omitempty"`
	WSAVersion        string `json:"wsaVersion,omitempty"` // "" (W3C 2005/08) | "2004/08" (Member Submission)
	WSAFrom           string `json:"wsaFrom,omitempty"`
	WSAReplyTo        string `json:"wsaReplyTo,omitempty"`
	WSAFaultTo        string `json:"wsaFaultTo,omitempty"`
	WSAMessageID      string `json:"wsaMessageId,omitempty"` // "none" leaves it out
	WSARelatesTo      string `json:"wsaRelatesTo,omitempty"`
	WSAMustUnderstand bool   `json:"wsaMustUnderstand,omitempty"`
}

const nsWSA2004 = "http://schemas.xmlsoap.org/ws/2004/08/addressing"

// wsaNS returns the WS-Addressing namespace in use and its anonymous address.
func (s Security) wsaNS() (ns, anon string) {
	if s.WSAVersion == "2004/08" {
		return nsWSA2004, nsWSA2004 + "/role/anonymous"
	}
	return nsWSA, nsWSA + "/anonymous"
}

const (
	nsWSSE = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd"
	nsWSU  = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd"
	nsWSA  = "http://www.w3.org/2005/08/addressing"
	pwText = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-username-token-profile-1.0#PasswordText"
	pwDig  = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-username-token-profile-1.0#PasswordDigest"
	b64Enc = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-soap-message-security-1.0#Base64Binary"
)

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func xe(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

var (
	reEnvelope   = regexp.MustCompile(`<(\w+:)?Envelope\b[^>]*>`)
	reHeaderOpen = regexp.MustCompile(`<((\w+):)?Header\b[^>]*?(/?)>`)
	reBodyOpen   = regexp.MustCompile(`<((\w+):)?Body\b`)
)

func envPrefix(env string) string {
	m := reEnvelope.FindStringSubmatch(env)
	if m == nil {
		return "soapenv:"
	}
	return m[1]
}

// BuildHeaders returns header-block XML for the given security settings.
func (s Security) BuildHeaders(envPfx string, now time.Time, action, to string) (string, error) {
	var sb strings.Builder
	withTS := s.Timestamp || (s.Sign && s.SignTimestamp)
	if s.UsernameToken || withTS || s.Sign || s.Encrypt {
		mu := ""
		if s.MustUnderstand {
			mu = " " + envPfx + `mustUnderstand="1"`
		}
		sb.WriteString(`<wsse:Security xmlns:wsse="` + nsWSSE + `" xmlns:wsu="` + nsWSU + `"` + mu + ">")
		created := now.UTC().Format("2006-01-02T15:04:05.000Z")
		if withTS {
			ttl := s.TTLSeconds
			if ttl <= 0 {
				ttl = 300
			}
			sb.WriteString(`<wsu:Timestamp wsu:Id="TS-1"><wsu:Created>` + created + `</wsu:Created><wsu:Expires>` +
				now.Add(time.Duration(ttl)*time.Second).UTC().Format("2006-01-02T15:04:05.000Z") + `</wsu:Expires></wsu:Timestamp>`)
		}
		if s.UsernameToken {
			sb.WriteString(`<wsse:UsernameToken wsu:Id="UsernameToken-1"><wsse:Username>` + xe(s.Username) + `</wsse:Username>`)
			digest := s.PasswordType == "digest"
			var nonce []byte
			if s.Nonce || digest {
				nonce = make([]byte, 16)
				if _, err := rand.Read(nonce); err != nil {
					return "", err
				}
			}
			if digest {
				h := sha1.New()
				h.Write(nonce)
				h.Write([]byte(created))
				h.Write([]byte(s.Password))
				sb.WriteString(`<wsse:Password Type="` + pwDig + `">` + base64.StdEncoding.EncodeToString(h.Sum(nil)) + `</wsse:Password>`)
			} else {
				sb.WriteString(`<wsse:Password Type="` + pwText + `">` + xe(s.Password) + `</wsse:Password>`)
			}
			if nonce != nil {
				sb.WriteString(`<wsse:Nonce EncodingType="` + b64Enc + `">` + base64.StdEncoding.EncodeToString(nonce) + `</wsse:Nonce>`)
			}
			if s.Created || digest {
				sb.WriteString(`<wsu:Created>` + created + `</wsu:Created>`)
			}
			sb.WriteString(`</wsse:UsernameToken>`)
		}
		sb.WriteString(`</wsse:Security>`)
	}
	if s.Addressing {
		id := make([]byte, 16)
		_, _ = rand.Read(id)
		id[6] = id[6]&0x0f | 0x40
		id[8] = id[8]&0x3f | 0x80
		uuid := fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:])
		if s.To != "" {
			to = s.To
		}
		if to == "none" {
			to = ""
		}
		if s.WSAAction != "" {
			action = s.WSAAction
		}
		ns, anon := s.wsaNS()
		mu := ""
		if s.WSAMustUnderstand {
			mu = " " + envPfx + `mustUnderstand="1"` // envPfx includes the colon, as for the Security header
		}
		w := `<wsa:%s xmlns:wsa="` + ns + `"` + mu + `>%s</wsa:%s>`
		epr := func(tag, addr string) {
			sb.WriteString(`<wsa:` + tag + ` xmlns:wsa="` + ns + `"` + mu + `><wsa:Address>` + xe(addr) + `</wsa:Address></wsa:` + tag + `>`)
		}
		if action != "" {
			sb.WriteString(fmt.Sprintf(w, "Action", xe(action), "Action"))
		}
		if to != "" {
			sb.WriteString(fmt.Sprintf(w, "To", xe(to), "To"))
		}
		switch s.WSAMessageID {
		case "none":
		case "":
			sb.WriteString(fmt.Sprintf(w, "MessageID", "urn:uuid:"+uuid, "MessageID"))
		default:
			sb.WriteString(fmt.Sprintf(w, "MessageID", xe(s.WSAMessageID), "MessageID"))
		}
		if s.WSARelatesTo != "" {
			sb.WriteString(fmt.Sprintf(w, "RelatesTo", xe(s.WSARelatesTo), "RelatesTo"))
		}
		if s.WSAFrom != "" {
			epr("From", s.WSAFrom)
		}
		epr("ReplyTo", orStr(s.WSAReplyTo, anon))
		if s.WSAFaultTo != "" {
			epr("FaultTo", s.WSAFaultTo)
		}
	}
	return sb.String(), nil
}

// InjectHeader inserts header-block XML into a SOAP envelope's Header (creating it if absent).
func InjectHeader(env, blocks string) string {
	if blocks == "" {
		return env
	}
	if loc := reHeaderOpen.FindStringSubmatchIndex(env); loc != nil {
		full := env[loc[0]:loc[1]]
		pfx := ""
		if loc[4] >= 0 {
			pfx = env[loc[4]:loc[5]] + ":"
		}
		if strings.HasSuffix(full, "/>") { // <Header/>
			open := strings.TrimSuffix(full, "/>") + ">"
			return env[:loc[0]] + open + blocks + "</" + pfx + "Header>" + env[loc[1]:]
		}
		return env[:loc[1]] + blocks + env[loc[1]:]
	}
	if loc := reBodyOpen.FindStringSubmatchIndex(env); loc != nil {
		pfx := ""
		if loc[4] >= 0 {
			pfx = env[loc[4]:loc[5]] + ":"
		}
		return env[:loc[0]] + "<" + pfx + "Header>" + blocks + "</" + pfx + "Header>" + env[loc[0]:]
	}
	return env
}
