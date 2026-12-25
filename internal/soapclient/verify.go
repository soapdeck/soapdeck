package soapclient

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"math/big"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/beevik/etree"
	dsig "github.com/russellhaering/goxmldsig"
)

// VerifyConfig controls how response signatures are checked.
type VerifyConfig struct {
	Enabled          bool   `json:"enabled"`
	CertFile         string `json:"certFile,omitempty"` // pinned signer certificate (PEM/DER)
	CertPEM          string `json:"certPem,omitempty"`
	CAFile           string `json:"caFile,omitempty"` // trust anchors for certificates embedded in the message
	CAPEM            string `json:"caPem,omitempty"`
	RequireSignature bool   `json:"requireSignature"` // an unsigned response fails
	RequireBody      bool   `json:"requireBody"`      // the SOAP Body must be covered (anti signature-wrapping)
	CheckTimestamp   bool   `json:"checkTimestamp"`
}

type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | fail
	Detail string `json:"detail,omitempty"`
}

type VerifyResult struct {
	Signed      bool     `json:"signed"`
	Valid       bool     `json:"valid"`
	Signer      string   `json:"signer,omitempty"`
	SignedParts []string `json:"signedParts,omitempty"`
	Checks      []Check  `json:"checks"`
}

func (r *VerifyResult) add(status, name, detail string) {
	r.Checks = append(r.Checks, Check{name, status, detail})
}

const (
	algExcC14n = "http://www.w3.org/2001/10/xml-exc-c14n#"
	algC14n10  = "http://www.w3.org/TR/2001/REC-xml-c14n-20010315"
	algC14n11  = "http://www.w3.org/2006/12/xml-c14n11"
)

func canonicalizerFor(alg, prefixes string) (dsig.Canonicalizer, error) {
	switch alg {
	case algExcC14n:
		return dsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList(prefixes), nil
	case algC14n10:
		return dsig.MakeC14N10RecCanonicalizer(), nil
	case algC14n11:
		return dsig.MakeC14N11Canonicalizer(), nil
	}
	return nil, fmt.Errorf("unsupported canonicalization/transform %q", alg)
}

func c14nWith(c dsig.Canonicalizer, el *etree.Element) ([]byte, error) {
	ctx, err := etreeNSParent(el)
	if err != nil {
		return nil, err
	}
	det, err := etreeDetach(ctx, el)
	if err != nil {
		return nil, err
	}
	return c.Canonicalize(det)
}

func hashFromURI(uri string) (crypto.Hash, bool) {
	switch {
	case strings.HasSuffix(uri, "#sha1"):
		return crypto.SHA1, true
	case strings.HasSuffix(uri, "#sha256"):
		return crypto.SHA256, true
	case strings.HasSuffix(uri, "#sha384"):
		return crypto.SHA384, true
	case strings.HasSuffix(uri, "#sha512"):
		return crypto.SHA512, true
	}
	return 0, false
}

func sigAlg(uri string) (kind string, h crypto.Hash, ok bool) {
	i := strings.LastIndex(uri, "#")
	if i < 0 {
		return
	}
	n := uri[i+1:]
	switch {
	case strings.HasPrefix(n, "rsa-"):
		kind = "rsa"
	case strings.HasPrefix(n, "ecdsa-"):
		kind = "ecdsa"
	default:
		return
	}
	h, ok = hashFromURI("#" + n[strings.Index(n, "-")+1:])
	return
}

// idsOf returns every Id of an element. It may have one of its own beside the one that was added for the signature.
func idsOf(e *etree.Element) []string {
	var out []string
	for _, a := range e.Attr {
		if (a.Key == "Id" || a.Key == "ID" || a.Key == "id") && a.Space != "xmlns" && a.Value != "" && !slices.Contains(out, a.Value) {
			out = append(out, a.Value)
		}
	}
	return out
}

func loadCerts(file, pemData string) ([]*x509.Certificate, error) {
	data := []byte(pemData)
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		data = append(data, b...)
	}
	var out []*x509.Certificate
	rest := data
	for {
		var blk *pemBlock
		blk, rest = decodePEM(rest)
		if blk == nil {
			break
		}
		if blk.Type == "CERTIFICATE" {
			c, err := x509.ParseCertificate(blk.Bytes)
			if err != nil {
				return nil, err
			}
			out = append(out, c)
		}
	}
	if len(out) == 0 { // maybe raw DER
		if c, err := x509.ParseCertificate(bytes.TrimSpace(data)); err == nil {
			out = append(out, c)
		}
	}
	return out, nil
}

// algorithm is the Algorithm attribute of the named child; "" when either is missing.
func algorithm(e *etree.Element, child string) string {
	if c := e.SelectElement(child); c != nil {
		return c.SelectAttrValue("Algorithm", "")
	}
	return ""
}

// Verify checks the WS-Security signature(s) in a SOAP response.
func Verify(body []byte, cfg VerifyConfig) (res *VerifyResult) {
	res = &VerifyResult{}
	defer func() { // the server chooses what to send: nothing it sends may end the program
		if p := recover(); p != nil {
			res.Valid = false
			res.add("fail", "Signature structure", fmt.Sprintf("the signature could not be read: %v", p))
		}
	}()
	doc := etree.NewDocument()
	if err := doc.ReadFromBytes(body); err != nil || doc.Root() == nil {
		res.add("fail", "Response is XML", "the response body could not be parsed")
		return res
	}
	root := doc.Root()
	// Every child named Header or Body counts here, whatever its namespace: a program that reads the response may
	// take any of them for the real one.
	var headers, bodies []*etree.Element
	for _, c := range root.ChildElements() {
		switch c.Tag {
		case "Header":
			headers = append(headers, c)
		case "Body":
			bodies = append(bodies, c)
		}
	}
	var sbody *etree.Element
	if len(bodies) == 1 && bodies[0].NamespaceURI() == root.NamespaceURI() {
		sbody = bodies[0]
	}
	var sigs, stamps []*etree.Element
	for _, header := range headers {
		for _, c := range header.ChildElements() {
			if c.Tag == "Security" && c.NamespaceURI() == nsWSSE {
				for _, s := range c.ChildElements() {
					if s.Tag == "Signature" && s.NamespaceURI() == nsDS {
						sigs = append(sigs, s)
					}
					if s.Tag == "Timestamp" {
						stamps = append(stamps, s)
					}
				}
			}
		}
	}
	if len(sigs) == 0 {
		if cfg.RequireSignature {
			res.add("fail", "Signature present", "the response carries no ds:Signature in a wsse:Security header")
		} else {
			res.add("warn", "Signature present", "the response is not signed")
		}
		res.Valid = !cfg.RequireSignature
		return res
	}
	res.Signed = true

	// index every Id once so duplicates (signature-wrapping attacks) are detected
	ids := map[string][]*etree.Element{}
	var walk func(*etree.Element)
	walk = func(e *etree.Element) {
		for _, id := range idsOf(e) {
			ids[id] = append(ids[id], e)
		}
		for _, c := range e.ChildElements() {
			walk(c)
		}
	}
	walk(root)

	var pinned []*x509.Certificate
	if cfg.CertFile != "" || cfg.CertPEM != "" {
		var err error
		if pinned, err = loadCerts(cfg.CertFile, cfg.CertPEM); err != nil || len(pinned) == 0 {
			res.add("fail", "Pinned certificate", "could not load the configured signer certificate")
			return res
		}
	}
	var roots *x509.CertPool
	if cfg.CAFile != "" || cfg.CAPEM != "" {
		cas, err := loadCerts(cfg.CAFile, cfg.CAPEM)
		if err != nil || len(cas) == 0 {
			res.add("fail", "Trust anchors", "could not load the configured CA certificates")
			return res
		}
		roots = x509.NewCertPool()
		for _, c := range cas {
			roots.AddCert(c)
		}
	}

	signed := map[*etree.Element]bool{}
	allOK := true
	for si, sig := range sigs {
		pfx := ""
		if len(sigs) > 1 {
			pfx = fmt.Sprintf("[sig %d] ", si+1)
		}
		ok := verifyOne(res, pfx, sig, ids, pinned, roots, signed)
		allOK = allOK && ok
	}

	if len(headers) > 1 || len(bodies) > 1 || len(bodies) == 1 && sbody == nil {
		res.add("fail", "SOAP structure", fmt.Sprintf("the envelope must have one Header and one Body of its own namespace, but it has %d and %d: one of them may be forged", len(headers), len(bodies)))
	}
	switch {
	case sbody != nil && signed[sbody]:
		res.add("ok", "SOAP Body is signed", "")
	case cfg.RequireBody:
		res.add("fail", "SOAP Body is signed", "no reference covers the Body element: its content could have been altered or replaced")
	default:
		res.add("warn", "SOAP Body is signed", "the Body is not covered by the signature")
	}
	if cfg.CheckTimestamp {
		checkTimestamps(res, stamps, signed)
	}
	res.Valid = allOK
	for _, c := range res.Checks {
		if c.Status == "fail" {
			res.Valid = false
		}
	}
	return res
}

func verifyOne(res *VerifyResult, pfx string, sig *etree.Element, ids map[string][]*etree.Element, pinned []*x509.Certificate, roots *x509.CertPool, signed map[*etree.Element]bool) bool {
	fail := func(name, d string) bool { res.add("fail", pfx+name, d); return false }
	si := sig.SelectElement("SignedInfo")
	sv := sig.SelectElement("SignatureValue")
	if si == nil || sv == nil {
		return fail("Signature structure", "SignedInfo or SignatureValue missing")
	}
	cm := si.SelectElement("CanonicalizationMethod")
	if cm == nil {
		return fail("Signature structure", "CanonicalizationMethod missing")
	}
	pl := ""
	if ic := cm.SelectElement("InclusiveNamespaces"); ic != nil {
		pl = ic.SelectAttrValue("PrefixList", "")
	}
	canon, err := canonicalizerFor(cm.SelectAttrValue("Algorithm", ""), pl)
	if err != nil {
		return fail("Canonicalization", err.Error())
	}
	kind, sh, okAlg := sigAlg(algorithm(si, "SignatureMethod"))
	if !okAlg {
		return fail("Signature algorithm", "unsupported or missing SignatureMethod")
	}
	if sh == crypto.SHA1 {
		res.add("warn", pfx+"Signature algorithm", "uses SHA-1, which is deprecated")
	}

	ok := true
	refs := si.SelectElements("Reference")
	if len(refs) == 0 {
		return fail("References", "SignedInfo has no Reference")
	}
	for _, r := range refs {
		uri := r.SelectAttrValue("URI", "")
		if !strings.HasPrefix(uri, "#") || len(uri) < 2 {
			ok = fail("Reference "+uri, "only same-document #Id references are supported")
			continue
		}
		id := uri[1:]
		targets := ids[id]
		if len(targets) != 1 {
			ok = fail("Reference "+uri, fmt.Sprintf("%d elements carry this Id (must be exactly 1)", len(targets)))
			continue
		}
		el := targets[0]
		// transforms
		tc := canon
		valid := true
		if trs := r.SelectElement("Transforms"); trs != nil {
			for _, t := range trs.SelectElements("Transform") {
				p := ""
				if ic := t.SelectElement("InclusiveNamespaces"); ic != nil {
					p = ic.SelectAttrValue("PrefixList", "")
				}
				c, err := canonicalizerFor(t.SelectAttrValue("Algorithm", ""), p)
				if err != nil {
					ok, valid = fail("Reference "+uri, err.Error()), false
					break
				}
				tc = c
			}
		} else {
			tc = dsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList("") // WS-Security default
		}
		if !valid {
			continue
		}
		dh, okd := hashFromURI(algorithm(r, "DigestMethod"))
		if !okd {
			ok = fail("Reference "+uri, "unsupported or missing DigestMethod")
			continue
		}
		dv := r.SelectElement("DigestValue")
		if dv == nil {
			ok = fail("Reference "+uri, "DigestValue missing")
			continue
		}
		cb, err := c14nWith(tc, el)
		if err != nil {
			ok = fail("Reference "+uri, err.Error())
			continue
		}
		want, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(dv.Text()))
		if !bytes.Equal(hashBytes(dh, cb), want) {
			ok = fail("Digest of "+el.Tag+" ("+uri+")", "digest mismatch: the signed content was modified")
			continue
		}
		res.add("ok", pfx+"Digest of "+el.Tag+" ("+uri+")", "matches")
		res.SignedParts = append(res.SignedParts, el.Tag)
		signed[el] = true
	}

	// signer certificate
	cert, how, err := resolveCert(sig, ids, pinned)
	if err != nil {
		return fail("Signer certificate", err.Error())
	}
	res.Signer = cert.Subject.String()
	res.add("ok", pfx+"Signer certificate", how+": "+cert.Subject.String())
	now := time.Now()
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		ok = fail("Certificate validity", fmt.Sprintf("valid %s → %s", cert.NotBefore.Format("2006-01-02"), cert.NotAfter.Format("2006-01-02")))
	}
	pinnedHit := false
	for _, p := range pinned {
		if bytes.Equal(p.Raw, cert.Raw) {
			pinnedHit = true
		}
	}
	switch {
	case pinnedHit:
		res.add("ok", pfx+"Certificate trust", "matches the pinned certificate")
	case roots != nil:
		inter := x509.NewCertPool()
		if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
			ok = fail("Certificate trust", "not trusted by the configured CA: "+err.Error())
		} else {
			res.add("ok", pfx+"Certificate trust", "chains to the configured CA")
		}
	case len(pinned) > 0:
		ok = fail("Certificate trust", "the signer certificate differs from the pinned certificate")
	default:
		res.add("warn", pfx+"Certificate trust", "no pinned certificate or CA configured: this proves integrity, not who signed")
	}

	// signature value
	sib, err := c14nWith(canon, si)
	if err != nil {
		return fail("Signature value", err.Error())
	}
	d := hashBytes(sh, sib)
	sigBytes, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(sv.Text()), ""))
	if err != nil {
		return fail("Signature value", "SignatureValue is not valid base64")
	}
	switch pk := cert.PublicKey.(type) {
	case *rsa.PublicKey:
		if kind != "rsa" {
			return fail("Signature value", "algorithm does not match the RSA certificate")
		}
		if err := rsa.VerifyPKCS1v15(pk, sh, d, sigBytes); err != nil {
			return fail("Signature value", "RSA signature does not verify")
		}
	case *ecdsa.PublicKey:
		if kind != "ecdsa" {
			return fail("Signature value", "algorithm does not match the EC certificate")
		}
		n := len(sigBytes) / 2
		if len(sigBytes)%2 != 0 || !ecdsa.Verify(pk, d, new(big.Int).SetBytes(sigBytes[:n]), new(big.Int).SetBytes(sigBytes[n:])) {
			return fail("Signature value", "ECDSA signature does not verify")
		}
	default:
		return fail("Signature value", fmt.Sprintf("unsupported key type %T", cert.PublicKey))
	}
	res.add("ok", pfx+"Signature value", "valid")
	return ok
}

// resolveCert finds the signer certificate from KeyInfo, falling back to pinned certificates for key identifiers.
func resolveCert(sig *etree.Element, ids map[string][]*etree.Element, pinned []*x509.Certificate) (*x509.Certificate, string, error) {
	ki := sig.SelectElement("KeyInfo")
	if ki == nil {
		if len(pinned) == 1 {
			return pinned[0], "no KeyInfo; using the pinned certificate", nil
		}
		return nil, "", fmt.Errorf("no KeyInfo in the signature and no single pinned certificate configured")
	}
	if x := ki.FindElement(".//X509Certificate"); x != nil {
		c, err := parseB64Cert(x.Text())
		return c, "embedded X509Certificate", err
	}
	if str := ki.SelectElement("SecurityTokenReference"); str != nil {
		if ref := str.SelectElement("Reference"); ref != nil {
			uri := strings.TrimPrefix(ref.SelectAttrValue("URI", ""), "#")
			if t := ids[uri]; len(t) == 1 {
				c, err := parseB64Cert(t[0].Text())
				return c, "BinarySecurityToken", err
			}
			return nil, "", fmt.Errorf("BinarySecurityToken %q not found", uri)
		}
		if kid := str.SelectElement("KeyIdentifier"); kid != nil {
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(kid.Text()))
			for _, p := range pinned {
				if strings.HasSuffix(kid.SelectAttrValue("ValueType", ""), "ThumbprintSHA1") {
					t := sha1.Sum(p.Raw)
					if bytes.Equal(t[:], raw) {
						return p, "thumbprint matched the pinned certificate", nil
					}
				} else if bytes.Equal(p.SubjectKeyId, raw) {
					return p, "key identifier matched the pinned certificate", nil
				}
			}
			return nil, "", fmt.Errorf("signature references a certificate by identifier; configure the signer certificate to verify it")
		}
		if is := str.FindElement(".//X509IssuerSerial"); is != nil {
			sn := ""
			if e := is.SelectElement("X509SerialNumber"); e != nil {
				sn = strings.TrimSpace(e.Text())
			}
			for _, p := range pinned {
				if p.SerialNumber.String() == sn {
					return p, "issuer/serial matched the pinned certificate", nil
				}
			}
			return nil, "", fmt.Errorf("signature references a certificate by issuer/serial; configure the signer certificate to verify it")
		}
	}
	return nil, "", fmt.Errorf("unsupported KeyInfo structure")
}

func parseB64Cert(s string) (*x509.Certificate, error) {
	der, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
	if err != nil {
		return nil, fmt.Errorf("certificate is not valid base64")
	}
	return x509.ParseCertificate(der)
}

// maxAge is how old a response without an Expires time may be, and how far a server's clock may be ahead.
const maxAge = 5 * time.Minute

// checkTimestamps passes only when every Timestamp is fresh: one of several may be old and replayed.
func checkTimestamps(res *VerifyResult, stamps []*etree.Element, signed map[*etree.Element]bool) {
	if len(stamps) == 0 {
		res.add("warn", "Timestamp", "no wsu:Timestamp in the response")
		return
	}
	allSigned := true
	for _, ts := range stamps {
		if problem := timestampProblem(ts, time.Now()); problem != "" {
			res.add("fail", "Timestamp", problem)
			return
		}
		allSigned = allSigned && signed[ts]
	}
	res.add("ok", "Timestamp", "fresh")
	if !allSigned {
		res.add("warn", "Timestamp is signed", "the Timestamp is not covered by the signature, so it can be replayed")
	}
}

// timestampProblem says why a wsu:Timestamp is not fresh; "" when it is.
func timestampProblem(ts *etree.Element, now time.Time) string {
	times := map[string]time.Time{}
	for _, tag := range []string{"Created", "Expires"} {
		es := ts.SelectElements(tag)
		if len(es) > 1 {
			return "more than one " + tag
		}
		if len(es) == 0 {
			continue
		}
		s := strings.TrimSpace(es[0].Text())
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			t, err = time.Parse("2006-01-02T15:04:05.999999999", s) // no time zone: WS-Security says UTC
		}
		if err != nil {
			return fmt.Sprintf("%s is not a date and time: %.40q", tag, s)
		}
		times[tag] = t
	}
	created, hasCreated := times["Created"]
	expires, hasExpires := times["Expires"]
	switch {
	case !hasCreated && !hasExpires:
		return "it has no Created and no Expires"
	case hasCreated && created.After(now.Add(maxAge)):
		return "Created is in the future (" + created.Format(time.RFC3339) + ")"
	case hasExpires && expires.Before(now):
		return "expired at " + expires.Format(time.RFC3339)
	case !hasExpires && created.Before(now.Add(-maxAge)):
		return "created at " + created.Format(time.RFC3339) + ", with no Expires: too old to be a fresh response"
	}
	return ""
}
