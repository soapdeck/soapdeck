package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/soapdeck/soapdeck/internal/store"
	"github.com/soapdeck/soapdeck/internal/suite"
)

// parseArgs reads the options of a command. Go stops at the first word that is not an option and drops the rest without
// a message, so "-allow-send true -allow-host example.com" lost its host limit. Here a word left over is an error.
func parseArgs(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil || fs.NArg() == 0 {
		return err
	}
	word, i := fs.Arg(0), len(args)-fs.NArg()-1
	if i < 0 {
		return fmt.Errorf("%q is not an option", word)
	}
	if _, err := strconv.ParseBool(word); err == nil && fs.Lookup(strings.TrimLeft(args[i], "-")) != nil { // only on/off options leave their value behind
		return fmt.Errorf("%s takes no separate value: write %s or %s=%s", args[i], args[i], args[i], word)
	}
	return fmt.Errorf("%q does not belong to an option (a value with spaces needs quotes)", word)
}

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
