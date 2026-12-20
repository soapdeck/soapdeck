package soapclient

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"hash"
	"strings"

	"github.com/beevik/etree"
	"github.com/russellhaering/goxmldsig/etreeutils"
)

const (
	nsEnc      = "http://www.w3.org/2001/04/xmlenc#"
	nsEnc11    = "http://www.w3.org/2009/xmlenc11#"
	encContent = nsEnc + "Content"
	encElement = nsEnc + "Element"
	ekValue    = "http://docs.oasis-open.org/wss/oasis-wss-soap-message-security-1.1#EncryptedKey"

	algOAEPsha1 = nsEnc + "rsa-oaep-mgf1p"
	algOAEP     = nsEnc11 + "rsa-oaep"
	algRSA15    = nsEnc + "rsa-1_5"
	mgf1sha1    = nsEnc11 + "mgf1sha1"
	mgf1sha256  = nsEnc11 + "mgf1sha256"
	mgf1sha512  = nsEnc11 + "mgf1sha512"
	digSHA1     = "http://www.w3.org/2000/09/xmldsig#sha1"
	digSHA256   = "http://www.w3.org/2001/04/xmlenc#sha256"
	digSHA512   = "http://www.w3.org/2001/04/xmlenc#sha512"
)

var blockAlgs = map[string]struct {
	uri string
	key int
	gcm bool
}{
	"aes128-cbc": {nsEnc + "aes128-cbc", 16, false},
	"aes192-cbc": {nsEnc + "aes192-cbc", 24, false},
	"aes256-cbc": {nsEnc + "aes256-cbc", 32, false},
	"aes128-gcm": {nsEnc11 + "aes128-gcm", 16, true},
	"aes256-gcm": {nsEnc11 + "aes256-gcm", 32, true},
}

func blockByURI(uri string) (name string, key int, gcm bool, ok bool) {
	for n, b := range blockAlgs {
		if b.uri == uri {
			return n, b.key, b.gcm, true
		}
	}
	return "", 0, false, false
}

func blockEncrypt(alg string, key, plain []byte) ([]byte, error) {
	b := blockAlgs[alg]
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if b.gcm {
		g, err := cipher.NewGCM(blk)
		if err != nil {
			return nil, err
		}
		nonce := make([]byte, g.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			return nil, err
		}
		return g.Seal(nonce, nonce, plain, nil), nil
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	data := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}
	out := make([]byte, len(iv)+len(data))
	copy(out, iv)
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(out[len(iv):], data)
	return out, nil
}

func blockDecrypt(gcm bool, key, ct []byte) ([]byte, error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if gcm {
		g, err := cipher.NewGCM(blk)
		if err != nil {
			return nil, err
		}
		if len(ct) < g.NonceSize()+g.Overhead() {
			return nil, fmt.Errorf("ciphertext too short")
		}
		pt, err := g.Open(nil, ct[:g.NonceSize()], ct[g.NonceSize():], nil)
		if err != nil {
			return nil, fmt.Errorf("authentication failed (wrong key or modified data)")
		}
		return pt, nil
	}
	if len(ct) < 2*aes.BlockSize || len(ct)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("ciphertext has invalid length")
	}
	pt := make([]byte, len(ct)-aes.BlockSize)
	cipher.NewCBCDecrypter(blk, ct[:aes.BlockSize]).CryptBlocks(pt, ct[aes.BlockSize:])
	n := int(pt[len(pt)-1])
	if n < 1 || n > aes.BlockSize || n > len(pt) {
		return nil, fmt.Errorf("bad padding (wrong key?)")
	}
	return pt[:len(pt)-n], nil
}

func oaepHash(name string) (crypto.Hash, string, string) {
	switch name {
	case "sha512":
		return crypto.SHA512, digSHA512, mgf1sha512
	case "sha1":
		return crypto.SHA1, digSHA1, mgf1sha1
	}
	return crypto.SHA256, digSHA256, mgf1sha256
}

func newHash(h crypto.Hash) hash.Hash {
	switch h {
	case crypto.SHA1:
		return sha1.New()
	case crypto.SHA512:
		return sha512.New()
	}
	return sha256.New()
}

// serializeChild returns a standalone serialization of el with all in-scope namespaces declared.
func serializeChild(el *etree.Element) (string, error) {
	ctx, err := etreeutils.NSBuildParentContext(el)
	if err != nil {
		return "", err
	}
	det, err := etreeutils.NSDetatch(ctx, el)
	if err != nil {
		return "", err
	}
	d := etree.NewDocument()
	d.SetRoot(det)
	b, err := d.WriteToBytes()
	return string(b), err
}

func escText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", "&#xD;").Replace(s)
}

// EncryptEnvelope applies XML Encryption (WS-Security EncryptedKey + ReferenceList layout) per the Security settings.
// It expects an existing wsse:Security header.
func EncryptEnvelope(env string, s Security) (string, error) {
	certs, err := loadCerts(s.EncryptCertFile, s.EncryptCertPEM)
	if err != nil || len(certs) == 0 {
		return "", fmt.Errorf("encrypt: recipient certificate not configured or unreadable")
	}
	cert := certs[0]
	pub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return "", fmt.Errorf("encrypt: recipient certificate must have an RSA key (got %T)", cert.PublicKey)
	}
	blockName := s.BlockAlg
	if blockName == "" {
		blockName = "aes256-cbc"
	}
	ba, ok := blockAlgs[blockName]
	if !ok {
		return "", fmt.Errorf("encrypt: unknown block algorithm %q", blockName)
	}

	doc := etree.NewDocument()
	if err := doc.ReadFromString(env); err != nil {
		return "", fmt.Errorf("encrypt: envelope is not well-formed XML: %w", err)
	}
	root := doc.Root()
	if root == nil || root.Tag != "Envelope" {
		return "", fmt.Errorf("encrypt: root element is not a SOAP Envelope")
	}
	var header, body, sec *etree.Element
	for _, c := range root.ChildElements() {
		switch c.Tag {
		case "Header":
			header = c
		case "Body":
			body = c
		}
	}
	if header == nil || body == nil {
		return "", fmt.Errorf("encrypt: envelope needs Header and Body")
	}
	for _, c := range header.ChildElements() {
		if c.Tag == "Security" && c.NamespaceURI() == nsWSSE {
			sec = c
			break
		}
	}
	if sec == nil {
		return "", fmt.Errorf("encrypt: no wsse:Security header")
	}
	wsse, wsuP := sec.Space, "wsu"
	for _, a := range sec.Attr {
		if a.Space == "xmlns" && a.Value == nsWSU {
			wsuP = a.Key
		}
	}
	if sec.SelectAttr("xmlns:"+wsuP) == nil {
		sec.CreateAttr("xmlns:"+wsuP, nsWSU)
	}

	key := make([]byte, ba.key)
	if _, err := rand.Read(key); err != nil {
		return "", err
	}
	transport := s.KeyTransport
	if transport == "" {
		transport = "rsa-oaep"
	}
	var wrapped []byte
	var transportURI, digURI, mgfURI string
	switch transport {
	case "rsa-oaep-mgf1p":
		transportURI = algOAEPsha1
		wrapped, err = rsa.EncryptOAEP(sha1.New(), rand.Reader, pub, key, nil)
	case "rsa-oaep":
		var h crypto.Hash
		h, digURI, mgfURI = oaepHash(s.OAEPDigest)
		transportURI = algOAEP
		wrapped, err = rsa.EncryptOAEP(newHash(h), rand.Reader, pub, key, nil)
	case "rsa-1_5":
		transportURI = algRSA15
		wrapped, err = rsa.EncryptPKCS1v15(rand.Reader, pub, key)
	default:
		return "", fmt.Errorf("encrypt: unknown key transport %q", transport)
	}
	if err != nil {
		return "", fmt.Errorf("encrypt: wrapping key: %w", err)
	}

	type part struct {
		id string
		ed *etree.Element
	}
	var parts []part
	n := 0
	newED := func(typ string, plain []byte) (*etree.Element, string, error) {
		ct, err := blockEncrypt(blockName, key, plain)
		if err != nil {
			return nil, "", err
		}
		n++
		id := fmt.Sprintf("ED-%d", n)
		ed := etree.NewElement("xenc:EncryptedData")
		ed.CreateAttr("xmlns:xenc", nsEnc)
		ed.CreateAttr("Id", id)
		ed.CreateAttr("Type", typ)
		ed.CreateElement("xenc:EncryptionMethod").CreateAttr("Algorithm", ba.uri)
		ed.CreateElement("xenc:CipherData").CreateElement("xenc:CipherValue").SetText(base64.StdEncoding.EncodeToString(ct))
		return ed, id, nil
	}

	if s.EncryptUsernameToken {
		for _, c := range sec.ChildElements() {
			if c.Tag == "UsernameToken" {
				plain, err := serializeChild(c)
				if err != nil {
					return "", err
				}
				ed, id, err := newED(encElement, []byte(plain))
				if err != nil {
					return "", err
				}
				idx := c.Index()
				sec.RemoveChild(c)
				sec.InsertChildAt(idx, ed)
				parts = append(parts, part{id, ed})
			}
		}
	}
	if s.EncryptBody {
		if len(body.Child) == 0 {
			return "", fmt.Errorf("encrypt: the SOAP Body is empty")
		}
		var buf strings.Builder
		for _, tk := range body.Child {
			switch t := tk.(type) {
			case *etree.Element:
				x, err := serializeChild(t)
				if err != nil {
					return "", err
				}
				buf.WriteString(x)
			case *etree.CharData:
				buf.WriteString(escText(t.Data))
			}
		}
		ed, id, err := newED(encContent, []byte(buf.String()))
		if err != nil {
			return "", err
		}
		for len(body.Child) > 0 {
			body.RemoveChildAt(0)
		}
		body.AddChild(ed)
		parts = append(parts, part{id, ed})
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("encrypt: nothing selected to encrypt (enable Body or UsernameToken)")
	}

	// EncryptedKey goes before the Signature (receiver decrypts first), otherwise at the end.
	ek := etree.NewElement("xenc:EncryptedKey")
	ek.CreateAttr("xmlns:xenc", nsEnc)
	ek.CreateAttr("Id", "EK-1")
	em := ek.CreateElement("xenc:EncryptionMethod")
	em.CreateAttr("Algorithm", transportURI)
	if transport == "rsa-oaep" {
		em.CreateAttr("xmlns:xenc11", nsEnc11)
		dm := em.CreateElement("ds:DigestMethod")
		dm.CreateAttr("xmlns:ds", nsDS)
		dm.CreateAttr("Algorithm", digURI)
		em.CreateElement("xenc11:MGF").CreateAttr("Algorithm", mgfURI)
	}
	ki := ek.CreateElement("ds:KeyInfo")
	ki.CreateAttr("xmlns:ds", nsDS)
	keyRef := s.EncKeyRef
	if keyRef == "" {
		keyRef = "bst"
	}
	if keyRef == "bst" {
		addBST(sec, wsse, wsuP, cert, "X509-ENC")
	}
	if err := fillSTR(ki.CreateElement(qn(wsse, "SecurityTokenReference")), wsse, cert, keyRef, "X509-ENC"); err != nil {
		return "", fmt.Errorf("encrypt: %w", err)
	}
	ek.CreateElement("xenc:CipherData").CreateElement("xenc:CipherValue").SetText(base64.StdEncoding.EncodeToString(wrapped))
	rl := ek.CreateElement("xenc:ReferenceList")
	for _, p := range parts {
		rl.CreateElement("xenc:DataReference").CreateAttr("URI", "#"+p.id)
	}
	pos := len(sec.Child)
	for i, c := range sec.Child {
		if e, ok := c.(*etree.Element); ok && e.Tag == "Signature" && e.NamespaceURI() == nsDS {
			pos = i
			break
		}
	}
	sec.InsertChildAt(pos, ek)
	out, err := doc.WriteToString()
	return strings.TrimSpace(out), err
}

// ---- decryption ----

type DecryptConfig struct {
	Enabled        bool   `json:"enabled"`
	UseTLSIdentity bool   `json:"useTlsIdentity"`
	P12File        string `json:"p12File,omitempty"`
	P12Password    string `json:"p12Password,omitempty"`
	CertFile       string `json:"certFile,omitempty"`
	KeyFile        string `json:"keyFile,omitempty"`
	CertPEM        string `json:"certPem,omitempty"`
	KeyPEM         string `json:"keyPem,omitempty"`
	KeyPassword    string `json:"keyPassword,omitempty"` // for an encrypted PEM private key
}

type DecryptResult struct {
	Encrypted bool     `json:"encrypted"`
	Success   bool     `json:"success"`
	Parts     []string `json:"parts,omitempty"`
	Checks    []Check  `json:"checks"`
}

func (r *DecryptResult) add(status, name, detail string) {
	r.Checks = append(r.Checks, Check{name, status, detail})
}

func unwrapKey(ek *etree.Element, priv *rsa.PrivateKey) ([]byte, error) {
	em := ek.SelectElement("EncryptionMethod")
	cv := ek.FindElement("./CipherData/CipherValue")
	if em == nil || cv == nil {
		return nil, fmt.Errorf("EncryptedKey is missing EncryptionMethod or CipherValue")
	}
	ct, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(cv.Text()), ""))
	if err != nil {
		return nil, fmt.Errorf("EncryptedKey CipherValue is not valid base64")
	}
	switch alg := em.SelectAttrValue("Algorithm", ""); alg {
	case algRSA15:
		return rsa.DecryptPKCS1v15(nil, priv, ct)
	case algOAEPsha1:
		return rsa.DecryptOAEP(sha1.New(), nil, priv, ct, nil)
	case algOAEP:
		dig, mgf := digSHA1, mgf1sha1
		if d := em.SelectElement("DigestMethod"); d != nil {
			dig = d.SelectAttrValue("Algorithm", digSHA1)
		}
		if m := em.SelectElement("MGF"); m != nil {
			mgf = m.SelectAttrValue("Algorithm", mgf1sha1)
		}
		var h crypto.Hash
		var wantMGF string
		switch dig {
		case digSHA1:
			h, wantMGF = crypto.SHA1, mgf1sha1
		case digSHA256:
			h, wantMGF = crypto.SHA256, mgf1sha256
		case digSHA512:
			h, wantMGF = crypto.SHA512, mgf1sha512
		default:
			return nil, fmt.Errorf("unsupported OAEP digest %q", dig)
		}
		if mgf != wantMGF {
			return nil, fmt.Errorf("unsupported OAEP combination (digest %s with MGF %s); only matching hashes are supported", dig, mgf)
		}
		return rsa.DecryptOAEP(newHash(h), nil, priv, ct, nil)
	default:
		return nil, fmt.Errorf("unsupported key transport algorithm %q", alg)
	}
}

// inScopeNS renders the namespace declarations visible at el as attribute text.
func inScopeNS(el *etree.Element) string {
	seen := map[string]bool{}
	var b strings.Builder
	for e := el; e != nil; e = e.Parent() {
		for _, a := range e.Attr {
			var name string
			switch {
			case a.Space == "xmlns":
				name = "xmlns:" + a.Key
			case a.Space == "" && a.Key == "xmlns":
				name = "xmlns"
			default:
				continue
			}
			if !seen[name] {
				seen[name] = true
				b.WriteString(" " + name + `="` + strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;").Replace(a.Value) + `"`)
			}
		}
	}
	return b.String()
}

// Decrypt decrypts every EncryptedData it can resolve in a SOAP message and returns the plaintext message.
func Decrypt(msg []byte, cfg DecryptConfig, tlsID TLSConfig) ([]byte, *DecryptResult, error) {
	res := &DecryptResult{}
	doc := etree.NewDocument()
	if err := doc.ReadFromBytes(msg); err != nil || doc.Root() == nil {
		return msg, res, nil // not XML: nothing to do
	}
	var eds, eks []*etree.Element
	var walk func(*etree.Element)
	walk = func(e *etree.Element) {
		switch {
		case e.Tag == "EncryptedData" && e.NamespaceURI() == nsEnc:
			eds = append(eds, e)
		case e.Tag == "EncryptedKey" && e.NamespaceURI() == nsEnc:
			eks = append(eks, e)
		}
		for _, c := range e.ChildElements() {
			walk(c)
		}
	}
	walk(doc.Root())
	if len(eds) == 0 {
		return msg, res, nil
	}
	res.Encrypted = true

	var signer crypto.Signer
	var err error
	if cfg.UseTLSIdentity {
		signer, _, err = LoadIdentity(tlsID.PKCS12File, tlsID.PKCS12Password, tlsID.ClientCertFile, tlsID.ClientKeyFile, tlsID.ClientCertPEM, tlsID.ClientKeyPEM, tlsID.ClientKeyPassword)
	} else {
		signer, _, err = LoadIdentity(cfg.P12File, cfg.P12Password, cfg.CertFile, cfg.KeyFile, cfg.CertPEM, cfg.KeyPEM, cfg.KeyPassword)
	}
	if err != nil {
		res.add("fail", "Decryption key", err.Error())
		return msg, res, fmt.Errorf("decrypt: %w", err)
	}
	priv, ok := signer.(*rsa.PrivateKey)
	if !ok {
		res.add("fail", "Decryption key", fmt.Sprintf("an RSA private key is required (got %T)", signer))
		return msg, res, fmt.Errorf("decrypt: RSA key required")
	}

	keys := map[string][]byte{} // EncryptedKey Id -> symmetric key
	var firstKey []byte
	var processed []*etree.Element
	for _, ek := range eks {
		k, err := unwrapKey(ek, priv)
		if err != nil {
			res.add("fail", "Unwrap key "+ek.SelectAttrValue("Id", ""), err.Error())
			continue
		}
		res.add("ok", "Unwrap key "+ek.SelectAttrValue("Id", ""), "decrypted with the configured private key")
		keys[ek.SelectAttrValue("Id", "")] = k
		if firstKey == nil {
			firstKey = k
		}
		processed = append(processed, ek)
	}

	ok = true
	for _, ed := range eds {
		id := ed.SelectAttrValue("Id", "(no id)")
		key := (func() []byte {
			if ki := ed.SelectElement("KeyInfo"); ki != nil {
				if inl := ki.SelectElement("EncryptedKey"); inl != nil {
					if k, err := unwrapKey(inl, priv); err == nil {
						return k
					}
				}
				if r := ki.FindElement(".//Reference"); r != nil {
					if k, found := keys[strings.TrimPrefix(r.SelectAttrValue("URI", ""), "#")]; found {
						return k
					}
				}
			}
			// ReferenceList on an EncryptedKey pointing here
			for _, ek := range processed {
				for _, dr := range ek.FindElements(".//DataReference") {
					if strings.TrimPrefix(dr.SelectAttrValue("URI", ""), "#") == ed.SelectAttrValue("Id", "\x00") {
						return keys[ek.SelectAttrValue("Id", "")]
					}
				}
			}
			if len(keys) == 1 {
				return firstKey
			}
			return nil
		})()
		if key == nil {
			res.add("fail", "Decrypt "+id, "no key could be resolved for this EncryptedData")
			ok = false
			continue
		}
		em := ed.SelectElement("EncryptionMethod")
		if em == nil {
			res.add("fail", "Decrypt "+id, "EncryptionMethod missing")
			ok = false
			continue
		}
		_, klen, gcm, known := blockByURI(em.SelectAttrValue("Algorithm", ""))
		if !known {
			res.add("fail", "Decrypt "+id, "unsupported algorithm "+em.SelectAttrValue("Algorithm", ""))
			ok = false
			continue
		}
		if len(key) != klen {
			res.add("fail", "Decrypt "+id, fmt.Sprintf("key length %d does not match the algorithm (%d)", len(key), klen))
			ok = false
			continue
		}
		cv := ed.FindElement("./CipherData/CipherValue")
		if cv == nil {
			res.add("fail", "Decrypt "+id, "only inline CipherValue is supported")
			ok = false
			continue
		}
		ct, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(cv.Text()), ""))
		if err != nil {
			res.add("fail", "Decrypt "+id, "CipherValue is not valid base64")
			ok = false
			continue
		}
		plain, err := blockDecrypt(gcm, key, ct)
		if err != nil {
			res.add("fail", "Decrypt "+id, err.Error())
			ok = false
			continue
		}
		parent := ed.Parent()
		wrapper := etree.NewDocument()
		if err := wrapper.ReadFromString("<w" + inScopeNS(parent) + ">" + string(plain) + "</w>"); err != nil {
			res.add("fail", "Decrypt "+id, "decrypted data is not well-formed XML: "+err.Error())
			ok = false
			continue
		}
		idx := ed.Index()
		parent.RemoveChildAt(idx)
		toks := append([]etree.Token{}, wrapper.Root().Child...)
		for i, tk := range toks {
			parent.InsertChildAt(idx+i, tk)
		}
		what := "Body content"
		if ed.SelectAttrValue("Type", "") == encElement {
			what = "element"
			if len(toks) > 0 {
				if e, isEl := toks[0].(*etree.Element); isEl {
					what = e.Tag
				}
			}
		} else if parent.Tag != "Body" {
			what = parent.Tag + " content"
		}
		res.Parts = append(res.Parts, what)
		res.add("ok", "Decrypt "+id, what)
	}
	for _, ek := range processed {
		if p := ek.Parent(); p != nil {
			p.RemoveChild(ek)
		}
	}
	res.Success = ok
	out, err := doc.WriteToString()
	if err != nil {
		return msg, res, err
	}
	if !ok {
		return msg, res, nil
	}
	return []byte(out), res, nil
}

var _ = x509.ParseCertificate
