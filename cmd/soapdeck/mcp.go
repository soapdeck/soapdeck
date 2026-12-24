package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/soapdeck/soapdeck/internal/mcp"
)

// runMCP implements `soapdeck mcp`: a Model Context Protocol server on stdin/stdout for AI agents.
func runMCP(args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	data := fs.String("data", "", "SoapDeck data folder with the UI's projects and history (default: <config dir>/soapdeck; \"none\" to use only -project)")
	allowSend := fs.Bool("allow-send", false, "let the agent send requests and run test suites (default: read only)")
	var projects, hosts multiFlag
	fs.Var(&projects, "project", "also serve this project folder or .soapdeck.json file (repeatable)")
	fs.Var(&hosts, "allow-host", "with -allow-send, only send to this host; wildcards like *.example.com (repeatable)")
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, "usage: soapdeck mcp [flags]\n\nRuns a Model Context Protocol server on stdin/stdout. Add it to an MCP client, for example:\n  claude mcp add soapdeck -- soapdeck mcp\n  claude mcp add soapdeck -- soapdeck mcp -allow-send -allow-host \"*.staging.example.com\"\n\n")
		fs.PrintDefaults()
	}
	if err := parseArgs(fs, args); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	dir := *data
	switch dir {
	case "none":
		dir = ""
	case "":
		base, err := os.UserConfigDir()
		if err != nil {
			base = "."
		}
		dir = filepath.Join(base, "soapdeck")
	}
	if len(hosts) > 0 && !*allowSend {
		fmt.Fprintln(os.Stderr, "error: -allow-host needs -allow-send")
		return 2
	}
	s, err := mcp.New(mcp.Config{DataDir: dir, Projects: projects, AllowSend: *allowSend, AllowHosts: hosts, Version: version})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	defer s.Close()
	warnLostSecrets(s.LostSecrets())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	mode := "read only"
	if *allowSend {
		mode = "sending allowed"
	}
	fmt.Fprintf(os.Stderr, "SoapDeck MCP server (%s, data: %s)\n", mode, map[bool]string{true: dir, false: "none"}[dir != ""])
	if err := s.Serve(ctx, os.Stdin, os.Stdout); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}
