package server

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// sameAccount says whether the program at the other end of a loopback connection runs in our account.
func sameAccount(peer, server string) bool {
	_, port, err := net.SplitHostPort(peer)
	if err != nil {
		return false
	}
	out, err := exec.Command("/usr/sbin/lsof", "-nP", "-a", "-u", strconv.Itoa(os.Getuid()), "-iTCP:"+port, "-Fn").Output()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) { // lsof comes with macOS; without it, the link still works only once
		return true
	}
	for _, l := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(l) == "n"+peer+"->"+server {
			return true
		}
	}
	return false
}
