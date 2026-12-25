package soapclient

import (
	"strings"
	"testing"
	"time"
)

func TestWSAddressingOverrides(t *testing.T) {
	def, err := Security{Addressing: true}.buildHeaders(` soapenv:mustUnderstand="1"`, time.Now(), "urn:act", "http://ep")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{`<wsa:Action xmlns:wsa="http://www.w3.org/2005/08/addressing">urn:act</wsa:Action>`, `<wsa:To xmlns:wsa="http://www.w3.org/2005/08/addressing">http://ep</wsa:To>`, "<wsa:MessageID", "urn:uuid:", "addressing/anonymous</wsa:Address></wsa:ReplyTo>"} {
		if !strings.Contains(def, w) {
			t.Errorf("default headers lack %s:\n%s", w, def)
		}
	}
	s := Security{Addressing: true, WSAAction: "urn:other", WSAVersion: "2004/08", WSAFrom: "urn:me", WSAReplyTo: "http://reply", WSAFaultTo: "http://faults",
		WSAMessageID: "urn:uuid:fixed", WSARelatesTo: "urn:uuid:prev", WSAMustUnderstand: true}
	h, err := s.buildHeaders(` soapenv:mustUnderstand="1"`, time.Now(), "urn:act", "http://ep")
	if err != nil {
		t.Fatal(err)
	}
	ns := `xmlns:wsa="http://schemas.xmlsoap.org/ws/2004/08/addressing" soapenv:mustUnderstand="1"`
	for _, w := range []string{"<wsa:Action " + ns + ">urn:other</wsa:Action>", "<wsa:MessageID " + ns + ">urn:uuid:fixed<", "<wsa:RelatesTo " + ns + ">urn:uuid:prev<",
		"<wsa:From " + ns + "><wsa:Address>urn:me<", "<wsa:ReplyTo " + ns + "><wsa:Address>http://reply<", "<wsa:FaultTo " + ns + "><wsa:Address>http://faults<"} {
		if !strings.Contains(h, w) {
			t.Errorf("overridden headers lack %s:\n%s", w, h)
		}
	}
	if strings.Contains(h, "2005/08") {
		t.Errorf("mixed namespaces:\n%s", h)
	}
	none, _ := Security{Addressing: true, WSAMessageID: "none"}.buildHeaders(` s:mustUnderstand="1"`, time.Now(), "a", "")
	if strings.Contains(none, "MessageID") {
		t.Errorf("MessageID not left out:\n%s", none)
	}
}
