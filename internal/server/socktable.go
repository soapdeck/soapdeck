package server

import (
	"encoding/hex"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// socketOwner finds the socket that goes from local to remote in the text of /proc/net/tcp and tcp6, and its user id.
func socketOwner(table, local, remote string) (uid int, ok bool) {
	l, err1 := netip.ParseAddrPort(local)
	r, err2 := netip.ParseAddrPort(remote)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if len(f) < 8 || f[3] == "06" { // closed sockets (TIME_WAIT) are listed as root's
			continue
		}
		if a, ok := procAddr(f[1]); !ok || !sameAddr(a, l) {
			continue
		}
		if a, ok := procAddr(f[2]); !ok || !sameAddr(a, r) {
			continue
		}
		if uid, err := strconv.Atoi(f[7]); err == nil {
			return uid, true
		}
	}
	return 0, false
}

func sameAddr(a, b netip.AddrPort) bool {
	return a.Port() == b.Port() && a.Addr().Unmap() == b.Addr().Unmap().WithZone("")
}

// procAddr reads an address such as 0100007F:4935: groups of four bytes, each in reverse order, and the port.
func procAddr(s string) (netip.AddrPort, bool) {
	h, p, _ := strings.Cut(s, ":")
	b, err := hex.DecodeString(h)
	port, err2 := strconv.ParseUint(p, 16, 16)
	if err != nil || err2 != nil || len(b)%4 != 0 {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(b); i += 4 {
		slices.Reverse(b[i : i+4])
	}
	a, ok := netip.AddrFromSlice(b)
	return netip.AddrPortFrom(a, uint16(port)), ok
}
