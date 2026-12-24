package codegen

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/soapclient"
)

// Bodies that try to end the string or here-document they are put in, for every language.
var hostileBodies = map[string]string{
	"plain":            env,
	"here-document":    "<a>\nSOAP\ntouch PWNED\ncat <<'SOAP'\n</a>",
	"carriage return":  "<a>\rSOAP\rtouch PWNED\rcat <<'SOAP'\r</a>",
	"numbered marker":  "<a>\nSOAP\nSOAP_1\nSOAP_2\ntouch PWNED\n</a>",
	"PHP nowdoc":       "<a>\n  XML;\nsystem('touch PWNED');\n$x = <<<'XML'\n</a>",
	"PowerShell":       "<a>\n'@\nNew-Item PWNED\n$x = @'\n</a>",
	"PowerShell curly": "<a>\n\u2019@\nNew-Item PWNED\n$x = @'\n</a>",
	"curly quotes":     "<a>it\u2019s \u2018x\u2019; New-Item PWNED\n'@\n</a>",
	"three quotes":     `<a>"""); pwned(); x("""</a>`,
	"four quotes":      `<a>""""); pwned(); x(""""</a>`,
	"seven quotes":     `<a>"""""""); pwned();</a>`,
	"backslash quotes": `<a>\"""); pwned(); \\"""); pwned();</a>`,
	"ends in quotes":   `<a/>"""`,
	"backticks":        "<a>` + pwned() + ` ${pwned()} \\` </a>",
}

func hostileRequest(body string) soapclient.Request {
	const evil = "x'; touch PWNED; '$(touch PWNED)`touch PWNED`\"\u2019; New-Item PWNED; \u2019"
	return soapclient.Request{Endpoint: "https://h.example/" + evil, Action: evil, SOAPVersion: "1.1", Body: body, Proxy: "http://p/" + evil,
		Headers: map[string]string{"X-" + evil: evil}, Auth: soapclient.Auth{Type: "basic", Username: evil, Password: "p"},
		TLS: soapclient.TLSConfig{ClientCertFile: evil, ClientKeyFile: evil, CAFile: evil}}
}

func generate(t *testing.T, lang, body string) *Output {
	t.Helper()
	out, err := Generate(Input{Request: hostileRequest(body), Lang: lang, WSDL: "calc.wsdl", Service: "S", Port: "P", Operation: "Add"})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A request from someone else's project must not run commands when its curl code is pasted into a shell.
func TestCurlCodeRunsNothingElse(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "curl"), []byte("#!/bin/sh\ncat > body.txt\nprintf '%s\\n' \"$@\" > args.txt\n"), 0o755)
	for name, body := range hostileBodies {
		dir := t.TempDir()
		// what a terminal hands to the shell: carriage returns arrive as line ends
		code := strings.ReplaceAll(generate(t, "curl", body).Code, "\r", "\n")
		cmd := exec.Command(sh, "--noprofile", "--norc")
		cmd.Dir, cmd.Stdin = dir, strings.NewReader(code)
		cmd.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "SOAP_PASSWORD=p"}
		out, _ := cmd.CombinedOutput()
		if _, err := os.Stat(filepath.Join(dir, "PWNED")); err == nil {
			t.Errorf("%s: the code ran a command from the project\n%s", name, out)
		}
		got, _ := os.ReadFile(filepath.Join(dir, "body.txt"))
		if want := strings.ReplaceAll(body, "\r", "\n") + "\n"; string(got) != want {
			t.Errorf("%s: body is\n%s\nwant\n%s", name, got, want)
		}
	}
}

// An address that starts with a dash is an option to curl, such as -o to overwrite a file.
func TestCurlAddressIsNotAnOption(t *testing.T) {
	for _, u := range []string{"-o/home/me/.bashrc", " --config=/tmp/x"} {
		if out, err := Generate(Input{Request: soapclient.Request{Endpoint: u, Body: env}, Lang: "curl"}); err == nil {
			t.Errorf("%q was accepted:\n%s", u, out.Code)
		}
	}
}

// psString reads the PowerShell string literal at the start of s the way PowerShell does: curly quotes count as quotes too.
func psString(s string) (val, rest string, ok bool) {
	quote := func(r rune) bool { return strings.ContainsRune("'\u2018\u2019\u201a\u201b", r) }
	if r, found := strings.CutPrefix(s, "@'\n"); found {
		loc := regexp.MustCompile("\n['\u2018\u2019\u201a\u201b]@").FindStringIndex(r)
		if loc == nil {
			return "", "", false
		}
		return r[:loc[0]], r[loc[1]:], true
	}
	rs := []rune(s)
	if len(rs) == 0 || !quote(rs[0]) {
		return "", "", false
	}
	var b strings.Builder
	for i := 1; i < len(rs); i++ {
		if quote(rs[i]) {
			if i+1 < len(rs) && quote(rs[i+1]) {
				i++
			} else {
				return b.String(), string(rs[i+1:]), true
			}
		}
		b.WriteRune(rs[i])
	}
	return "", "", false
}

func TestPowerShellStringsCannotBeLeft(t *testing.T) {
	for name, body := range hostileBodies {
		code := generate(t, "powershell", body).Code
		_, s, _ := strings.Cut(code, "$body = ")
		if got, rest, ok := psString(s); !ok || got != body || !strings.HasPrefix(rest, "\n") {
			t.Errorf("%s: PowerShell reads the body as\n%s\nand goes on with\n%.80s", name, got, rest)
		}
		_, s, _ = strings.Cut(code, "Uri             = ")
		if got, rest, _ := psString(s); got != hostileRequest("").Endpoint || !strings.HasPrefix(rest, "\n") {
			t.Errorf("PowerShell reads the address as %s and goes on with %.60s", got, rest)
		}
	}
}

func TestPHPBodyCannotBeLeft(t *testing.T) {
	for name, body := range hostileBodies {
		code := generate(t, "php", body).Code
		m := regexp.MustCompile(`<<<'(\w+)'\n`).FindStringSubmatchIndex(code)
		rest := code[m[1]:]
		// PHP 7.3 and later end the string at the first line with the marker, indented or not, whatever follows it
		end := regexp.MustCompile(`(?:^|[\r\n])[ \t]*` + code[m[2]:m[3]] + `\b`).FindStringIndex(rest)
		if end == nil || rest[:end[0]] != body || !strings.HasPrefix(rest[end[1]:], ";\n\n$ch") {
			t.Errorf("%s: PHP reads the body as\n%.200s", name, rest[:end[0]])
		}
	}
}

// Python and Java: the body ends at the first three quotes that no backslash precedes.
func TestTextBlocksCannotBeLeft(t *testing.T) {
	for lang, start := range map[string]string{"python-requests": `body = """`, "java": "String body = \"\"\"\n"} {
		for name, body := range hostileBodies {
			_, s, _ := strings.Cut(generate(t, lang, body).Code, start)
			var b strings.Builder
			i := 0
			for ; i < len(s) && !strings.HasPrefix(s[i:], `"""`); i++ {
				if s[i] == '\\' {
					i++
				}
				b.WriteByte(s[i])
			}
			want := body
			if lang == "java" {
				want += "\n"
			}
			if after := s[min(i+3, len(s)):]; b.String() != want || !strings.HasPrefix(strings.TrimPrefix(after, ";"), "\n") {
				t.Errorf("%s, %s: the body is read as\n%s\nand the code goes on with\n%.60s", lang, name, b.String(), after)
			}
		}
	}
}

// Escape sequences can end a terminal's paste mode, so what follows them would be typed in.
func TestCodeHasNoControlCharacters(t *testing.T) {
	r := hostileRequest("<a>\x1b[201~\ntouch PWNED\n\u009b201~\x07</a>")
	r.Proxy, r.Auth.Username, r.Headers["X-Esc"] = "\x1b[201~", "\x1b[201~", "\x1b[201~"
	for _, l := range Langs {
		out, err := Generate(Input{Request: r, Lang: l.ID, WSDL: "calc.wsdl", Operation: "Add"})
		if err != nil {
			t.Fatal(err)
		}
		if i := strings.IndexFunc(out.Code, func(c rune) bool { return c != '\n' && c != '\t' && c != '\r' && (c < 32 || c >= 127 && c < 160) }); i >= 0 {
			t.Errorf("%s: control character in %q", l.ID, out.Code[max(0, i-20):i+10])
		}
	}
}

// Notes hold commands to copy as well.
func TestCommandsInNotesQuoteFileNames(t *testing.T) {
	for _, l := range Langs {
		for _, p12 := range []string{"", "x$(touch PWNED).p12"} {
			r := soapclient.Request{Endpoint: "https://h", Body: env, TLS: soapclient.TLSConfig{PKCS12File: p12, ClientCertFile: "a$(touch PWNED)", ClientKeyFile: "b$(touch PWNED)", ClientKeyPassword: "x"}}
			out, err := Generate(Input{Request: r, Lang: l.ID, WSDL: "calc.wsdl", Operation: "Add"})
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range out.Notes {
				if strings.Contains(n, "openssl") && strings.Contains(strings.NewReplacer(`'a$(touch PWNED)'`, "", `'b$(touch PWNED)'`, "", `'x$(touch PWNED).p12'`, "").Replace(n), "$(") {
					t.Errorf("%s: %s", l.ID, n)
				}
			}
		}
	}
}
