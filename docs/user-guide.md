# SoapDeck user guide

SoapDeck sends SOAP requests, checks the replies, runs test suites and load tests, and plays a service for you when the real one isn't available. Everything runs locally in one program.

New to SoapDeck? Do [Try SoapDeck offline](#try-soapdeck-offline) first. It takes about five minutes and needs no network. Otherwise, jump to the task you have:

| I want to… | Go to |
|---|---|
| Call a service from its WSDL, a pasted envelope or a curl command | [Open your first request](#open-your-first-request) |
| Use a client certificate, a private CA or a proxy | [Connections and certificates](#connections-and-certificates) |
| Switch between test and staging servers | [Environments and variables](#environments-and-variables) |
| Add UsernameToken, a signature or encryption | [WS-Security](#ws-security) |
| Check replies automatically | [Check SOAP replies](#check-soap-replies) · [Test suites](#test-suites) · [Scripting](scripting.md) |
| Find out how fast a service is | [Load tests](#load-tests) |
| Stand in for a service that isn't ready | [Mock services](#mock-services) |
| See what another client sends | [HTTP monitor](#http-monitor) |
| Hand a working call to a developer | [Generate a client example](#generate-a-client-example) |
| Fix a request that fails | [When a request fails](#when-a-request-fails) |

## The window at a glance

![SoapDeck with the Calculator sample: project tree on the left, request in the middle, response on the right](screenshots/request.png)

**Header.** From left to right:
- **Environment** picks the set of `${variables}` used for sending. **Variables** edits them.
- **Settings** opens a menu with app settings, connections and certificates, the HTTP monitor and the colour theme.
- **Raw request** creates a request without a WSDL. **Add WSDL** loads a service definition.

**Sidebar.** The selector at the top switches workspaces; the grid button beside it manages them. Below it is the project tree: each WSDL project lists its services, ports and operations, then its mock service, test suites and saved requests. **History** at the bottom lists everything you have sent.

**Request.** The toolbar row holds the URL, SOAP version, connection profile and **Send** (or <kbd>Ctrl</kbd> <kbd>Enter</kbd>). **Code**, **History** and **Load test** act on this request. The tabs underneath show what is set: a number counts headers or assertions, and a dot means Auth or WS-Security is switched on.

**Response.** The status line shows the HTTP status, time, size and assertion result. **Attachments**, **Security** and **TLS** appear only when the response has something to show there.

## Try SoapDeck offline

You'll start a **mock**, a local stand-in for a calculator service, send it a request, and check the answer automatically.

### 1. Load the sample WSDL

The release includes `calc.wsdl` and `common.xsd` in its `examples` folder (`testdata` in the source checkout). Keep the two files together, because the WSDL imports the XSD.

Click **Add WSDL**, name the project `Calculator`, click **Choose file** and select `calc.wsdl`. Click **Load**. The tree shows **CalcService** with two ports: **CalcSoap** (SOAP 1.1) and **CalcSoap12** (SOAP 1.2). This walkthrough uses **CalcSoap**.

### 2. Start the mock

Click **Mock service** in the tree. In the toolbar, check that the port selector says **CalcService/CalcSoap**, then set the address to `127.0.0.1`, port `18080` and path `/calc`. Port `0` would pick a free port each time instead.

Select the **Add** response on the left and replace its body with:

```xml
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"
            xmlns:c="http://example.com/calc">
  <s:Body>
    <c:AddResponse>
      <c:result>42</c:result>
    </c:AddResponse>
  </s:Body>
</s:Envelope>
```

Click **Start**. The endpoint appears under the toolbar, and every call shows up in **Request log** at the bottom.

![Running mock with its endpoint, the response editor and three logged calls](screenshots/calculator-mock.png)

### 3. Send a request

Click **Add** under **CalcSoap**. Replace the URL with `http://127.0.0.1:18080/calc`, fill in two numbers and click **Send**. You should see `200 OK` and `<c:result>42</c:result>`.

### 4. Check the answer automatically

Open the **Assertions** tab of the request. It already checks for HTTP 200 and no SOAP Fault. Click **+ Add assertion**, choose **XPath** and enter `//result = 42`. Send again: the response's **Assertions** tab shows **3/3**.

![Three assertions on the request and all three passing in the response](screenshots/calculator-check.png)

Change the assertion to `43` and send again. HTTP still says 200, but the XPath check fails and shows the value it found. That is the point of assertions: a 200 doesn't mean the answer is right. Change it back, and click **Stop** on the mock when you're done.

## Open your first request

**From a WSDL.** Click **Add WSDL**. Enter the WSDL URL, or click **Choose file** for a local file. If the WSDL imports other files by relative path, use **Choose folder** so SoapDeck can find them. If fetching the WSDL needs a client certificate, pick the connection profile in the same dialog. Open an operation in the tree: SoapDeck fills in a sample envelope with every element, marking optional and repeating ones in comments.

**Without a WSDL.** Click **Raw request** and paste a SOAP envelope or a curl command into **Import**. Commands copied from a browser's developer tools work too, for bash, cmd and PowerShell. Check the endpoint, SOAP version and action, then click **Create**.

**From SoapUI.** Click **Import project** in the Add WSDL dialog or on the welcome screen, and select a `*-soapui-project.xml` file. Requests, test suites, mocks, descriptions and environments come across. Read the import warnings: Groovy scripts arrive as disabled JavaScript steps with the Groovy in a comment, ready to port with the [scripting guide](scripting.md#moving-from-soapui-groovy).

**Projects from other people.** If an imported project's WSDL address contains `${variables}`, SoapDeck does not load it until you agree, because loading sends the variable values to that address. Click **Reload WSDL** on the project to see every server the values would go to and decide. SoapDeck asks again if a reload from the folder changes the address. It does not follow symbolic links inside project folders. Before you click **Send**, check the endpoint, the variables and any attachment paths.

**Descriptions** say what something is for. Requests and mock services have a **Description** tab, and test suites, cases and steps a **Description** line that opens. For a project it is in **Edit project**. The tree shows them when you hover over a name. They are saved in the project file, so don't put passwords there.

**Workspaces** keep unrelated projects apart, for example one per customer. Click the grid button beside the workspace selector to create, rename or delete them, or to move a project between them. If a project seems to be missing, check which workspace is selected.

Deleted a request, suite, case, step or environment by mistake? The message that confirms it has an **Undo** button for a few seconds.

## Environments and variables

An environment is a named set of variables. Put `${name}` anywhere in a URL, body, header, credential or file path, and SoapDeck substitutes the value from the selected environment when it sends.

![Environment dialog with baseUrl and team variables](screenshots/environments.png)

To switch between servers:
1. Click **Variables** in the header. Rename **Default** to `Local` and add `baseUrl` = `http://127.0.0.1:18080`.
2. Click **+ New**, name it `Staging`, and add `baseUrl` with the staging address.
3. Set the request URL to `${baseUrl}/calc`.

Now the **Environment** picker in the header decides where the request goes. **Raw request** in the response shows the URL that was actually used. Built-in values such as `${=uuid}`, `${=now}`, `${=date}` and `${=epoch}` are generated fresh on every send.

## Connections and certificates

A connection profile holds everything about *how* SoapDeck connects: the client certificate for mutual TLS, extra trusted CAs, the proxy, the timeout and TLS options. Open it from **Settings → Connections and certificates**.

![Connection profile with a PKCS#12 client certificate selected](screenshots/connections.png)

Each section shows a one-line summary while closed, so you can see the whole profile at a glance:

| Section | Use it when |
|---|---|
| **Client certificate (mTLS)** | The service wants a client certificate. Choose a `.p12`/`.pfx` file and its password, or a PEM certificate and key. **Paste PEM text or use file paths** covers the other ways to supply them. |
| **Server trust** | The service's certificate comes from a private or government CA and you get "unknown authority". Add the CA certificate here. |
| **Proxy and timeout** | Leave the proxy empty for the system proxy, enter `none` for a direct connection, or give its address, such as `proxy.example.com:3128` or `socks5://localhost:1080`. |
| **TLS options** | You need a minimum TLS version, a different SNI name or HTTP/2. HTTP/2 is off by default because SOAP servers usually expect HTTP/1.1. |

Enter the service URL under **Test against** and click **Test connection**. The test shows the server's certificate chain, whether it is trusted and whether the server asked for a client certificate, with a fix for the most common problems.

To use a profile, select it in the project's settings so every request inherits it, or pick it from the connection selector next to a request's URL to override it for that request.

## Choose the right credentials

| What the service owner gave you | Where it goes |
|---|---|
| HTTP username and password, or a bearer token | The request's **Auth** tab. Pick the scheme the service expects: Basic, Bearer, Digest, NTLM or Kerberos. |
| A username that goes inside the SOAP header | **WS-Security → UsernameToken**. Ask whether they expect PasswordText or PasswordDigest. |
| A client certificate and key, or a `.p12`/`.pfx` file | A [connection profile](#connections-and-certificates). |
| A CA certificate | The connection profile's **Server trust**. It lets you trust the server; it doesn't identify you. |

A service can want both a client certificate on the connection and a signature on the message. Those are separate: the signature is under **WS-Security → XML Signature**, and it can reuse the connection's certificate.

## Headers and request options

The **Headers** tab adds HTTP headers to the request. `Content-Type` and `SOAPAction` are set from the SOAP version and operation, so you only add what the service needs on top. A `Host` header of your own is sent instead of the one from the address, which helps when you test a server behind a load balancer. Replies may be compressed with gzip or deflate, and can be up to 64 MB.

![Headers tab with one custom header and the collapsed request options](screenshots/headers.png)

**Request options** collects per-request transport settings: the body encoding, a timeout override, whether to follow redirects (only on the same host, and only those that send the message again: 307 and 308), leaving out SOAPAction, escaping variable values as XML, and validating the body against the WSDL schema before sending. The summary line says **defaults** until you change something.

Headers that every request should carry, such as a corporate User-Agent, belong in **Settings → Settings → Default headers**.

## WS-Security

The **WS-Security** tab is split into what SoapDeck adds to the outgoing message and what it checks in the response. Each feature has a switch. When a feature is on, its row opens and the summary line says what it will do. The tab gets a dot whenever anything here is switched on.

![WS-Security tab with UsernameToken and Timestamp switched on](screenshots/ws-security.png)

| Feature | What it adds |
|---|---|
| **UsernameToken** | A username and password in the Security header, as text or digest, with optional nonce and created time. |
| **Timestamp** | Created and expiry times. Many services reject messages without one. |
| **WS-Addressing** | Action, To, MessageID, ReplyTo and the other addressing headers. Leave **Optional headers** alone unless the service asks for them. |
| **WS-ReliableMessaging 1.1** | One sequence per send: CreateSequence, your message, then TerminateSequence. |
| **XML Signature** | Signs the Body, Timestamp and addressing headers with a certificate, a `.p12` file or the connection's client certificate. |
| **XML Encryption** | Encrypts the Body or the UsernameToken for the service's certificate. |
| **Verify signature** | Checks the response's signature and, if you ask, that the Body and timestamp are signed. The result appears in the response's **Security** tab. |
| **Decrypt** | Decrypts an encrypted response with your key. |

Sections stay open or closed the way you left them, for every request.

## Check SOAP replies

Open **Assertions** on the request and click **+ Add assertion**. After sending, the response's **Assertions** tab lists each check with what it found. Assertions on a saved request apply wherever that request is used. To check something for one test case only, add it to the test step instead.

| Assertion | Example |
|---|---|
| HTTP status is / is not | `200`, or `200,202` |
| No SOAP Fault / Is SOAP Fault | (no value) |
| Valid SOAP response, Schema compliance | Checks the envelope, or the body against the WSDL types. |
| Contains text / Does not contain / Matches regex | `<result>42</result>` |
| Element present | `result` |
| XPath | `//result` (exists), `//result = 42` (equals) or `count(//item) > 2` (a condition). See below. |
| XQuery match | See below. |
| Max time (ms) | `500` |
| Response signature valid | Needs **Verify signature** on the WS-Security tab. |
| WS-Addressing response | See below. |
| JavaScript | `assert.equal(response.xpath('//*:result'), 42)`. See the [scripting guide](scripting.md). |

### XPath

| Write | Passes when |
|---|---|
| `//result` | the reply has a `result` element |
| `//result = 42`, `//status != 'failed'` | the text of the first match is, or is not, the text on the right. Quotes are optional. If nothing matches, the check fails. |
| `//item[@id='5']/name = five` | the same, for a path with conditions in brackets |
| `count(//item) = 2`, `//price > 5`, `starts-with(//name, 'A')` | the function or comparison gives that result. A function that takes one value needs one match: `starts-with((//name)[1], 'A')`. |
| `//status = 'ready' and not(//error)` | the whole condition is true. Put text in quotes here, otherwise it is read as an element name. |

Names match in any namespace, so `//result`, `//ns:result` and `//*:result` find the same elements, and prefixes need no declaration. `//result = 42.0` compares text, so it does not match `42`; write `number(//result) = 42.0` to compare numbers. Extractions in test suites take the same expressions. Functions and conditions use the engine described under XQuery match, with the same limits.

### XQuery match

Enter a query on the left and the exact expected result on the right. For a response containing `<item>3</item><item>7</item>`, the query `sum(//*:item)` with expected result `10` passes. Declare namespaces in the query when you need them:

```xquery
declare namespace c = 'urn:catalog';
for $n in //c:item
where $n > 4
return <item>{data($n)}</item>
```

Multiple results are joined with spaces, and XML is compared as text, so prefer `data()` or `normalize-space()` when only the value matters. The engine supports a subset of XQuery 3.1, with a two-second time limit and an 8 MiB document limit.

### WS-Addressing response

Switch on WS-Addressing with an action, then add **WS-Addressing response**. Leave the expected action empty to accept any non-empty reply action, or enter the reply action the service documents. SoapDeck also checks that `RelatesTo` matches the `MessageID` it sent.

## Test suites

A test suite runs requests in order, passes values between them and reports what passed. Click **+** next to **Test suites** in the project tree.

![Test suite with two cases, the steps of the first case, and the results of a run](screenshots/suite.png)

- **Test cases** are on the left. Untick a case to skip it in normal runs.
- **Steps** are on the right. **+ Request step** adds a saved request. Select a step to add **extractions**, which save a value from the response into a variable such as `${sum}` for later steps, and extra assertions.
- **+ Delay**, **+ Set variables**, **+ Conditional goto**, **+ Run test case** and **+ Wait for callback** cover waiting, branching and reuse.
- **+ Script** adds a JavaScript step that reads earlier responses, sets variables and can jump to another step. **Setup and teardown scripts** run before the first and after the last step of a case. The [scripting guide](scripting.md) has the full reference and recipes.
- **Data-driven** runs a case once per CSV row. The header row names the variables. Cells pasted from a spreadsheet work too.

**Branching.** Say a status request returns `<status>ready</status>`. Add a **Conditional goto** after it with **XPath is true** and `//*:status = 'ready'`, jumping to the download step. When the service isn't ready yet, the next step runs instead, for example a delay and another status check. Conditions are tried in order, and the first true one wins.

**Run suite** shows results in the bottom panel. **JUnit XML** saves the last run for CI, and **CLI** copies a command that runs the same suite from a terminal or pipeline:

```powershell
soapdeck test -project "Calculator" -suite "Calculator checks" -env Staging -junit report.xml
```

That uses the project and environments saved on this computer. In a pipeline, give the project folder instead. Environments stay on your computer and aren't part of the folder, so pass each value with `-var`:

```powershell
soapdeck test -project ./calculator-soapdeck -suite "Calculator checks" -var host=https://staging.example.com -var password=$PASSWORD -junit report.xml
```

Passwords you typed into SoapDeck are left out of project folders, also those in suite variables with a name like `password`. If a password field holds only a variable, such as `${password}`, the variable stays, and `-var` fills it in. An `-env` name that doesn't exist stops the command with exit code 2.

## Load tests

Click **Load test** on a request that already passes once. Start small: a few virtual users for a few seconds.

![Load test of the Add request: four users for six seconds, about 40 requests per second](screenshots/load-test.png)

Look at **Errors** before anything else. A low average can hide slow calls, so read **p95** (95% of calls were at least this fast) and **Max**. **Rate limit** caps requests per second across all users. With **Assertions** ticked, a failed assertion counts as an error. For a sequence of dependent calls, such as login then order, use a test suite instead.

## Mock services

Every WSDL project has a **Mock service**. It answers each operation with a sample response, which you can edit while it runs. Clients that want the WSDL find it at the mock's address with `?wsdl` added, with the mock as the address of the service.

- **Operations** on the left lists every operation as a foldable group. Click an operation to see its responses, and use **+ Response** or **+ Fault** under them to add more. A dot marks an operation whose responses you have changed. With more than six operations, a filter box and **Expand all** / **Collapse all** appear.
- Set the HTTP status and delay of each response.
- **Dispatch** decides which response is sent:

| Dispatch | How it picks |
|---|---|
| First matching response | The first response whose **Use when** condition matches the request. A response used **always** answers when no condition fits. |
| Round-robin | The next response on each call. |
| XPath → name | An expression that returns a response name, such as `if (//*:SKU = 'ABC-123') then 'InStock' else 'Other'`. |
| JavaScript → name | A script, for example `return xpath('//*:SKU') === 'ABC-123' ? 'InStock' : 'Other';` |

Responses can use placeholders: `${req.Name}` copies the text of element `Name` from the request, and `${=uuid}`, `${=now}` and `${=random}` generate values.

The **Security** tab next to the response editor configures HTTPS (with a self-signed certificate unless you supply one), requiring client certificates, signing responses, and decrypting or encrypting messages. These settings apply to every operation of the mock.

**More than one.** Hover over **Mock service** in the tree and click **+** to add another one to the project, for example a second port of the WSDL, or a copy of the service that only answers with faults. Each has its own name, address, responses and log. They can share a port if each has its own path. A mock service with the path `/` gets every request on its port that no other one has the path for.

To run the mock services of a project without the window, for example in CI, use `soapdeck mock -project ./calculator-soapdeck`. Add `-mock "Backup"` to run only the one with that name. You need it to set `-port` or `-path` when the project has more than one.

## HTTP monitor

The monitor records what another SOAP client sends and receives. Open **Settings → HTTP monitor**, enter the real service URL and click **Start recording**.

![HTTP monitor recording calls to a catalog service](screenshots/monitor.png)

Copy the **Client endpoint** into the other client as its service URL. Its calls go through SoapDeck to the real service, and each exchange appears in **History** with both sides' headers and bodies. Recording continues when you close the dialog. Stop it when you're done and restore the client's original URL.

The monitor leaves out authentication and cookie headers, but bodies and query strings can still contain secrets, so delete sensitive history entries afterwards.

## WSDL tools

Hover over a WSDL project and click the checklist icon for **WSDL tools**.

![WSDL tools: HTML reference, WS-I report and test suite generation](screenshots/wsdl-tools.png)

- **Save HTML reference** writes readable documentation of every operation and type.
- **WS-I compliance report** checks the WSDL against selected Basic Profile 1.1 rules. Start with **Show failures only**; each row names the rule and the part of the WSDL to look at.
- **Generate a test suite** creates one request and test case per selected operation, ready to fill in.

![WS-I report for the Calculator sample](screenshots/profile.png)

## Generate a client example

Click **Code** on a request. Pick a language: curl, PowerShell, Python (requests, or zeep from the WSDL), Node.js, Java, C#, Go or PHP. Then click **Copy** or **Save as**.

![Generate code dialog with Python requests selected](screenshots/code.png)

Leave **Inline secrets** off to keep passwords and tokens out of the code; the snippet reads them from environment variables instead. Still check the URL and body before sharing, since those can hold sensitive values. **Include WS-Security** builds the security header at generation time, so a timestamp in it will expire.

### Add your own language

**Manage templates** opens the template editor with a live preview. Templates use [Go text templates](https://pkg.go.dev/text/template). Expand **Variables and functions** for the available fields, such as `.Endpoint`, `.Headers` and `.Body`, and helpers like `json` and `rubyQuote`.

![Template editor with a Ruby template and its preview](screenshots/templates.png)

A tiny example with syntax `text`:

```gotemplate
{{ .Variables.team | upper }}: {{ .Method }} {{ .Endpoint }}
{{ range .Headers }}{{ .Name }}: {{ .Value }}
{{ end }}
```

Templates are stored in the local database and are shared by all workspaces. **Export** and **Import** move them between machines as JSON.

## Settings and themes

The **Settings** menu in the header groups everything that isn't about a single request.

![Settings menu with Settings, Connections and certificates, HTTP monitor and Theme](screenshots/settings-menu.png)

**Settings** opens the app preferences, grouped into sections:

![Settings dialog on the Requests section](screenshots/settings.png)

| Section | Contains |
|---|---|
| Requests | User-Agent, default timeout, following redirects |
| Default headers | Headers added to every request; a request's own header with the same name wins |
| Editor | Code font size, indentation, pretty-printing and wrapping of responses |
| History | Whether to record sends, how many to keep, and clearing history |
| Stored secrets | How passwords you type are protected on this computer |

**Theme** in the same menu switches between Auto (follows the system), Dark, Light, Midnight, Nord and Solarized Light.

![The same request in the light theme](screenshots/light-theme.png)

## Use Kerberos / SPNEGO

Point `KRB5_CONFIG` at your organization's Kerberos configuration before starting SoapDeck. Without it, SoapDeck reads `/etc/krb5.conf`.

```powershell
$env:KRB5_CONFIG = 'C:\config\krb5.conf'
.\soapdeck.exe
```

On **Auth**, choose **Kerberos / SPNEGO** and enter `user@EXAMPLE.COM` and your password, or a username plus **Realm**. Use the service's DNS name in the URL: for `https://billing.example.com/soap` SoapDeck asks for a ticket for `HTTP/billing.example.com`. A password is required even when you are signed in to Windows.

## When a request fails

| Symptom | Check first |
|---|---|
| `x509: certificate signed by unknown authority` | Add the CA under the profile's **Server trust**. The error screen's **Diagnose connection** button opens the connection test. |
| `tls: certificate required` or handshake failure | The service wants a client certificate. Add it under **Client certificate (mTLS)** and select the profile on the request. |
| `HTTP_1_1_REQUIRED` | Turn HTTP/2 off in the profile's **TLS options**. It is off by default. |
| WSDL loads but a type is missing | The WSDL imports a file SoapDeck can't reach. Use **Choose folder** in **Add WSDL**. |
| Connection refused right after restarting a mock | The mock picked a new port. Set a fixed port, or copy the new endpoint. |
| HTTP 401 or 403 | Check the selected environment and the **Auth** tab. A UsernameToken doesn't satisfy HTTP Basic. |
| HTTP 415, or an ActionMismatch fault | The SOAP version or action doesn't match the port. Compare with **Raw request** in the response. |
| HTTP 200 but the test fails | Read the response's **Assertions** tab. |
| It worked yesterday | Open the request's **History** and compare the earlier URL, headers and body. |

## API and MCP

Everything the window does is available to scripts over the local HTTP API. Choose a token and a port when you start SoapDeck, and send the token in the `X-SoapDeck-Token` header:

```sh
export SOAPDECK_TOKEN="$(openssl rand -hex 16)"
soapdeck -ui none -addr 127.0.0.1:8099
```

The `-token` option does the same, but other accounts on the computer can see it in the process list. For example, to generate code:

```json
POST /api/codegen
{
  "lang": "python-requests",
  "request": {
    "endpoint": "https://${host}/catalog",
    "soapVersion": "1.1",
    "action": "urn:catalog:GetPrice",
    "body": "<s:Envelope xmlns:s='http://schemas.xmlsoap.org/soap/envelope/'><s:Body/></s:Envelope>"
  },
  "vars": {"host": "example.com"}
}
```

`GET /api/codegen/languages` lists language IDs, and `/api/codegen/templates` lists, saves (`POST`) and deletes (`DELETE ?id=…`) custom templates.

For AI agents, `soapdeck mcp` starts an MCP server with tools to list projects, send requests, run suites and generate code. See the [README](../README.md#mcp-server-for-ai-agents) for setup.
