// Package desktop opens SoapDeck in its own application window. Instead of linking a webview (which needs CGO
// and per-platform toolchains), it launches the system's Chromium-family browser (Edge, Chrome, Chromium, Brave)
// in "app" mode: no tabs or address bar, its own window and taskbar entry, and a private profile so it never
// touches the user's normal browser. The binary stays a single static executable.
package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Browser is a discovered Chromium-family executable.
type Browser struct {
	Name string
	Path string
}

type candidate struct{ name, path string }

func candidates() []candidate {
	var c []candidate
	switch runtime.GOOS {
	case "windows":
		var roots []string
		for _, e := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
			if v := os.Getenv(e); v != "" {
				roots = append(roots, v)
			}
		}
		for _, r := range roots {
			c = append(c,
				candidate{"Microsoft Edge", filepath.Join(r, `Microsoft\Edge\Application\msedge.exe`)},
				candidate{"Google Chrome", filepath.Join(r, `Google\Chrome\Application\chrome.exe`)},
				candidate{"Brave", filepath.Join(r, `BraveSoftware\Brave-Browser\Application\brave.exe`)},
				candidate{"Chromium", filepath.Join(r, `Chromium\Application\chrome.exe`)},
			)
		}
	case "darwin":
		apps := []candidate{
			{"Microsoft Edge", "Microsoft Edge.app/Contents/MacOS/Microsoft Edge"},
			{"Google Chrome", "Google Chrome.app/Contents/MacOS/Google Chrome"},
			{"Brave", "Brave Browser.app/Contents/MacOS/Brave Browser"},
			{"Chromium", "Chromium.app/Contents/MacOS/Chromium"},
		}
		home, _ := os.UserHomeDir()
		for _, dir := range []string{"/Applications", filepath.Join(home, "Applications")} {
			for _, a := range apps {
				c = append(c, candidate{a.name, filepath.Join(dir, a.path)})
			}
		}
	default:
		for _, n := range []struct{ name, bin string }{
			{"Google Chrome", "google-chrome"}, {"Google Chrome", "google-chrome-stable"},
			{"Chromium", "chromium"}, {"Chromium", "chromium-browser"},
			{"Microsoft Edge", "microsoft-edge"}, {"Microsoft Edge", "microsoft-edge-stable"},
			{"Brave", "brave-browser"}, {"Brave", "brave"},
		} {
			if p, err := exec.LookPath(n.bin); err == nil {
				c = append(c, candidate{n.name, p})
			}
		}
	}
	return c
}

// Find returns the first installed Chromium-family browser. A path in SOAPDECK_BROWSER overrides discovery.
func Find() (Browser, bool) {
	if p := os.Getenv("SOAPDECK_BROWSER"); p != "" {
		if _, err := os.Stat(p); err == nil {
			return Browser{Name: filepath.Base(p), Path: p}, true
		}
	}
	for _, c := range candidates() {
		if st, err := os.Stat(c.path); err == nil && !st.IsDir() {
			return Browser{c.name, c.path}, true
		}
	}
	return Browser{}, false
}

// Args are the command-line arguments that open url as an application window.
func Args(url, profileDir string) []string {
	return []string{
		"--app=" + url,
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-features=Translate,msEdgeSidebar,msEdgeShopping",
		"--disable-sync",
		"--window-size=1360,900",
	}
}

// Open starts the browser as an app window. The returned command's Wait returns when that browser process ends.
func (b Browser) Open(url, profileDir string) (*exec.Cmd, error) {
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		return nil, err
	}
	cmd := exec.Command(b.Path, Args(url, profileDir)...)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", b.Name, err)
	}
	return cmd, nil
}
