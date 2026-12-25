package codegen

import (
	"bytes"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ---------- quoting ----------

func sq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// psQuotes are the characters PowerShell reads as a single quote.
const psQuotes = "'\u2018\u2019\u201a\u201b"

func psq(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(psQuotes, r) {
			b.WriteRune(r)
		}
		b.WriteRune(r)
	}
	return "'" + b.String() + "'"
}

// marker returns a word that is not in s, to end a here-document that holds s.
func marker(word, s string) string {
	m := word
	for i := 1; strings.Contains(s, m); i++ {
		m = word + "_" + strconv.Itoa(i)
	}
	return m
}

var plainArg = regexp.MustCompile(`^[\w./:@%+=,\\-]+$`)

// noteArg is a file name for a command in a note, quoted when a shell could read it as anything else.
func noteArg(s string) string {
	if plainArg.MatchString(s) {
		return s
	}
	return sq(s)
}

func phpq(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", `\'`) + "'"
}

// jsq is a double-quoted string valid in JavaScript, Java and C#.
func jsq(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

func pyq(s string) string { return strconv.Quote(s) }

func goq(s string) string { return strconv.Quote(s) }

func userWithDomain(p *prep) string {
	if p.domain != "" && !strings.ContainsAny(p.user, `\@`) {
		return p.domain + `\` + p.user
	}
	return p.user
}

// secret expressions per language
func (s secret) sh() string {
	if s.env != "" {
		return `"$` + s.env + `"`
	}
	return sq(s.val)
}
func (s secret) ps() string {
	if s.env != "" {
		return "$env:" + s.env
	}
	return psq(s.val)
}
func (s secret) py() string {
	if s.env != "" {
		return `os.environ["` + s.env + `"]`
	}
	return pyq(s.val)
}
func (s secret) js() string {
	if s.env != "" {
		return "process.env." + s.env
	}
	return jsq(s.val)
}
func (s secret) java() string {
	if s.env != "" {
		return `System.getenv("` + s.env + `")`
	}
	return jsq(s.val)
}
func (s secret) cs() string {
	if s.env != "" {
		return `Environment.GetEnvironmentVariable("` + s.env + `")`
	}
	return jsq(s.val)
}
func (s secret) gos() string {
	if s.env != "" {
		return `os.Getenv("` + s.env + `")`
	}
	return goq(s.val)
}
func (s secret) php() string {
	if s.env != "" {
		return "getenv('" + s.env + "')"
	}
	return phpq(s.val)
}

func (p *prep) usesEnv() bool { return len(p.envs) > 0 }

func (p *prep) contentType() string { return p.headers[0][1] }

// ---------- curl ----------

func (p *prep) curl() string {
	var l lines
	l.add("curl -X POST %s \\", sq(p.url))
	for _, h := range p.headers {
		l.add("  -H %s \\", sq(h[0]+": "+h[1]))
	}
	switch p.authType {
	case "basic":
		l.add("  -u %s%s \\", sq(p.user+":"), p.pass.sh())
	case "digest":
		l.add("  --digest -u %s%s \\", sq(p.user+":"), p.pass.sh())
	case "ntlm":
		l.add("  --ntlm -u %s%s \\", sq(userWithDomain(p)+":"), p.pass.sh())
	case "bearer":
		if p.token.env != "" {
			l.add(`  -H "Authorization: Bearer $%s" \`, p.token.env)
		} else {
			l.add("  -H %s \\", sq("Authorization: Bearer "+p.token.val))
		}
	}
	if p.p12File != "" {
		l.add("  --cert-type P12 --cert %s%s \\", sq(p.p12File+":"), p.p12Pass.sh())
	} else if p.certFile != "" {
		l.add("  --cert %s --key %s \\", sq(p.certFile), sq(p.keyFile))
		if p.keyPass.val != "" {
			l.add("  --pass %s \\", p.keyPass.sh())
		}
	}
	if p.caFile != "" {
		l.add("  --cacert %s \\", sq(p.caFile))
	}
	if p.insecure {
		l.add("  -k \\")
	}
	if p.proxy != "" {
		l.add("  -x %s \\", sq(p.proxy))
	}
	l.add("  --max-time %d \\", p.timeout)
	body := strings.TrimRight(p.body, "\n")
	end := marker("SOAP", body)
	l.add("  --data-binary @- <<'%s'", end)
	l.add("%s", body)
	l.add("%s", end)
	return l.String()
}

// ---------- PowerShell ----------

var psHereEnd = regexp.MustCompile("[" + psQuotes + "]@")

func (p *prep) powershell() string {
	var l lines
	p.noteHeaders("PowerShell does not send them as UTF-8: use another language if the service needs them.")
	l.add("$headers = @{")
	for _, h := range p.headers[1:] {
		l.add("    %s = %s", psq(h[0]), psq(h[1]))
	}
	l.add("}")
	switch p.authType {
	case "basic":
		l.add("$headers['Authorization'] = 'Basic ' + [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes(%s + %s))", psq(p.user+":"), p.pass.ps())
	case "bearer":
		l.add("$headers['Authorization'] = 'Bearer ' + %s", p.token.ps())
	}
	body := strings.TrimRight(p.body, "\n")
	if psHereEnd.MatchString(body) {
		l.add("$body = %s", psq(body))
	} else {
		l.add("$body = @'")
		l.add("%s", body)
		l.add("'@")
	}
	l.add("")
	l.add("$params = @{")
	l.add("    Uri             = %s", psq(p.url))
	l.add("    Method          = 'Post'")
	l.add("    ContentType     = %s", psq(p.contentType()))
	l.add("    Headers         = $headers")
	l.add("    Body            = [Text.Encoding]::UTF8.GetBytes($body)")
	l.add("    TimeoutSec      = %d", p.timeout)
	l.add("    UseBasicParsing = $true")
	l.add("}")
	if p.authType == "digest" || p.authType == "ntlm" {
		l.add("$params.Credential = New-Object System.Management.Automation.PSCredential(%s, (ConvertTo-SecureString %s -AsPlainText -Force))", psq(userWithDomain(p)), p.pass.ps())
	}
	if p.p12File != "" {
		l.add("$params.Certificate = New-Object System.Security.Cryptography.X509Certificates.X509Certificate2(%s, %s)", psq(p.p12File), orEmptyPS(p.p12Pass))
	} else if p.certFile != "" {
		l.add("$params.Certificate = [System.Security.Cryptography.X509Certificates.X509Certificate2]::CreateFromPemFile(%s, %s)  # PowerShell 7", psq(p.certFile), psq(p.keyFile))
		if p.keyPass.val != "" {
			p.note("PowerShell needs the private key without a password, or as a PKCS#12 file.")
		}
	}
	if p.caFile != "" {
		p.note("PowerShell uses the Windows certificate store: import %s into Trusted Root Certification Authorities (or a PowerShell 7 -CustomCertificateValidation script).", p.caFile)
	}
	if p.insecure {
		l.add("$params.SkipCertificateCheck = $true  # PowerShell 7")
	}
	if p.proxy != "" {
		l.add("$params.Proxy = %s", psq(p.proxy))
	}
	l.add("")
	l.add("# SOAP faults come back as HTTP 500: PowerShell 7 can add -SkipHttpErrorCheck to read them")
	l.add("$response = Invoke-WebRequest @params")
	l.add("$response.StatusCode")
	l.add("$response.Content")
	return l.String()
}

func orEmptyPS(s secret) string {
	if s.val == "" {
		return "''"
	}
	return s.ps()
}

// ---------- Python requests ----------

func pyBlock(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	if strings.Contains(s, `"""`) || strings.HasSuffix(s, `"`) {
		s = strings.ReplaceAll(s, `"`, `\"`)
	}
	return `"""` + s + `"""`
}

func (p *prep) pyAuth(imports *[]string) string {
	switch p.authType {
	case "basic":
		*imports = append(*imports, "from requests.auth import HTTPBasicAuth")
		return "HTTPBasicAuth(" + pyq(p.user) + ", " + p.pass.py() + ")"
	case "digest":
		*imports = append(*imports, "from requests.auth import HTTPDigestAuth")
		return "HTTPDigestAuth(" + pyq(p.user) + ", " + p.pass.py() + ")"
	case "ntlm":
		*imports = append(*imports, "from requests_ntlm import HttpNtlmAuth  # pip install requests-ntlm")
		return "HttpNtlmAuth(" + pyq(userWithDomain(p)) + ", " + p.pass.py() + ")"
	}
	return ""
}

func (p *prep) pyTLS() (cert, verify string) {
	if p.p12File != "" {
		p.note("requests cannot read PKCS#12: convert it with  openssl pkcs12 -in %s -out client.pem -nodes  and use cert=\"client.pem\".", noteArg(p.p12File))
		cert = pyq("client.pem")
	} else if p.certFile != "" {
		cert = "(" + pyq(p.certFile) + ", " + pyq(p.keyFile) + ")"
		if p.keyPass.val != "" {
			p.note("requests needs the private key without a password: openssl pkey -in %s -out client-nopass.key", noteArg(p.keyFile))
		}
	}
	if p.insecure {
		verify = "False"
	} else if p.caFile != "" {
		verify = pyq(p.caFile)
	}
	return
}

// asciiOnly says whether a header value is safe with clients that do not send headers as UTF-8, as SoapDeck does.
func asciiOnly(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r > 126 }) < 0
}

func (p *prep) noteHeaders(how string) {
	for _, h := range p.headers {
		if !asciiOnly(h[1]) {
			p.note("The %s header has letters outside ASCII. %s", h[0], how)
		}
	}
}

func pyHeader(v string) string { // requests refuses text it cannot write as Latin-1, and takes bytes as they are
	if asciiOnly(v) {
		return pyq(v)
	}
	return pyq(v) + `.encode("utf-8")`
}

func (p *prep) pyRequests() string {
	imports := []string{"import requests"}
	auth := p.pyAuth(&imports)
	cert, verify := p.pyTLS()
	var l lines
	if p.usesEnv() {
		l.add("import os")
	}
	for _, i := range imports {
		l.add("%s", i)
	}
	l.add("")
	l.add("url = %s", pyq(p.url))
	l.add("headers = {")
	for _, h := range p.headers {
		l.add("    %s: %s,", pyq(h[0]), pyHeader(h[1]))
	}
	if p.authType == "bearer" {
		l.add(`    "Authorization": "Bearer " + %s,`, p.token.py())
	}
	l.add("}")
	l.add("body = %s", pyBlock(p.body))
	l.add("")
	l.add("response = requests.post(")
	l.add("    url,")
	l.add(`    data=body.encode("utf-8"),`)
	l.add("    headers=headers,")
	if auth != "" {
		l.add("    auth=%s,", auth)
	}
	if cert != "" {
		l.add("    cert=%s,", cert)
	}
	if verify != "" {
		l.add("    verify=%s,", verify)
	}
	if p.proxy != "" {
		l.add(`    proxies={"http": %s, "https": %s},`, pyq(p.proxy), pyq(p.proxy))
	}
	l.add("    timeout=%d,", p.timeout)
	l.add(")")
	l.add("print(response.status_code)")
	l.add("print(response.text)")
	return l.String()
}

// ---------- Node.js ----------

func jsTemplate(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "`", "\\`")
	s = strings.ReplaceAll(s, "${", "\\${")
	return "`" + s + "`"
}

func (p *prep) node() string {
	var l lines
	l.add("// Node.js 18 or later; save as request.mjs")
	tlsOpts := []string{}
	if p.p12File != "" {
		tlsOpts = append(tlsOpts, "pfx: readFileSync("+jsq(p.p12File)+")")
		if p.p12Pass.val != "" {
			tlsOpts = append(tlsOpts, "passphrase: "+p.p12Pass.js())
		}
	} else if p.certFile != "" {
		tlsOpts = append(tlsOpts, "cert: readFileSync("+jsq(p.certFile)+")", "key: readFileSync("+jsq(p.keyFile)+")")
		if p.keyPass.val != "" {
			tlsOpts = append(tlsOpts, "passphrase: "+p.keyPass.js())
		}
	}
	if p.caFile != "" {
		tlsOpts = append(tlsOpts, "ca: readFileSync("+jsq(p.caFile)+")")
	}
	if p.insecure {
		tlsOpts = append(tlsOpts, "rejectUnauthorized: false")
	}
	needAgent := len(tlsOpts) > 0 || p.proxy != ""
	if needAgent {
		if p.proxy != "" {
			l.add(`import { ProxyAgent } from "undici"; // npm install undici`)
		} else {
			l.add(`import { Agent } from "undici"; // npm install undici`)
		}
		if strings.Contains(strings.Join(tlsOpts, ","), "readFileSync") {
			l.add(`import { readFileSync } from "node:fs";`)
		}
		l.add("")
		connect := "{ " + strings.Join(tlsOpts, ", ") + " }"
		if p.proxy != "" {
			if len(tlsOpts) > 0 {
				l.add("const dispatcher = new ProxyAgent({ uri: %s, requestTls: %s });", jsq(p.proxy), connect)
			} else {
				l.add("const dispatcher = new ProxyAgent(%s);", jsq(p.proxy))
			}
		} else {
			l.add("const dispatcher = new Agent({ connect: %s });", connect)
		}
	}
	if p.authType == "digest" || p.authType == "ntlm" {
		p.note("fetch has no %s support: use a package such as %s, or another language.", strings.ToUpper(p.authType), map[string]string{"digest": "digest-fetch", "ntlm": "httpntlm"}[p.authType])
	}
	l.add("")
	l.add("const body = %s;", jsTemplate(p.body))
	l.add("")
	l.add("const response = await fetch(%s, {", jsq(p.url))
	l.add(`  method: "POST",`)
	l.add("  headers: {")
	for _, h := range p.headers {
		if v := jsq(h[1]); asciiOnly(h[1]) {
			l.add("    %s: %s,", jsq(h[0]), v)
		} else { // fetch takes one byte per letter
			l.add(`    %s: Buffer.from(%s).toString("latin1"), // sent as UTF-8`, jsq(h[0]), v)
		}
	}
	switch p.authType {
	case "basic":
		l.add(`    "Authorization": "Basic " + Buffer.from(%s + %s).toString("base64"),`, jsq(p.user+":"), p.pass.js())
	case "bearer":
		l.add(`    "Authorization": "Bearer " + %s,`, p.token.js())
	}
	l.add("  },")
	l.add("  body,")
	l.add("  signal: AbortSignal.timeout(%d),", p.timeout*1000)
	if needAgent {
		l.add("  dispatcher,")
	}
	l.add("});")
	l.add("console.log(response.status);")
	l.add("console.log(await response.text());")
	return l.String()
}

// ---------- Java ----------

func javaBlock(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	if strings.Contains(s, `"""`) {
		s = strings.ReplaceAll(s, `"`, `\"`)
	}
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return "\"\"\"\n" + s + "\"\"\""
}

func (p *prep) java() string {
	var l lines
	l.add("// Java 15 or later")
	l.add("import java.io.FileInputStream;")
	l.add("import java.net.*;")
	l.add("import java.net.http.*;")
	l.add("import java.nio.charset.StandardCharsets;")
	l.add("import java.security.KeyStore;")
	l.add("import java.security.cert.CertificateFactory;")
	l.add("import java.time.Duration;")
	l.add("import java.util.Base64;")
	l.add("import javax.net.ssl.*;")
	l.add("")
	l.add("public class SoapRequest {")
	l.add("    public static void main(String[] args) throws Exception {")
	l.add("        String body = %s;", javaBlock(p.body))
	l.add("")
	l.add("        HttpClient.Builder builder = HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(%d));", p.timeout)
	if p.proxy != "" {
		if u, restore, err := parseTemplate(p.proxy); err == nil && u.Hostname() != "" {
			port := u.Port()
			if port == "" {
				port = "8080"
			}
			if v := restore(port); v != port { // a ${variable}: only its name is known, which is not a number
				port = "Integer.parseInt(" + jsq(v) + ")"
			}
			l.add("        builder.proxy(ProxySelector.of(new InetSocketAddress(%s, %s)));", jsq(restore(u.Hostname())), port)
		}
	}
	tlsCtx := p.p12File != "" || p.caFile != ""
	if p.certFile != "" && p.p12File == "" {
		p.note("Java reads client certificates from PKCS#12: openssl pkcs12 -export -in %s -inkey %s -out client.p12", noteArg(p.certFile), noteArg(p.keyFile))
	}
	if p.insecure {
		p.note("The generated Java code checks the server certificate; the connection profile skips that check.")
	}
	if tlsCtx {
		l.add("        KeyManager[] keys = null;")
		l.add("        TrustManager[] trust = null;")
		if p.p12File != "" {
			pw := "\"\""
			if p.p12Pass.val != "" {
				pw = p.p12Pass.java()
			}
			l.add("        char[] p12Password = %s.toCharArray();", pw)
			l.add("        KeyStore ks = KeyStore.getInstance(\"PKCS12\");")
			l.add("        try (var in = new FileInputStream(%s)) { ks.load(in, p12Password); }", jsq(p.p12File))
			l.add("        KeyManagerFactory kmf = KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm());")
			l.add("        kmf.init(ks, p12Password);")
			l.add("        keys = kmf.getKeyManagers();")
		}
		if p.caFile != "" {
			l.add("        KeyStore ts = KeyStore.getInstance(KeyStore.getDefaultType());")
			l.add("        ts.load(null, null);")
			l.add("        try (var in = new FileInputStream(%s)) {", jsq(p.caFile))
			l.add("            int i = 0;")
			l.add("            for (var c : CertificateFactory.getInstance(\"X.509\").generateCertificates(in)) ts.setCertificateEntry(\"ca\" + i++, c);")
			l.add("        }")
			l.add("        TrustManagerFactory tmf = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());")
			l.add("        tmf.init(ts);")
			l.add("        trust = tmf.getTrustManagers();")
		}
		l.add("        SSLContext ssl = SSLContext.getInstance(\"TLS\");")
		l.add("        ssl.init(keys, trust, null);")
		l.add("        builder.sslContext(ssl);")
	}
	if p.authType == "digest" || p.authType == "ntlm" {
		p.note("Java's HttpClient has no %s support: use Apache HttpClient for it.", strings.ToUpper(p.authType))
	}
	p.noteHeaders(`Java's HttpClient sends "?" for them: use Apache HttpClient if the service needs them.`)
	l.add("        HttpClient client = builder.build();")
	l.add("")
	l.add("        HttpRequest request = HttpRequest.newBuilder(URI.create(%s))", jsq(p.url))
	l.add("            .timeout(Duration.ofSeconds(%d))", p.timeout)
	for _, h := range p.headers {
		l.add("            .header(%s, %s)", jsq(h[0]), jsq(h[1]))
	}
	switch p.authType {
	case "basic":
		l.add("            .header(\"Authorization\", \"Basic \" + Base64.getEncoder().encodeToString((%s + %s).getBytes(StandardCharsets.UTF_8)))", jsq(p.user+":"), p.pass.java())
	case "bearer":
		l.add("            .header(\"Authorization\", \"Bearer \" + %s)", p.token.java())
	}
	l.add("            .POST(HttpRequest.BodyPublishers.ofString(body, StandardCharsets.UTF_8))")
	l.add("            .build();")
	l.add("        HttpResponse<String> response = client.send(request, HttpResponse.BodyHandlers.ofString());")
	l.add("        System.out.println(response.statusCode());")
	l.add("        System.out.println(response.body());")
	l.add("    }")
	l.add("}")
	return l.String()
}

// ---------- C# ----------

func csVerbatim(s string) string { return `@"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func (p *prep) csharp() string {
	var l lines
	l.add("// .NET 6 or later (top-level program)")
	l.add("using System.Net;")
	l.add("using System.Net.Http.Headers;")
	l.add("using System.Security.Cryptography.X509Certificates;")
	l.add("using System.Text;")
	l.add("")
	p.noteHeaders("HttpClient refuses them unless you use a SocketsHttpHandler with RequestHeaderEncodingSelector = (_, _) => Encoding.UTF8.")
	l.add("var handler = new HttpClientHandler();")
	if p.authType == "digest" || p.authType == "ntlm" {
		if p.domain != "" {
			l.add("handler.Credentials = new NetworkCredential(%s, %s, %s);", jsq(p.user), p.pass.cs(), jsq(p.domain))
		} else {
			l.add("handler.Credentials = new NetworkCredential(%s, %s);", jsq(p.user), p.pass.cs())
		}
	}
	if p.p12File != "" {
		pw := `""`
		if p.p12Pass.val != "" {
			pw = p.p12Pass.cs()
		}
		l.add("handler.ClientCertificates.Add(new X509Certificate2(%s, %s));", jsq(p.p12File), pw)
	} else if p.certFile != "" {
		if p.keyPass.val != "" {
			l.add("handler.ClientCertificates.Add(X509Certificate2.CreateFromEncryptedPemFile(%s, %s, %s));", jsq(p.certFile), p.keyPass.cs(), jsq(p.keyFile))
		} else {
			l.add("handler.ClientCertificates.Add(X509Certificate2.CreateFromPemFile(%s, %s));", jsq(p.certFile), jsq(p.keyFile))
		}
	}
	if p.insecure {
		l.add("handler.ServerCertificateCustomValidationCallback = HttpClientHandler.DangerousAcceptAnyServerCertificateValidator;")
	} else if p.caFile != "" {
		l.add("var ca = new X509Certificate2(%s);", jsq(p.caFile))
		l.add("handler.ServerCertificateCustomValidationCallback = (_, cert, chain, errors) =>")
		l.add("{")
		l.add("    if (errors == System.Net.Security.SslPolicyErrors.None) return true;")
		l.add("    if (cert == null || chain == null || (errors & ~System.Net.Security.SslPolicyErrors.RemoteCertificateChainErrors) != 0) return false;")
		l.add("    chain.ChainPolicy.TrustMode = X509ChainTrustMode.CustomRootTrust;")
		l.add("    chain.ChainPolicy.CustomTrustStore.Add(ca);")
		l.add("    return chain.Build(cert);")
		l.add("};")
	}
	if p.proxy != "" {
		l.add("handler.Proxy = new WebProxy(%s);", jsq(p.proxy))
		l.add("handler.UseProxy = true;")
	}
	l.add("using var client = new HttpClient(handler) { Timeout = TimeSpan.FromSeconds(%d) };", p.timeout)
	l.add("")
	l.add("var body = %s;", csVerbatim(p.body))
	l.add("using var request = new HttpRequestMessage(HttpMethod.Post, %s);", jsq(p.url))
	for _, h := range p.headers[1:] {
		l.add("request.Headers.TryAddWithoutValidation(%s, %s);", jsq(h[0]), jsq(h[1]))
	}
	switch p.authType {
	case "basic":
		l.add("request.Headers.Authorization = new AuthenticationHeaderValue(\"Basic\", Convert.ToBase64String(Encoding.UTF8.GetBytes(%s + %s)));", jsq(p.user+":"), p.pass.cs())
	case "bearer":
		l.add("request.Headers.Authorization = new AuthenticationHeaderValue(\"Bearer\", %s);", p.token.cs())
	}
	l.add("request.Content = new StringContent(body, Encoding.UTF8);")
	l.add("request.Content.Headers.ContentType = MediaTypeHeaderValue.Parse(%s);", jsq(p.contentType()))
	l.add("")
	l.add("using var response = await client.SendAsync(request);")
	l.add("Console.WriteLine((int)response.StatusCode);")
	l.add("Console.WriteLine(await response.Content.ReadAsStringAsync());")
	return l.String()
}

// ---------- Go ----------

func goRaw(s string) string {
	if strings.Contains(s, "`") {
		return goq(s)
	}
	return "`" + s + "`"
}

func (p *prep) goCode() string {
	imports := map[string]bool{"fmt": true, "io": true, "log": true, "net/http": true, "strings": true, "time": true}
	var b lines
	b.add("\tbody := %s", goRaw(p.body))
	b.add("")
	b.add("\treq, err := http.NewRequest(\"POST\", %s, strings.NewReader(body))", goq(p.url))
	b.add("\tif err != nil {")
	b.add("\t\tlog.Fatal(err)")
	b.add("\t}")
	for _, h := range p.headers {
		b.add("\treq.Header.Set(%s, %s)", goq(h[0]), goq(h[1]))
	}
	switch p.authType {
	case "basic":
		b.add("\treq.SetBasicAuth(%s, %s)", goq(p.user), p.pass.gos())
	case "bearer":
		b.add("\treq.Header.Set(\"Authorization\", \"Bearer \"+%s)", p.token.gos())
	case "digest", "ntlm":
		p.note("Go's net/http has no %s support: use a package such as github.com/Azure/go-ntlmssp (NTLM) or github.com/icholy/digest (Digest).", strings.ToUpper(p.authType))
	}
	b.add("")
	b.add("\ttr := &http.Transport{Proxy: http.ProxyFromEnvironment}")
	if p.proxy != "" {
		imports["net/url"] = true
		b.add("\tproxy, err := url.Parse(%s)", goq(p.proxy))
		b.add("\tif err != nil {")
		b.add("\t\tlog.Fatal(err)")
		b.add("\t}")
		b.add("\ttr.Proxy = http.ProxyURL(proxy)")
	}
	if p.certFile != "" || p.p12File != "" || p.caFile != "" || p.insecure {
		imports["crypto/tls"] = true
		b.add("\ttlsConfig := &tls.Config{}")
		if p.p12File != "" {
			p.note("Go reads PEM: convert the PKCS#12 file with  openssl pkcs12 -in %s -out client.pem -nodes  (certificate and key in one file).", noteArg(p.p12File))
			b.add("\tcert, err := tls.LoadX509KeyPair(\"client.pem\", \"client.pem\")")
		} else if p.certFile != "" {
			b.add("\tcert, err := tls.LoadX509KeyPair(%s, %s)", goq(p.certFile), goq(p.keyFile))
			if p.keyPass.val != "" {
				p.note("Go needs the private key without a password: openssl pkey -in %s -out client-nopass.key", noteArg(p.keyFile))
			}
		}
		if p.certFile != "" || p.p12File != "" {
			b.add("\tif err != nil {")
			b.add("\t\tlog.Fatal(err)")
			b.add("\t}")
			b.add("\ttlsConfig.Certificates = []tls.Certificate{cert}")
		}
		if p.caFile != "" {
			imports["crypto/x509"], imports["os"] = true, true
			b.add("\tcaPEM, err := os.ReadFile(%s)", goq(p.caFile))
			b.add("\tif err != nil {")
			b.add("\t\tlog.Fatal(err)")
			b.add("\t}")
			b.add("\ttlsConfig.RootCAs = x509.NewCertPool()")
			b.add("\ttlsConfig.RootCAs.AppendCertsFromPEM(caPEM)")
		}
		if p.insecure {
			b.add("\ttlsConfig.InsecureSkipVerify = true")
		}
		b.add("\ttr.TLSClientConfig = tlsConfig")
	}
	b.add("\tclient := &http.Client{Transport: tr, Timeout: %d * time.Second}", p.timeout)
	b.add("")
	b.add("\tresp, err := client.Do(req)")
	b.add("\tif err != nil {")
	b.add("\t\tlog.Fatal(err)")
	b.add("\t}")
	b.add("\tdefer resp.Body.Close()")
	b.add("\tout, err := io.ReadAll(resp.Body)")
	b.add("\tif err != nil {")
	b.add("\t\tlog.Fatal(err)")
	b.add("\t}")
	b.add("\tfmt.Println(resp.Status)")
	b.add("\tfmt.Println(string(out))")
	if p.usesEnv() {
		imports["os"] = true
	}
	var names []string
	for k := range imports {
		names = append(names, k)
	}
	sort.Strings(names)
	var l lines
	l.add("package main")
	l.add("")
	l.add("import (")
	for _, n := range names {
		l.add("\t%s", goq(n))
	}
	l.add(")")
	l.add("")
	l.add("func main() {")
	l = append(l, b...)
	l.add("}")
	return l.String()
}

// ---------- PHP ----------

func (p *prep) php() string {
	var l lines
	l.add("<?php")
	body := strings.TrimRight(p.body, "\n")
	end := marker("XML", body)
	l.add("$body = <<<'%s'", end)
	l.add("%s", body)
	l.add("%s;", end)
	l.add("")
	l.add("$ch = curl_init(%s);", phpq(p.url))
	l.add("curl_setopt_array($ch, [")
	l.add("    CURLOPT_POST => true,")
	l.add("    CURLOPT_POSTFIELDS => $body,")
	l.add("    CURLOPT_RETURNTRANSFER => true,")
	l.add("    CURLOPT_TIMEOUT => %d,", p.timeout)
	l.add("    CURLOPT_HTTPHEADER => [")
	for _, h := range p.headers {
		l.add("        %s,", phpq(h[0]+": "+h[1]))
	}
	if p.authType == "bearer" {
		l.add("        'Authorization: Bearer ' . %s,", p.token.php())
	}
	l.add("    ],")
	switch p.authType {
	case "basic", "digest", "ntlm":
		user := p.user
		if p.authType == "ntlm" {
			user = userWithDomain(p)
		}
		l.add("    CURLOPT_HTTPAUTH => %s,", map[string]string{"basic": "CURLAUTH_BASIC", "digest": "CURLAUTH_DIGEST", "ntlm": "CURLAUTH_NTLM"}[p.authType])
		l.add("    CURLOPT_USERPWD => %s . %s,", phpq(user+":"), p.pass.php())
	}
	if p.p12File != "" {
		l.add("    CURLOPT_SSLCERTTYPE => 'P12',")
		l.add("    CURLOPT_SSLCERT => %s,", phpq(p.p12File))
		if p.p12Pass.val != "" {
			l.add("    CURLOPT_SSLCERTPASSWD => %s,", p.p12Pass.php())
		}
	} else if p.certFile != "" {
		l.add("    CURLOPT_SSLCERT => %s,", phpq(p.certFile))
		l.add("    CURLOPT_SSLKEY => %s,", phpq(p.keyFile))
		if p.keyPass.val != "" {
			l.add("    CURLOPT_SSLKEYPASSWD => %s,", p.keyPass.php())
		}
	}
	if p.caFile != "" {
		l.add("    CURLOPT_CAINFO => %s,", phpq(p.caFile))
	}
	if p.insecure {
		l.add("    CURLOPT_SSL_VERIFYPEER => false,")
		l.add("    CURLOPT_SSL_VERIFYHOST => 0,")
	}
	if p.proxy != "" {
		l.add("    CURLOPT_PROXY => %s,", phpq(p.proxy))
	}
	l.add("]);")
	l.add("$response = curl_exec($ch);")
	l.add("if ($response === false) {")
	l.add("    exit(curl_error($ch) . \"\\n\");")
	l.add("}")
	l.add("echo curl_getinfo($ch, CURLINFO_HTTP_CODE), \"\\n\", $response, \"\\n\";")
	return l.String()
}
