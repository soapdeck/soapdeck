//go:build !windows

package desktop

// DetachConsole is a no-op outside Windows.
func DetachConsole() {}
