//go:build windows

package desktop

import (
	"syscall"
	"unsafe"
)

// DetachConsole closes the console window when this process owns it alone (started by double-click), so only the
// app window is visible. When started from a terminal the console is left alone.
func DetachConsole() {
	k := syscall.NewLazyDLL("kernel32.dll")
	var pids [4]uint32
	n, _, _ := k.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	if n == 1 {
		k.NewProc("FreeConsole").Call()
	}
}
