package soapclient

import (
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"fmt"

	"github.com/beevik/etree"
)

func qn(prefix, local string) string {
	if prefix == "" {
		return local
	}
	return prefix + ":" + local
}

// addBST appends a BinarySecurityToken carrying cert to the Security header.
func addBST(sec *etree.Element, wsse, wsuP string, cert *x509.Certificate, id string) {
	bst := sec.CreateElement(qn(wsse, "BinarySecurityToken"))
	bst.CreateAttr("EncodingType", b64Enc)
	bst.CreateAttr("ValueType", x509VT)
	bst.CreateAttr(wsuP+":Id", id)
	bst.SetText(base64.StdEncoding.EncodeToString(cert.Raw))
}

// fillSTR fills a wsse:SecurityTokenReference identifying cert (bst | issuerSerial | ski | thumbprint).
func fillSTR(str *etree.Element, wsse string, cert *x509.Certificate, keyRef, bstID string) error {
	switch keyRef {
	case "bst":
		r := str.CreateElement(qn(wsse, "Reference"))
		r.CreateAttr("URI", "#"+bstID)
		r.CreateAttr("ValueType", x509VT)
	case "issuerSerial":
		xd := str.CreateElement("ds:X509Data").CreateElement("ds:X509IssuerSerial")
		xd.CreateElement("ds:X509IssuerName").SetText(cert.Issuer.String())
		xd.CreateElement("ds:X509SerialNumber").SetText(cert.SerialNumber.String())
	case "ski":
		if len(cert.SubjectKeyId) == 0 {
			return fmt.Errorf("certificate has no Subject Key Identifier; choose another key reference")
		}
		k := str.CreateElement(qn(wsse, "KeyIdentifier"))
		k.CreateAttr("EncodingType", b64Enc)
		k.CreateAttr("ValueType", skiVT)
		k.SetText(base64.StdEncoding.EncodeToString(cert.SubjectKeyId))
	case "thumbprint":
		k := str.CreateElement(qn(wsse, "KeyIdentifier"))
		k.CreateAttr("EncodingType", b64Enc)
		k.CreateAttr("ValueType", thumbVT)
		t := sha1.Sum(cert.Raw)
		k.SetText(base64.StdEncoding.EncodeToString(t[:]))
	default:
		return fmt.Errorf("unknown key reference %q", keyRef)
	}
	return nil
}
