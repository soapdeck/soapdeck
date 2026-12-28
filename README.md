<p align="center"><img src="assets/soapdeck-logo.svg" alt="SoapDeck - Modern SOAP API development" width="420"></p>

# SoapDeck

SoapDeck is a desktop SOAP client for Windows, macOS and Linux. Open a WSDL to get an editable request, or paste an existing SOAP envelope. You can run a mock service locally while you wait for access to the real one.

## Start here

Download the archive for your system from [Releases](https://github.com/soapdeck/soapdeck/releases), unpack it and launch `soapdeck` (`soapdeck.exe` on Windows). On Debian or Ubuntu you can install the `.deb` instead (`sudo apt install ./soapdeck-*-linux-amd64.deb`), and on Fedora or RHEL the `.rpm` (`sudo dnf install ./soapdeck-*-linux-amd64.rpm`); both add a menu entry. With Go installed, `go install github.com/soapdeck/soapdeck/cmd/soapdeck@latest` works too. SoapDeck opens its own window, or a browser tab if it can't find a supported Chromium browser. No Java installation is required.

| I have… | Where to start |
|---|---|
| No service yet | [Try the calculator example](docs/user-guide.md#try-soapdeck-offline). The example files come with the release. |
| A WSDL, SOAP envelope or curl command | [Open your first request](docs/user-guide.md#open-your-first-request) |
| A SoapUI project | [Import the project](#project-files-git-and-soapui-import) and [port Groovy scripts](docs/scripting.md#moving-from-soapui-groovy) |
| A request that works | [Turn it into a test](docs/user-guide.md#check-soap-replies) or [generate client code](docs/user-guide.md#generate-a-client-example) |
| A check that needs logic | [Script it in JavaScript](docs/scripting.md) |
| A request that fails | [Troubleshoot the result](docs/user-guide.md#when-a-request-fails) |

**Building from source?** Run `go build -o soapdeck ./cmd/soapdeck` on macOS or Linux, or `go build -o soapdeck.exe ./cmd/soapdeck` on Windows. [Build and release details](#building-and-releasing).

<details>
<summary>Supported protocols, formats and security options</summary>

- WSDL 1.1 and 2.0 from URL, file path, uploaded file(s) / folder (drag and drop works; stored in the data dir so relative imports keep working) or pasted XML, in UTF-8, UTF-16, ISO-8859-1, windows-1252 and other encodings; `wsdl:import`/`include`, `xsd:import/include`, SOAP 1.1 + 1.2 bindings, document/rpc, SOAP headers. For WSDL 2.0: interfaces (with `extends`), `wsoap:version`/`wsoap:action`, `wsam:Action`, `#any`/`#none` messages, in-only/in-out/robust-in-only/in-opt-out patterns. HTTP bindings and service-initiated patterns are skipped with a warning
- Sample request generation from XSD (sequence/choice/all, extension, groups, enums, attributes, recursion guard)
- Send with SOAPAction / SOAP 1.2 action param, custom headers, Basic, Bearer, Digest and NTLMv2 auth, WS-Security UsernameToken (text/digest, nonce, created), Timestamp, WS-Addressing (1.0 or 2004/08, with From/ReplyTo/FaultTo/RelatesTo/MessageID overrides and mustUnderstand under **Advanced WS-Addressing**), and X.509 XML signatures (exclusive c14n; RSA or ECDSA; SHA-1/256/512; Body, Timestamp and Addressing headers; key reference as BinarySecurityToken, issuer+serial, SKI or thumbprint; PKCS#12 or PEM, or reuse the mTLS identity)
- Mutual TLS (PEM or PKCS#12), custom CAs, SNI override, min TLS version, proxy, timeouts; server certificate/TLS details shown per response
- Connection profiles, environments with `${var}` substitution (+ `${=uuid}`, `${=now}`), saved requests, assertions, persistent request history, copy as curl
- Mock services: per-port mock endpoints generated from the WSDL, multiple responses per operation (match on text/regex/element, round-robin, faults, delays), the WSDL at `?wsdl`, `${req.Name}` echo, optional HTTPS with self-signed or supplied cert and mTLS enforcement, live edits, request log. A project can have several mock services, also on one port with a path each. `soapdeck mock -project P [-mock NAME] [-bind 0.0.0.0] [-port N]` runs them without the UI, for CI
- Descriptions for projects, requests, mock services, test suites, cases and steps, to say what they are for
- Response signature verification: digests, signature value, signer trust (pinned certificate or CA), Body coverage and duplicate-Id (wrapping) checks, timestamp freshness; shown in a Signature tab and as a `sigValid` assertion. Mocks can sign their replies
- WS-Security encryption (XML Encryption: random AES key wrapped with the recipient RSA certificate; AES-CBC and AES-GCM; RSA-OAEP SHA-1/256/512 and legacy RSA-1.5; Body and UsernameToken; sign-then-encrypt or encrypt-then-sign) and response decryption, interoperability-checked against OpenSSL. Mocks can decrypt requests and encrypt replies
- MTOM/XOP and SOAP with Attachments: send (`${attachment:name}` placeholders, optional auto-optimization of large base64), receive (attachment list, download, preview), mocks that accept and return attachments. XOP packaging happens after signing/encryption so signatures cover the inline form
- Loopback-only server with per-run token and Host-header check (anti DNS-rebinding)


</details>

## Workspaces
Use the selector above the project tree to switch workspaces. The grid button beside it opens workspace management. To move a project, open its menu and choose **Move to another workspace**. Environments can belong to a workspace or be shared. All workspaces in the same data directory share code templates.

## Code generation
Open a request and click **Code**. Choose curl, PowerShell, Python (requests or zeep), Node.js, Java, C#, Go or PHP. You can copy the result or save it to a file without sending a request.

Use **Manage templates** to add another language or adapt the output for your own client library. SoapDeck stores custom templates in `soapdeck.db`. See the [user guide](docs/user-guide.md) for screenshots, a template example and API instructions.

## Service diagnostics

Open **Settings → HTTP monitor** to forward a local client's SOAP POSTs to a fixed endpoint and record exchanges in History. WSDL 1.1 projects also offer a **WS-I compliance report** with selected Basic Profile checks. For Kerberos, choose **Auth → Kerberos / SPNEGO** and configure `KRB5_CONFIG`. The **WS-Security** tab supports one synchronous WS-ReliableMessaging 1.1 sequence per send. See the [guide](docs/user-guide.md) for setup and limits.

## Test suites

Each project can hold test suites: ordered cases made of steps that reuse your saved requests.

- **Steps:** request, delay, set variables, conditional goto and run another case in the suite. Request steps can extract values (XPath, regex, header, HTTP status) into variables for later steps, and carry extra assertions on top of the request's own.
- **XML checks:** XQuery match compares a query result with expected text. WS-Addressing response checks the action and correlates replies with the sent MessageID.
- **Assertions:** HTTP status (one code or a list like `200,202`), status is not, valid SOAP response, fault / no fault, contains, regex, element, signature valid, max time, `xpath` (`//path`, `//path = value`, or a condition such as `count(//item) > 2`), and **schema compliance**: the response is checked against the WSDL's XML Schema, with messages such as `/AddResponse: unexpected element mode (expected result)` or `"one" is not a valid xs:int`.
- **Duplicate** a request, suite or case with its copy icon.
- **Data-driven:** paste CSV into a case and it runs once per row, with the columns as variables.
- **Options:** cases can continue after a failed step or stop. Variables resolve in this order: environment, suite, `-var` override, data row.
- **CI:** `soapdeck test -project P -suite S [-env E] [-case C] [-var k=v] [-junit report.xml] [-json out.json]`. Exit code 0 means pass, 1 means failures or errors, 2 means a usage error, including an environment that does not exist and a suite without any step to run. Project folders do not include environments, so use `-var` with them. `-workspace` points at a workspace.json (default: the user config dir).

## Project files (git) and SoapUI import
A project can live in a folder you commit to git. Click the folder icon on a project, then **Save to folder**. SoapDeck writes:
- `soapdeck.json`: the project, its connection profiles, test suites and mock setup, pretty-printed with sorted keys so diffs stay small
- `requests/<name>.xml`: one file per request body
- `wsdl/`: copies of local WSDL and XSD files (a WSDL loaded from a URL stays a URL)

After that, every change is written to the folder. If the folder changes outside SoapDeck (for example after a `git pull`, also when only a WSDL or XSD in `wsdl/` changed), the project shows a **changed** badge and SoapDeck stops writing to it until you click **Reload from folder**. SoapDeck removes only files it wrote itself, so notes, scripts and other files you keep in the folder stay. If the project file cannot be read, for example in the middle of a git merge, SoapDeck writes nothing. If the changed project sends requests to a server they did not go to before, SoapDeck shows you the server first, because your saved passwords and variables would go there.

**Secrets are left out**: passwords, bearer tokens, PKCS#12 passwords and private keys stay in your local SoapDeck. So do headers, suite variables and **Set** steps with names such as `X-Api-Key` or `password`, passwords and keys in addresses, and the password of a UsernameToken typed into a message. `soapdeck.json` lists where secrets were left out, so a teammate knows what to fill in; better still, use `${variables}` from an environment. Reloading keeps your local secrets.

Scripts, data tables and the service's own fields in a message (such as `<pin>`) are written as they are, because the project wouldn't work without them. SoapDeck warns you when a table, a message or a description seems to hold a password.

**Download project file** saves everything as one `.soapdeck.json` file, to send to someone or attach to a ticket.

**Import project** (in the Add WSDL dialog, or on the welcome screen) takes a project folder, a `.soapdeck.json` file, or a **SoapUI project** (`*-soapui-project.xml`). From a SoapUI project it imports:
- each WSDL, using SoapUI's cached copy when present, so no network is needed
- requests with headers, encoding, timeout, Basic, NTLM or Kerberos auth, WS-Security UsernameToken (text or digest) and timestamp, WS-Addressing settings, and the logins set per endpoint
- test suites with request, delay, properties, conditional goto, same-suite calls and property-transfer steps (a transfer from a response becomes an extraction, any other a **Set** step)
- Groovy script steps, script assertions and setup/teardown scripts, kept as comments in disabled JavaScript steps so you can port them ([scripting guide](docs/scripting.md#moving-from-soapui-groovy))
- these assertions: valid and invalid status codes, contains / not contains, XPath and XQuery match, WS-Addressing response, SOAP response, SOAP fault / not SOAP fault, schema compliance, response SLA
- mock services (responses, status, headers, sequence, XPath and query-match dispatch). One that answers for more than one binding becomes a mock service per binding
- Mock Response test steps, as mock services too, with the responses of the steps at one address in turn. The step itself becomes a **Wait for callback** step that is off: have the service call `${callbackUrl}`, then turn it on
- descriptions of the project, requests, mock services, suites, cases and steps
- project properties, as an environment named "SoapUI: <project>"

`${#Project#name}`, the other property scopes and `${Properties step#name}` become `${name}`. When two properties have the same name, the inner one gets its place in front, such as `${case_name}`, and the import warnings say so. `${Step#Response#//path}` becomes an extraction on that step, which fails the step when nothing matches. `${=java.util.UUID.randomUUID()}` and the usual expressions for the current time become `${=uuid}`, `${=now}` and `${=date}`; other Groovy expressions stay as text. `${#Global#name}`, `${#Env#name}` and `${#System#name}` read values from outside the project file, so the import warnings list the variables to add. Check the warnings for everything else that was not imported, such as load tests. Translate Groovy mock dispatch scripts to JavaScript on the Mock tab.

**Projects from other people:** if the WSDL address of an imported project contains `${variables}`, SoapDeck does not load it until you click **Reload WSDL**, see the address and agree, because loading sends the values there. Until then, test suites, load tests, `soapdeck mock` and the MCP server do not load it for that project either. Symbolic links inside a project folder are refused, also for WSDL and schema files, and request bodies and scripts are read only from `requests/*.xml` and `scripts/*.js`. See the [user guide](docs/user-guide.md) for what to check before you send.

To check the importer against your own SoapUI projects without committing them, point `SOAPDECK_SOAPUI_DIR` at their folder and run `go test ./internal/soapui -run TestRealProjects -v`.

The command line runs straight from a project folder:
```
soapdeck test -project ./billing-soapdeck -var host=https://staging.example.com -junit report.xml
```

## MCP server (for AI agents)
`soapdeck mcp` is a [Model Context Protocol](https://modelcontextprotocol.io) server on stdin/stdout. It lets an agent such as Claude Code use saved projects. SoapDeck handles the configured credentials. An agent can read message bodies and history, so check those for sensitive data before connecting a project.
```
claude mcp add soapdeck -- soapdeck mcp
claude mcp add soapdeck -- soapdeck mcp -allow-send -allow-host "*.staging.example.com"
```
- **Read-only by default:** `list_projects`, `list_operations`, `describe_operation` (with a sample envelope to fill in), `list_requests`, `get_request`, `load_wsdl`, `search_history`, `get_history_entry`, `list_codegen_languages`, `generate_code`.
- **With `-allow-send`:** also `send_request`, `send_raw` and `run_suite`. Without `-allow-host`, requests with a saved login or variables only go to hosts that your projects already use. Sends are recorded in the history, marked "via MCP".
- It reads the same database as the UI, fresh on every call, so projects you edit in the UI show up at once. `-project <folder>` adds a project folder or `.soapdeck.json` file; `-data none` uses only those.
- **`-allow-host`** (repeatable, wildcards allowed) limits where all requests may go, and what `load_wsdl` may fetch, including its imports. Redirects can't get around it. It works on a read-only server too.
- **What the agent never sees:** passwords, tokens and private keys, environment variable *values* (only their names), and inline UsernameToken passwords in envelopes. It passes `vars` to fill `${placeholders}`. When a stored value comes back in a response, an error or the history, the agent sees `${name}` or `(hidden)` in its place.
- **What stays readable:** values under four characters, true/false, numbers of up to five digits (unless the variable is named like a password or PIN), and web addresses without a login or query. Older history can also hold values you have changed or deleted since. SoapDeck hides those only in elements and headers named like a password, token or key.

## Load tests

Open a saved request and click **⚡ Load**, or run `soapdeck load` in CI.

- **Load shape:** virtual users (up to 1000), duration or total request count, ramp-up, a total req/s limit, think time, and per-request timeout.
- **Realistic traffic:** all users share keep-alive connections. Every request is built fresh, so `${=uuid}`, `${_user}` and `${_iteration}` differ per call, and signing/encryption run each time.
- **Errors:** transport failures, HTTP 4xx/5xx, SOAP Faults, and (optionally) failed assertions.
- **Results:** live per-second charts, then min/avg/p50/p90/p95/p99/max, throughput, status codes and the most common errors.
- **CI:** `soapdeck load -project P -request R -users 50 -duration 60 -max-error-pct 1 -max-p95 800 [-json out.json]`. Exit code 1 when a threshold is exceeded.
- **Use responsibly:** only load-test systems you are allowed to stress.

## Raw requests (no WSDL)

Click **+ Raw request** to send a SOAP call without a WSDL: enter the endpoint, SOAP version and action, and edit the envelope. You can also paste a `curl` command (or just an envelope) to fill the fields, including headers, SOAPAction, Basic/Bearer auth and the body. Raw requests live in a "Raw requests" project (or in any project) and support everything else: WS-Security, MTOM, assertions, test suites, load tests and connection profiles. Mock services need a WSDL.

## Encrypted PEM private keys

Wherever a PEM private key is used (mTLS client identity, WS-Security signing, response decryption, the mock's HTTPS certificate, mock signing and decryption) there is a password field next to it. Supported: PKCS#8 `ENCRYPTED PRIVATE KEY` (PBES2 with PBKDF2 or scrypt, AES-128/192/256-CBC or 3DES; PBKDF2 PRF SHA-1/224/256/384/512) and the traditional OpenSSL format (`Proc-Type: 4,ENCRYPTED`, AES/3DES/DES-CBC) for RSA and EC keys, also when the certificate and key share one file. Not supported: the old PKCS#8 PBES1 schemes (convert with `openssl pkcs8 -topk8 -v2 aes-256-cbc`). Passwords are stored in the workspace file like the existing PKCS#12 passwords, so keep that file private or use `${vars}` for them.

## Desktop window

Running `soapdeck` opens the UI in its own application window (no tabs or address bar, own taskbar entry) and exits when that window is closed. It uses the system's Chrome, Edge, Chromium or Brave in app mode with a private profile (`<data dir>/window-profile`), so your normal browser is untouched and the binary stays a single static, CGO-free executable for every platform. No embedded webview is linked in.

- `-ui window` (default), `-ui browser` (a tab in your default browser, keeps running), `-ui none` (server only; `-no-open` is the same).
- If no Chromium-family browser is found, it opens the default browser and keeps running until Ctrl+C. Set `SOAPDECK_BROWSER` to a browser executable to choose one.
- The address works only in the window that SoapDeck opened, because other people who use the computer can reach it too. To use another browser, start with `-ui browser` or `-ui none` and open the link that ends in `#key=…` from the terminal. It works until SoapDeck stops, so don't share it.
- You can open SoapDeck in more than one window. Changes from both are kept: when two windows change the same request or suite at the same time, SoapDeck keeps both versions.
- On Windows the console window is closed when started by double-click; from a terminal it stays attached. The `test` and `load` subcommands never open a window.

### Where the certificate is configured

A **connection profile** (**Settings → Connections and certificates**) holds the client certificate, trusted CAs, host-name option and proxy. Assign one to a **project** in *Edit project → Connection profile* (it is used to load the WSDL and for all its requests; projects show a 🔒 badge). A single request can override it with the connection selector next to its URL (a different profile, or none).

### Troubleshooting TLS / mTLS

Open **Settings → Connections and certificates**, enter the service URL under **Test against** and press **Test connection**. SoapDeck shows the certificate chain the server sent, whether it is trusted, whether it asks for a client certificate, and what to change. “certificate signed by unknown authority” means the service uses a CA this computer does not know: press **Trust …** (check the SHA-256 fingerprint if you can) or add the CA file. Certificates and keys are chosen with file pickers; `.p12/.pfx` files are copied into SoapDeck’s data folder, PEM contents are stored in the profile. A failed request in the response pane also offers **Diagnose connection…**.

## Themes

The header shows the active **Environment** with a **Variables** button beside it. The **Settings** menu next to it holds app settings, connections and certificates, the HTTP monitor and the theme. Pick a colour theme there: Auto (follows the OS), Dark, Light, Midnight, Nord or Solarized Light. The choice is remembered, and the request/response XML highlighting, charts and scrollbars all follow it. Responses are shown in a read-only viewer with line numbers, collapsible elements (click the ▾ in the gutter, Alt-click to fold nested elements too, or use Fold all / Unfold) plus Pretty, Wrap and Copy buttons.

## Building and releasing

```
go build -o soapdeck ./cmd/soapdeck            # local build (needs only Go)
scripts/release.sh v1.0.0                      # dist/: tar.gz/zip per platform, Linux .deb/.rpm, SHA256SUMS
soapdeck version
```

`scripts/release.sh` cross-compiles (CGO off, `-trimpath`, stripped, version stamped) for linux amd64/arm64/riscv64, macOS amd64/arm64 and Windows amd64/arm64, and packs each binary with the README and example WSDLs. For versions like `v1.2.3` it also builds `.deb` and `.rpm` packages for each Linux architecture from `packaging/nfpm.yaml`, using [nfpm](https://nfpm.goreleaser.com) (fetched by `go run` on first use, so that step needs network access). The packages install `/usr/bin/soapdeck` plus a desktop menu entry and icon. The GitHub Actions workflow (`.github/workflows/release.yml`) runs gofmt, vet and tests on Linux, Windows and macOS for every push/PR, and on a `v*` tag builds the archives and publishes a GitHub release. Binaries are unsigned: macOS may need `xattr -d com.apple.quarantine soapdeck`, and Windows SmartScreen may warn.

## Local database and history
SoapDeck stores workspaces, code templates and request history in `soapdeck.db` in the data directory (`-data`, default: your config dir / `soapdeck`). Keep the data directory and any linked project folders when backing up. See [Secrets](#secrets) before moving to another account or computer.
- **Saved requests** have one row each, so editing one request does not rewrite the others. An older `workspace.json` is imported automatically on first start and kept as `workspace.json.migrated`.
- **History** records every send with the request body, the response and the status, so you can look at previous requests after a restart. Open it with the History button on a request (that request only) or in the sidebar (everything). From an entry you can view the stored response, restore the request body into the saved request, or save it as a new request. Search covers names, URLs, actions, errors and response text.
- `Authorization`, `Proxy-Authorization`, `Cookie` and `Set-Cookie` headers are never stored. Bodies are cut at 2 MB each, and the history keeps the newest 5000 entries (256 MB at most).
- `soapdeck test` and `soapdeck load` read the same database when the `-workspace` file does not exist.

## Secrets
Passwords, bearer tokens, PKCS#12 and key passwords, inline private keys, environment variable values, and headers or suite variables with names like Authorization, X-API-Key or password are stored **encrypted** in the database (AES-256-GCM). The key is kept by the operating system:

| System | Where the key lives |
|---|---|
| Windows | DPAPI, tied to your user account (`secret.key.dpapi` next to the database is useless to other accounts and on other machines) |
| macOS | your login Keychain |
| Linux | your desktop keyring (Secret Service: GNOME Keyring, KWallet) through `secret-tool`, when installed |
| otherwise | `secret.key` next to the database (mode 0600): protects copies of the database, not against someone who can read your files |

Settings shows which one is in use. When the key cannot be read (the keyring is locked, or the database was copied from another machine or user account), SoapDeck opens normally, says how many secrets it cannot decrypt, and treats them as empty. It keeps the encrypted values until you enter them again or choose **Forget them** in Settings, so they are back once you unlock the keyring and restart SoapDeck. Addresses, messages and data tables with a password in them are encrypted as a whole. Databases from earlier versions are encrypted the first time they are opened.

The history leaves out headers that carry credentials and UsernameToken passwords, and shows `${password}` where a variable with such a name was filled in. Sent messages are encrypted when variables were filled in or they seem to hold a password. Responses are stored as they arrived, so delete the entry if a service sent you something secret.

## Settings
**Settings → Settings** holds the app-wide preferences, grouped into Requests, Default headers, Editor, History and Stored secrets. They are stored in the database with the workspace.
- **Requests:** User-Agent (default `SoapDeck/<version>`), default timeout when the connection profile sets none, whether to follow HTTP redirects (307 and 308 on the same host; a 301, 302 or 303 would drop the message and is shown as an error), and default headers sent with every request. These also apply to `soapdeck test` and `soapdeck load`. A request's own header with the same name wins.
- **Editor and viewer:** code font size, indentation for Format XML and Pretty (2 or 4 spaces, or a tab), and whether responses are pretty-printed and wrapped by default. The viewer's Wrap button updates the same setting.
- **History:** turn recording on or off, choose how many entries to keep, and clear it.

## Contributing, security and license

- [CONTRIBUTING.md](CONTRIBUTING.md) explains how to build, test and send changes.
- Report security problems privately as described in [SECURITY.md](SECURITY.md).
- SoapDeck is licensed under the [Apache License 2.0](LICENSE). Third-party components and their licenses are listed in [NOTICE](NOTICE).
