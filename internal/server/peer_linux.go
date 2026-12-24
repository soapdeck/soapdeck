package server

import (
	"os"
	"time"
)

// sameAccount says whether the program at the other end of a loopback connection runs in our account (or as root, which
// can do everything anyway). The kernel lists the owner of every socket.
func sameAccount(peer, server string) bool {
	for try := 0; try < 3; try++ {
		var table []byte
		for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
			b, _ := os.ReadFile(f)
			table = append(table, b...)
		}
		if uid, ok := socketOwner(string(table), peer, server); ok {
			return uid == os.Getuid() || uid == 0
		}
		time.Sleep(20 * time.Millisecond) // the list is not read in one go and can miss a socket
	}
	// a Windows browser reaches a server in WSL without a socket on this side
	v, _ := os.ReadFile("/proc/version")
	return wslVersion(string(v))
}
