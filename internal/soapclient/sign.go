package soapclient

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"fmt"
	"math/big"
	"os"
	"strings"
	"time"

	"github.com/beevik/etree"
	dsig "github.com/russellhaering/goxmldsig"
	"software.sslmate.com/src/go-pkcs12"
)

const (
	nsDS    = "http://www.w3.org/2000/09/xmldsig#"
	c14nExc = "http://www.w3.org/2001/10/xml-exc-c14n#"
	x509VT  = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-x509-token-profile-1.0#X509v3"
	skiVT   = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-x509-token-profile-1.0#X509SubjectKeyIdentifier"
	thumbVT = "http://docs.oasis-open.org/wss/oasis-wss-soap-message-security-1.1#ThumbprintSHA1"
)

// LoadIdentity loads a signing key + leaf certificate from PKCS#12 or PEM (files or inline).
func LoadIdentity(p12File, p12Pass, certFile, keyFile, certPEM, keyPEM, keyPass string) (crypto.Signer, *x509.Certificate, error) {
	if p12File != "" {
		data, err := os.ReadFile(p12File)
		if err != nil {
			return nil, nil, fmt.Errorf("read PKCS#12: %w", err)
		}
		key, cert, _, err := pkcs12.DecodeChain(data, p12Pass)
		if err != nil {
			return nil, nil, fmt.Errorf("decode PKCS#12 (wrong password?): %w", err)
		}
		s, ok := key.(crypto.Signer)
		if !ok {
			return nil, nil, fmt.Errorf("PKCS#12 key type %T cannot sign", key)
		}
		return s, cert, nil
	}
	cp, kp := []byte(certPEM), []byte(keyPEM)
	var err error
	if certFile != "" {
		if cp, err = os.ReadFile(certFile); err != nil {
			return nil, nil, fmt.Errorf("read certificate: %w", err)
		}
	}
	if keyFile != "" {
		if kp, err = os.ReadFile(keyFile); err != nil {
			return nil, nil, fmt.Errorf("read key: %w", err)
		}
	}
	if len(cp) == 0 {
		return nil, nil, fmt.Errorf("no signing certificate configured")
	}
	if len(kp) == 0 {
		kp = cp
	}
	if kp, err = UnlockPEM(kp, keyPass); err != nil {
		return nil, nil, fmt.Errorf("private key: %w", err)
	}
	pair, err := tls.X509KeyPair(cp, kp)
	if err != nil {
		return nil, nil, fmt.Errorf("signing certificate/key: %w", err)
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, nil, err
	}
	s, ok := pair.PrivateKey.(crypto.Signer)
	if !ok {
		return nil, nil, fmt.Errorf("private key type %T cannot sign", pair.PrivateKey)
	}
	return s, cert, nil
}

type algs struct {
	hash      crypto.Hash
	digestURI string
	sigURI    string
}

func pickAlgs(name string, pub crypto.PublicKey) (algs, error) {
	var a algs
	switch name {
	case "sha1":
		a = algs{crypto.SHA1, "http://www.w3.org/2000/09/xmldsig#sha1", ""}
	case "sha384":
		a = algs{crypto.SHA384, "http://www.w3.org/2001/04/xmldsig-more#sha384", ""}
	case "sha512":
		a = algs{crypto.SHA512, "http://www.w3.org/2001/04/xmlenc#sha512", ""}
	default:
		a = algs{crypto.SHA256, "http://www.w3.org/2001/04/xmlenc#sha256", ""}
	}
	suffix := map[crypto.Hash]string{crypto.SHA1: "sha1", crypto.SHA256: "sha256", crypto.SHA384: "sha384", crypto.SHA512: "sha512"}[a.hash]
	switch pub.(type) {
	case *rsa.PublicKey:
		if a.hash == crypto.SHA1 {
			a.sigURI = "http://www.w3.org/2000/09/xmldsig#rsa-sha1"
		} else {
			a.sigURI = "http://www.w3.org/2001/04/xmldsig-more#rsa-" + suffix
		}
	case *ecdsa.PublicKey:
		a.sigURI = "http://www.w3.org/2001/04/xmldsig-more#ecdsa-" + suffix
	default:
		return a, fmt.Errorf("unsupported key type %T (RSA and ECDSA are supported)", pub)
	}
	return a, nil
}

func hashBytes(h crypto.Hash, b []byte) []byte {
	switch h {
	case crypto.SHA1:
		s := sha1.Sum(b)
		return s[:]
	case crypto.SHA384:
		s := sha512.Sum384(b)
		return s[:]
	case crypto.SHA512:
		s := sha512.Sum512(b)
		return s[:]
	}
	s := sha256.Sum256(b)
	return s[:]
}

func rawECDSA(der []byte, curveBytes int) ([]byte, error) {
	var sig struct{ R, S *big.Int }
	if _, err := asn1.Unmarshal(der, &sig); err != nil {
		return nil, err
	}
	out := make([]byte, 2*curveBytes)
	sig.R.FillBytes(out[:curveBytes])
	sig.S.FillBytes(out[curveBytes:])
	return out, nil
}

var excC14n = dsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList("")

// c14nOf returns the exclusive canonical form of el as it sits in its document.
// The canonicalizer rewrites its input, so it runs on a detached copy that carries the in-scope namespaces.
func c14nOf(el *etree.Element) ([]byte, error) { return c14nWith(excC14n, el) }

// newDocument writes line breaks in the text as references, as in the canonical form that is signed: a reader turns a bare
// carriage return into a line feed.
func newDocument() *etree.Document {
	doc := etree.NewDocument()
	doc.WriteSettings.CanonicalText, doc.WriteSettings.CanonicalAttrVal = true, true
	return doc
}

// wsuPrefix returns a prefix for the wsu namespace on el, and declares one if needed.
func wsuPrefix(el *etree.Element) string {
	used := map[string]string{}
	for e := el; e != nil; e = e.Parent() {
		for _, a := range e.Attr {
			if _, inner := used[a.Key]; a.Space == "xmlns" && !inner {
				used[a.Key] = a.Value
			}
		}
	}
	name := "wsu"
	for n := 2; used[name] != "" && used[name] != nsWSU; n++ {
		name = fmt.Sprintf("wsu%d", n)
	}
	for _, a := range el.Attr { // a declaration on the element itself keeps it readable on its own
		if a.Space == "xmlns" && a.Value == nsWSU {
			return a.Key
		}
	}
	el.CreateAttr("xmlns:"+name, nsWSU)
	return name
}

// wsuID is the full name of the element's wsu:Id attribute; "" without one.
func wsuID(el *etree.Element) string {
	for i := range el.Attr {
		if a := &el.Attr[i]; a.Key == "Id" && a.Space != "" && a.NamespaceURI() == nsWSU {
			return a.FullKey()
		}
	}
	return ""
}

// idsIn counts the elements for each Id in the message.
func idsIn(root *etree.Element) map[string]int {
	out := map[string]int{}
	var walk func(*etree.Element)
	walk = func(e *etree.Element) {
		for _, id := range idsOf(e) {
			out[id]++
		}
		for _, c := range e.ChildElements() {
			walk(c)
		}
	}
	walk(root)
	return out
}

func freeID(taken map[string]int, kind string) string {
	for n := 1; ; n++ {
		if id := fmt.Sprintf("%s-%d", kind, n); taken[id] == 0 {
			taken[id]++
			return id
		}
	}
}

// SignEnvelope adds a WS-Security XML Signature (exclusive c14n) over the selected parts of the envelope.
// It must run after every other modification of the message.
func SignEnvelope(env string, s Security, tlsID TLSConfig) (string, error) {
	var signer crypto.Signer
	var cert *x509.Certificate
	var err error
	if s.UseTLSIdentity {
		signer, cert, err = LoadIdentity(tlsID.PKCS12File, tlsID.PKCS12Password, tlsID.ClientCertFile, tlsID.ClientKeyFile, tlsID.ClientCertPEM, tlsID.ClientKeyPEM, tlsID.ClientKeyPassword)
	} else {
		signer, cert, err = LoadIdentity(s.SignP12File, s.SignP12Password, s.SignCertFile, s.SignKeyFile, s.SignCertPEM, s.SignKeyPEM, s.SignKeyPassword)
	}
	if err != nil {
		return "", err
	}
	al, err := pickAlgs(s.DigestAlg, signer.Public())
	if err != nil {
		return "", err
	}

	doc := newDocument()
	doc.WriteSettings.CanonicalEndTags = false
	if err := doc.ReadFromString(env); err != nil {
		return "", fmt.Errorf("sign: envelope is not well-formed XML: %w", err)
	}
	root := doc.Root()
	if root == nil || root.Tag != "Envelope" {
		return "", fmt.Errorf("sign: root element is not a SOAP Envelope")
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
	if body == nil || header == nil {
		return "", fmt.Errorf("sign: envelope needs Header and Body")
	}
	for _, c := range header.ChildElements() {
		if c.Tag == "Security" && c.NamespaceURI() == nsWSSE {
			sec = c
			break
		}
	}
	if sec == nil {
		return "", fmt.Errorf("sign: no wsse:Security header to attach the signature to")
	}
	wsse, wsuP := sec.Space, wsuPrefix(sec)
	q := func(prefix, local string) string {
		if prefix == "" {
			return local
		}
		return prefix + ":" + local
	}

	// Choose what to sign.
	type target struct {
		el *etree.Element
		id string
	}
	var targets []target
	taken := idsIn(root) // the message may be one that was sent before
	add := func(el *etree.Element) {
		for i := range el.Attr {
			if a := &el.Attr[i]; a.Key == "Id" && a.Space != "" && a.NamespaceURI() == nsWSU && a.Value != "" && taken[a.Value] == 1 {
				targets = append(targets, target{el, a.Value})
				return
			}
		}
		el.RemoveAttr(wsuID(el))
		id := freeID(taken, "id")
		el.CreateAttr(wsuPrefix(el)+":Id", id)
		targets = append(targets, target{el, id})
	}
	if s.SignBody {
		add(body)
	}
	for _, c := range sec.ChildElements() {
		if c.Tag == "Timestamp" && s.SignTimestamp {
			add(c)
		}
	}
	if s.SignAddressing {
		for _, c := range header.ChildElements() {
			if c.NamespaceURI() == nsWSA || c.NamespaceURI() == nsWSA2004 {
				add(c)
			}
		}
	}
	if len(targets) == 0 {
		return "", fmt.Errorf("sign: nothing selected to sign (enable Body, Timestamp or Addressing headers)")
	}

	// Security token reference.
	keyRef := s.KeyRef
	if keyRef == "" {
		keyRef = "bst"
	}
	bstID := ""
	if keyRef == "bst" {
		bstID = freeID(taken, "X509")
		addBST(sec, wsse, wsuP, cert, bstID)
	}

	sig := sec.CreateElement("ds:Signature")
	sig.CreateAttr("xmlns:ds", nsDS)
	si := sig.CreateElement("ds:SignedInfo")
	si.CreateElement("ds:CanonicalizationMethod").CreateAttr("Algorithm", c14nExc)
	si.CreateElement("ds:SignatureMethod").CreateAttr("Algorithm", al.sigURI)
	for _, t := range targets {
		ref := si.CreateElement("ds:Reference")
		ref.CreateAttr("URI", "#"+t.id)
		tr := ref.CreateElement("ds:Transforms").CreateElement("ds:Transform")
		tr.CreateAttr("Algorithm", c14nExc)
		ref.CreateElement("ds:DigestMethod").CreateAttr("Algorithm", al.digestURI)
		dv := ref.CreateElement("ds:DigestValue")
		cb, err := c14nOf(t.el)
		if err != nil {
			return "", fmt.Errorf("sign: canonicalize %s: %w", t.id, err)
		}
		dv.SetText(base64.StdEncoding.EncodeToString(hashBytes(al.hash, cb)))
	}
	sv := sig.CreateElement("ds:SignatureValue")
	ki := sig.CreateElement("ds:KeyInfo")
	if err := fillSTR(ki.CreateElement(q(wsse, "SecurityTokenReference")), wsse, cert, keyRef, bstID); err != nil {
		return "", err
	}

	sib, err := c14nOf(si)
	if err != nil {
		return "", fmt.Errorf("sign: canonicalize SignedInfo: %w", err)
	}
	digest := hashBytes(al.hash, sib)
	raw, err := signer.Sign(rand.Reader, digest, al.hash)
	if err != nil {
		return "", fmt.Errorf("sign: %w", err)
	}
	if pk, ok := signer.Public().(*ecdsa.PublicKey); ok {
		if raw, err = rawECDSA(raw, (pk.Curve.Params().BitSize+7)/8); err != nil {
			return "", err
		}
	}
	sv.SetText(base64.StdEncoding.EncodeToString(raw))
	out, err := doc.WriteToString()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// SecureEnvelope applies the whole Security configuration (UsernameToken, Timestamp, Addressing, signature, encryption).
func SecureEnvelope(env string, s Security, tlsID TLSConfig, action, to string) (string, error) {
	e, _ := findEnvelope(env)
	hdr, err := s.buildHeaders(e.mustUnderstand(), time.Now(), action, to)
	if err != nil {
		return "", err
	}
	if env, err = InjectHeader(env, hdr); err != nil {
		return "", err
	}
	if s.Encrypt && s.EncryptFirst {
		if env, err = EncryptEnvelope(env, s); err != nil {
			return "", err
		}
	}
	if s.Sign {
		if env, err = SignEnvelope(env, s, tlsID); err != nil {
			return "", err
		}
	}
	if s.Encrypt && !s.EncryptFirst {
		if env, err = EncryptEnvelope(env, s); err != nil {
			return "", err
		}
	}
	return env, nil
}
