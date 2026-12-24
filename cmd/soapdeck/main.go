package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/soapdeck/soapdeck/internal/desktop"
	"github.com/soapdeck/soapdeck/internal/server"
	"github.com/soapdeck/soapdeck/internal/soapclient"
)

// version is stamped at release time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

func init() { soapclient.UserAgent = "SoapDeck/" + version }

func openBrowser(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	case "darwin":
		cmd = exec.Command("open", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	_ = cmd.Start()
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "-version" || os.Args[1] == "--version") {
		fmt.Printf("soapdeck %s (%s/%s, %s)\n", version, runtime.GOOS, runtime.GOARCH, runtime.Version())
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "load" {
		os.Exit(runLoad(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		os.Exit(runMCP(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "mock" {
		os.Exit(runMock(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "test" {
		os.Exit(runTests(os.Args[2:]))
	}
	addr := flag.String("addr", "127.0.0.1:0", "listen address (loopback only recommended)")
	data := flag.String("data", "", "data directory (default: user config dir/soapdeck)")
	token := flag.String("token", "", "fixed API token (default: random per run); other accounts can see it in the process list, so prefer the SOAPDECK_TOKEN variable")
	uiMode := flag.String("ui", "window", "how to show the UI: window (own app window, exits when closed), browser (a tab in the default browser), none (server only)")
	noOpen := flag.Bool("no-open", false, "same as -ui none")
	flag.Usage = func() {
		fmt.Fprint(os.Stderr, "usage: soapdeck [flags]        start the UI\n       soapdeck test [flags]   run a test suite headlessly (see soapdeck test -h)\n       soapdeck load [flags]   load-test a saved request (see soapdeck load -h)\n       soapdeck mock [flags]   run a project's mock service without the UI (see soapdeck mock -h)\n       soapdeck mcp [flags]    MCP server for AI agents (see soapdeck mcp -h)\n\n")
		flag.PrintDefaults()
	}
	if err := parseArgs(flag.CommandLine, os.Args[1:]); err != nil && !isFile(flag.Arg(0)) { // a file: "Open with" SoapDeck
		fmt.Fprintf(os.Stderr, "error: %v\n\n", err)
		flag.Usage() // lists the commands: the word may be a mistyped one
		os.Exit(2)
	}
	if *noOpen {
		*uiMode = "none"
	}
	switch *uiMode {
	case "window", "browser", "none":
	default:
		fmt.Fprintln(os.Stderr, "error: -ui must be window, browser or none")
		os.Exit(2)
	}

	if *token == "" {
		*token = os.Getenv("SOAPDECK_TOKEN")
	}
	s, err := server.New(*data, *token)
	if err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	url := fmt.Sprintf("http://%s/", ln.Addr())
	fmt.Fprintf(os.Stderr, "SoapDeck running at %s (data: %s)\n", url, s.DataDir)
	srv := &http.Server{Handler: s.Handler()}
	quit := func(why string) {
		fmt.Fprintln(os.Stderr, "SoapDeck: "+why+", shutting down")
		s.Mocks.StopAll()
		_ = srv.Close()
		os.Exit(0)
	}

	openDefault := func() {
		fmt.Fprintf(os.Stderr, "to open it in another browser, use this link: %s\n", s.LinkURL(url))
		go func() { time.Sleep(200 * time.Millisecond); openBrowser(s.LaunchURL(url)) }()
	}
	switch *uiMode {
	case "window":
		if b, ok := desktop.Find(); ok {
			cmd, err := b.Open(s.LaunchURL(url), filepath.Join(s.DataDir, "window-profile"))
			if err != nil {
				fmt.Fprintln(os.Stderr, "could not open the app window:", err, "- opening the default browser instead")
				openDefault()
				break
			}
			fmt.Fprintf(os.Stderr, "opened in a %s app window; closing it stops SoapDeck\n", b.Name)
			desktop.DetachConsole()
			start := time.Now()
			go func() { // the window ending ends the app; a quick return means the browser handed off to another process
				_ = cmd.Wait()
				if time.Since(start) > 10*time.Second {
					quit("window closed")
				}
			}()
			s.WatchIdle(func() { quit("window closed") })
		} else {
			fmt.Fprintln(os.Stderr, "no Chrome, Edge, Chromium or Brave found for an app window (set SOAPDECK_BROWSER to its path): opening the default browser; stop with Ctrl+C")
			openDefault()
		}
	case "browser":
		openDefault()
	case "none":
		fmt.Fprintf(os.Stderr, "open it with this link: %s\n", s.LinkURL(url))
	}
	log.Fatal(srv.Serve(ln))
}
