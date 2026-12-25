package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/soapdeck/soapdeck/internal/mcp"
)

// runMCP implements `soapdeck mcp`: a Model Context Protocol server on stdin/stdout for AI agents.
func runMCP(args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	data := fs.String("data", "", "SoapDeck data folder with the UI's projects and history (default: <config dir>/soapdeck; \"none\" to use only -project)")
	allowSend := fs.Bool("allow-send", false, "let the agent send requests and run test suites (default: read only)")
	var projects, hosts multiFlag
	fs.Var(&projects, "project", "also serve this project folder or .soapdeck.json file (repeatable)")
	fs.Var(&hosts, "allow-host", "only send to this host, and only load WSDLs that the agent asks for from there; wildcards like *.example.com (repeatable)")
	fs.Usage = func() {
		fmt.Fprint(stderr, "usage: soapdeck mcp [flags]\n\nRuns a Model Context Protocol server on stdin/stdout. Add it to an MCP client, for example:\n  claude mcp add soapdeck -- soapdeck mcp\n  claude mcp add soapdeck -- soapdeck mcp -allow-send -allow-host \"*.staging.example.com\"\n\n")
		fs.PrintDefaults()
	}
	if err := parseArgs(fs, args); err != nil {
		fmt.Fprintln(stderr, "error:", err)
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
	s, err := mcp.New(mcp.Config{DataDir: dir, Projects: projects, AllowSend: *allowSend, AllowHosts: hosts, Version: version})
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	defer s.Close()
	warnLostSecrets(s.LostSecrets())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	mode := "read only"
	if *allowSend {
		mode = "sending allowed"
	}
	fmt.Fprintf(stderr, "SoapDeck MCP server (%s, data: %s)\n", mode, map[bool]string{true: dir, false: "none"}[dir != ""])
	if err := s.Serve(ctx, os.Stdin, os.Stdout); err != nil && ctx.Err() == nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}
