package soapclient

import (
	"encoding/pem"

	"github.com/beevik/etree"
	"github.com/russellhaering/goxmldsig/etreeutils"
)

type pemBlock = pem.Block

func decodePEM(b []byte) (*pem.Block, []byte) { return pem.Decode(b) }

func etreeNSParent(el *etree.Element) (etreeutils.NSContext, error) {
	return etreeutils.NSBuildParentContext(el)
}

func etreeDetach(ctx etreeutils.NSContext, el *etree.Element) (*etree.Element, error) {
	return etreeutils.NSDetatch(ctx, el)
}
