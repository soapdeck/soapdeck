package main

import (
	"fmt"
	"os"

	"github.com/soapdeck/soapdeck/internal/store"
	"github.com/soapdeck/soapdeck/internal/suite"
)

// loadWorkspace reads the workspace for a command and says so when some of its secrets cannot be decrypted.
func loadWorkspace(path string) (*suite.Workspace, error) {
	ws, err := store.LoadWorkspace(path)
	if err == nil {
		warnLostSecrets(ws.LostSecrets)
	}
	return ws, err
}

func warnLostSecrets(n int) {
	if n > 0 {
		fmt.Fprintf(os.Stderr, "warning: %d of the saved secrets cannot be decrypted right now (is the keyring locked?) and will be sent empty\n", n)
	}
}
