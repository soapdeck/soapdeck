//go:build !linux && !darwin

package server

// sameAccount is always true here: Windows does not show an account's command lines to other accounts, so nobody else
// can know the address a browser was started with.
func sameAccount(peer, server string) bool { return true }
