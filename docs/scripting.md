# Scripting with JavaScript

SoapDeck runs JavaScript in four places: **Script assertions** on a request, **Script steps** in a test case, and a case's **Setup** and **Teardown** scripts. Scripts read responses with XPath, pass values between steps as variables, fail a test with a clear message, and decide which step runs next.

Most checks don't need a script. Use the built-in assertions (XPath, contains, status, schema), extractions and **Conditional goto** first, because they are quicker to read. Reach for a script when a check needs arithmetic, a loop, a comparison between two responses, or logic that would take several steps otherwise.

This guide is the full reference. Every global a script can use is described here, and every example marked as checked is run by SoapDeck's test suite against the sample response below, so the examples work as written.

**Contents**

- [Quick start](#quick-start)
- [The sample response](#the-sample-response)
- [Where scripts run](#where-scripts-run)
- [How a script runs](#how-a-script-runs)
- [Variables](#variables)
- [Passing and failing](#passing-and-failing)
- [Reading responses](#reading-responses)
- [XPath in five minutes](#xpath-in-five-minutes)
- [Reference](#reference): `vars`, `response`, `previous`, `responseOf`, `assert`, `fail`, `log`, `gotoStep`, `xml`, `util`, `testCase`
- [Controlling the flow](#controlling-the-flow)
- [Setup and teardown](#setup-and-teardown)
- [Limits and the sandbox](#limits-and-the-sandbox)
- [Error messages](#error-messages)
- [Cookbook](#cookbook)
- [Mock dispatch scripts](#mock-dispatch-scripts)
- [Moving from SoapUI Groovy](#moving-from-soapui-groovy)
- [Scripts in project folders, CI, MCP and load tests](#scripts-in-project-folders-ci-mcp-and-load-tests)

## Quick start

### Check a value with a Script assertion

1. Open a request and its **Assertions** tab.
2. Click **+ Add assertion** and choose **JavaScript** as the type.
3. Replace the example with:

<!-- check: assertion -->
```js
const total = assert.number(response.xpath('//*:Total'), 'total');
assert(total > 0, 'the order total should be positive');
log('total is', total);
```

4. Click **Send**. The response's **Assertions** tab shows the check with the message `total is 28.00`.

If the total were missing, the result would read `total: expected a number, got ""`.

### Pass a value to the next step with a Script step

In a test case, after a request step named **Get order**, click **+ Script**:

<!-- check: step -->
```js
vars.orderId = previous.xpath('//*:Order/@id');
log('working on order', vars.orderId);
```

Later request steps can now use `${orderId}` in their body, endpoint or headers.

### Prepare and clean up with Setup and Teardown

Open **Setup and teardown scripts** above the steps of a case and click **+ Add setup script**:

<!-- check: setup -->
```js
vars.runId = util.uuid();
vars.today = util.now().slice(0, 10);
```

Every step of the case can use `${runId}` and `${today}`. A teardown script runs after the last step, even when a step failed:

<!-- check: teardown -->
```js
log('case', testCase.name, 'finished with status', testCase.status);
```

The editor has this reference built in: open **Script reference** under any script box and click an entry to insert a working line at the cursor.

## The sample response

The examples in this guide use this response from a fictional order service:

```xml
<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Body>
    <GetOrderResponse xmlns="urn:example:orders">
      <Order id="A-1001" status="SHIPPED">
        <Customer>Example Ltd</Customer>
        <Line sku="BK-1" qty="2" price="12.50"/>
        <Line sku="PN-7" qty="1" price="3.00"/>
        <Total currency="EUR">28.00</Total>
      </Order>
    </GetOrderResponse>
  </soap:Body>
</soap:Envelope>
```

It came back with HTTP status 200 and the header `Content-Type: text/xml; charset=utf-8`. In step examples it is the response of the step named **Get order**.

## Where scripts run

| | Script assertion | Script step | Setup script | Teardown script |
|---|---|---|---|---|
| Where you add it | Request **Assertions** tab, or a request step's extra assertions | **+ Script** in a test case | **Setup and teardown scripts** on a case | same |
| When it runs | After every response of that request: single sends, suites, load tests, CLI, MCP | When the case reaches the step | Before the first step | After the last step, also after a failure, a skipped step or a case timeout |
| The response it sees | `response`: the response being checked | `previous`: the latest response in the case; `responseOf(name)`: any earlier one | none yet (`previous` is `null`) | `previous`: the last response of the case |
| Can change variables | No: changes are discarded | Yes | Yes | Yes, but no step runs after it |
| Can jump | No | Yes, with `gotoStep(name)` | No | No |
| Shows in results as | A line under the request's assertions | A step named after the script | **Setup script** | **Teardown script** |

## How a script runs

- **Your code is the body of a function.** You can `return` early. In a Script assertion, `return false` fails the check. Other return values are ignored, except that they appear in the result as `returned …`.
- **Strict mode is on.** Assigning to an undeclared name is an error: write `const x = 1`, not `x = 1`.
- **Every run starts fresh.** Nothing you define survives to the next run, except what you store in `vars`. Two scripts never share globals.
- **Scripts run one at a time** within a case, in step order. Load tests run many cases in parallel, each with its own scripts and variables.
- **Modern JavaScript works:** `let` and `const`, arrow functions, template strings, destructuring, spread, classes, `Array.prototype.map/filter/reduce`, `JSON`, `Math`, `Date`, regular expressions, optional chaining (`a?.b`) and `??`.
- **There is no file system, network, timers or `require`.** See [Limits and the sandbox](#limits-and-the-sandbox).

## Variables

`vars` holds every variable of the case: environment variables, suite variables, the current CSV row, `-var` overrides from the command line, extractions from earlier steps, and anything earlier scripts set.

<!-- check: step vars="customer=Example Ltd" -->
```js
log(vars.customer);                     // read
vars.orderId = 'A-1001';                // create or change
delete vars.customer;                   // remove
if (!('discount' in vars)) vars.discount = '0';
```

**Variables are always strings.** Reading `vars.count` gives `"3"`, not `3`. Convert before doing arithmetic:

<!-- check: step vars="count=3" -->
```js
const next = Number(vars.count) + 1;   // 4
vars.count = next;                      // stored as "4"
assert.equal(vars.count, '4');
```

Watch out for `vars.count += 1`: it joins text and gives `"31"`. Write `vars.count = Number(vars.count) + 1`.

A value is converted the moment you assign it, so it reads back exactly as later steps will see it:

| You assign | Stored as |
|---|---|
| a string | the same string |
| a number or boolean | its text: `4`, `true` |
| an object or array | JSON: `{"a":1}`, `["x","y"]` |
| `null` or `undefined` | the variable is removed |

To keep a structured value between steps, store it as JSON and parse it later:

<!-- check: step -->
```js
vars.skus = previous.xpathAll('//*:Line/@sku');      // stored as ["BK-1","PN-7"]
const skus = JSON.parse(vars.skus);
assert.equal(skus.length, 2);
```

**`${name}` is not replaced inside scripts.** Placeholders work in request bodies, endpoints and headers; in a script, write `vars.name`. A script that contains `${name}` sees those characters literally, which keeps template strings such as `` `order ${id}` `` working.

**Order of precedence.** When the case starts, variables come from (later wins): the environment, suite variables, `-var` overrides, then the CSV row. Setup scripts, extractions and script steps then change them as the case runs. A script step sees the result of every step before it.

Variables changed by a script step are listed under the step in the results as **variables**, and removed ones appear as `(removed)`.

## Passing and failing

Every script ends in one of three ways:

| Outcome | How it happens | Result |
|---|---|---|
| **pass** | The script finishes, or calls `gotoStep` | ✔ |
| **fail** | `assert…` or `fail()` stopped it, or a Script assertion returned `false` | ✘ with your message |
| **error** | Anything else was thrown: a typo, `null.x`, a bad XPath, the time limit | ⚠ with the error and the line number |

A failing setup script skips every step of the case; the teardown still runs. A failing script step stops the case unless **continue after a failed step** is ticked.

The message of the last `log()` line becomes the result's message when a Script assertion passes, so a passing check can tell you what it saw:

<!-- check: assertion -->
```js
const n = response.xpathAll('//*:Line').length;
assert(n >= 1, 'an order needs at least one line');
log(n, 'lines');
```

### The assert helpers

All helpers compare **as text** unless stated otherwise, so `assert.equal(response.xpath('//*:Total'), 28)` fails (the text is `"28.00"`), while `assert.equal(Number(response.xpath('//*:Total')), 28)` passes. The optional last argument is a label that starts the failure message.

| Helper | Passes when | Failure message |
|---|---|---|
| `assert(condition, message)` | `condition` is truthy | `message`, or `assertion failed` |
| `assert.equal(actual, expected, label)` | `String(actual) === String(expected)` | `label: expected "28", got "28.00"` |
| `assert.notEqual(actual, unexpected, label)` | the texts differ | `label: did not expect "x"` |
| `assert.contains(text, part, label)` | `text` contains `part` | `label: expected the text to contain "x"` |
| `assert.notContains(text, part, label)` | `text` does not contain `part` | `label: expected the text not to contain "x"` |
| `assert.match(text, pattern, label)` | the regex (or string pattern) matches | `label: expected the text to match /x/` |
| `assert.number(value, label)` | `value` is a finite number; **returns the number** | `label: expected a number, got "abc"` |
| `fail(message)` | never: always fails | `message`, or `fail() was called` |

<!-- check: assertion -->
```js
assert.equal(response.status, 200, 'HTTP status');
assert.contains(response.header('content-type'), 'xml');
assert.match(response.xpath('//*:Order/@id'), /^A-\d{4}$/, 'order id');
assert.notEqual(response.xpath('//*:Order/@status'), 'CANCELLED');
const total = assert.number(response.xpath('//*:Total'), 'total');
assert(total < 1000, `unexpectedly large total ${total}`);
```

Use `try`/`catch` only around code that may throw for reasons you expect. Catching everything also catches failed assertions and hides them.

## Reading responses

`response` (in Script assertions), `previous` and the value of `responseOf(name)` (in steps and teardown) all have the same fields:

| Field | Type | What it holds |
|---|---|---|
| `status` | number | HTTP status, for example `200` |
| `timeMs` | number | Time from sending to the complete response, in milliseconds |
| `body` | string | The response body. For an encrypted WS-Security response, the decrypted XML |
| `requestBody` | string | The body that was sent, after `${…}` substitution and WS-Security |
| `headers` | object | Response headers by name. Repeated headers are joined with `, ` |
| `fault` | object or `null` | `null`, or `{ code, reason, detail }` when the response is a SOAP Fault |
| `header(name)` | function | One header, matched case-insensitively; `null` when missing |
| `xpath(expr)` | function | The first match of an XPath expression, as text; `""` when nothing matches |
| `xpathAll(expr)` | function | Every match, as an array of strings; `[]` when nothing matches. An empty element gives `""` |
| `exists(expr)` | function | `true` when the expression matches anything |
| `contains(text)` | function | `true` when the body contains `text` |

`previous` is `null` until the case has received a response, so a setup script, or a script step placed before any request, should check for it:

<!-- check: setup -->
```js
if (previous) log('last status', previous.status);
```

For a SOAP Fault, `code` keeps the prefix the service used (`soap:Client`, `env:Sender`), `reason` is the fault string, and `detail` is a short text summary of the detail element. Compare the end of the code, and use XPath for anything inside the detail:

<!-- check: assertion response=fault -->
```js
assert(response.fault, 'expected a SOAP Fault');
assert(response.fault.code.endsWith('Client'), 'fault code ' + response.fault.code);
assert.contains(response.fault.reason, 'not found');
assert.equal(response.xpath('//*:OrderFault/*:Code'), 'NOT_FOUND');
```

The fault sample used here is:

```xml
<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body>
  <soap:Fault>
    <faultcode>soap:Client</faultcode>
    <faultstring>Order A-9 not found</faultstring>
    <detail><e:OrderFault xmlns:e="urn:example:orders"><e:Code>NOT_FOUND</e:Code></e:OrderFault></detail>
  </soap:Fault>
</soap:Body></soap:Envelope>
```

## XPath in five minutes

SOAP responses use namespaces. Write `*:` in front of each element name to match it in any namespace; you never need to declare prefixes.

| You want | Expression | Result on the sample |
|---|---|---|
| An element's text | `//*:Customer` | `Example Ltd` |
| An attribute | `//*:Order/@status` | `SHIPPED` |
| The nth match (1-based) | `(//*:Line)[2]/@sku` | `PN-7` |
| A match by attribute | `//*:Line[@sku='PN-7']/@price` | `3.00` |
| A count | `count(//*:Line)` | `2` |
| A sum | `sum(//*:Line/@qty)` | `3` |
| A test | `//*:Total > 20` | `true` |
| Text functions | `upper-case(//*:Customer)` | `EXAMPLE LTD` |
| Every match (with `xpathAll`) | `//*:Line/@sku` | `["BK-1", "PN-7"]` |

<!-- check: assertion -->
```js
assert.equal(response.xpath('//*:Customer'), 'Example Ltd');
assert.equal(response.xpath('(//*:Line)[2]/@sku'), 'PN-7');
assert.equal(response.xpath("//*:Line[@sku='PN-7']/@price"), '3.00');
assert.equal(response.xpath('count(//*:Line)'), 2);
assert.equal(response.xpath('sum(//*:Line/@qty)'), 3);
assert.equal(response.xpath('//*:Total > 20'), 'true');
assert.equal(response.xpath('upper-case(//*:Customer)'), 'EXAMPLE LTD');
assert.equal(response.xpathAll('//*:Line/@sku').join(), 'BK-1,PN-7');
```

`xpath()` returns the **string value** of the first item. For an element with child elements, that is all of its text run together, which is rarely what you want: select the leaf element or attribute instead.

The engine supports XPath 3.1 and XQuery 3.1 functions (`string-join`, `matches`, `replace`, `format-number`, `if … then … else`, `for … return`), with a two-second limit per call and an 8 MiB document limit. An expression that is not valid XPath is an error, not an empty result.

## Reference

### `vars`

An object with every variable of the case, as strings. Assign, change and `delete` freely in script steps and setup/teardown scripts. In Script assertions you may read `vars`, and changes are discarded. See [Variables](#variables).

### `response`

Script assertions only. The response being checked. See [Reading responses](#reading-responses). Using it in another kind of script gives `response is not available here: in Script steps and setup/teardown scripts, use previous or responseOf('Step name')`.

### `previous`

Script steps, setup and teardown. The most recent response in this case, or `null` before the first one. A request step that ended in a connection error leaves `previous` unchanged.

### `responseOf(nameOrId)`

Script steps, setup and teardown. The latest response of the step with that name (as shown in the step list) or id, or `null` if that step has not run. When a step runs more than once (in a loop), you get its latest response.

<!-- check: step -->
```js
const order = responseOf('Get order');
assert(order !== null, 'Get order has not run yet');
vars.status = order.xpath('//*:Order/@status');
```

### `assert(condition, message)` and helpers

See [The assert helpers](#the-assert-helpers).

### `fail(message)`

Stops the script and fails it with `message`.

### `log(...values)` and `console.log`

Writes one line to the results. Values are joined with spaces; objects and arrays are written as JSON. `console.log`, `console.info`, `console.warn`, `console.error` and `console.debug` are the same function. Up to 200 lines per run are kept. Log lines appear under the step in the app, as `│` lines in `soapdeck test` output, and as `<system-out>` in JUnit reports.

<!-- check: step -->
```js
log('lines:', previous.xpathAll('//*:Line/@sku'));   // lines: ["BK-1","PN-7"]
console.log({ id: previous.xpath('//*:Order/@id') });   // {"id":"A-1001"}
```

### `gotoStep(nameOrId)`

Script steps only. Ends the script at once, like `return`, and continues the case at the named step instead of the next one. The step can be before the script (a loop) or after it (skipping steps). An unknown name is an error. See [Controlling the flow](#controlling-the-flow).

### `xml`

Helpers for XML that is not a response, such as a fragment saved in a variable.

| Function | Returns |
|---|---|
| `xml.xpath(text, expr)` | First match as text, like `response.xpath` |
| `xml.xpathAll(text, expr)` | Every match as an array of strings |
| `xml.exists(text, expr)` | `true` when the expression matches |
| `xml.escape(text)` | `text` with `& < > " '` escaped, safe to put into XML |

<!-- check: step -->
```js
const saved = '<Address><City>Ljubljana</City><Zip>1000</Zip></Address>';
assert.equal(xml.xpath(saved, '//City'), 'Ljubljana');
vars.note = xml.escape('Fish & chips <large>');   // Fish &amp; chips &lt;large&gt;
```

A variable inserted into a request body with `${note}` is inserted as is. Escape text that may contain `&` or `<` with `xml.escape` first, or tick **Escape variable values as XML text in the body** in the request's options.

### `util`

| Function | Returns |
|---|---|
| `util.uuid()` | A random version 4 UUID, such as `3b1f…-4…` |
| `util.now()` | The current time in UTC as `2026-12-20T13:29:44Z` |
| `util.randomInt(min, max)` | A random whole number from `min` to `max`, both included |
| `util.base64Encode(text)` | Base64 of the text's UTF-8 bytes |
| `util.base64Decode(b64)` | The decoded text (UTF-8) |
| `util.hexToBase64(hex)` | Base64 of the bytes the hex string describes |
| `util.md5(text)`, `util.sha1(text)`, `util.sha256(text)` | Digest of the UTF-8 text, as lowercase hex |
| `util.hmacSha256(key, text)` | HMAC-SHA256 with a text key, as lowercase hex |

Combine `hexToBase64` with a digest when a service wants Base64 instead of hex:

<!-- check: step -->
```js
vars.digest = util.hexToBase64(util.sha256('payload'));   // 44 characters of Base64
assert.equal(vars.digest.length, 44);
```

For dates other than now, use `Date`: `new Date(Date.now() + 7 * 864e5).toISOString().slice(0, 10)` is the date a week from today.

### `testCase`

| Field | Value |
|---|---|
| `testCase.name` | The case name |
| `testCase.iteration` | The CSV row number (1, 2, …) in a data-driven case, otherwise `0` |
| `testCase.status` | `"pass"`, or `"fail"` once any step failed or had an error. Most useful in teardown |

## Controlling the flow

`gotoStep('Step name')` jumps to another step after the script ends. Combine it with a **Delay** step to poll a service until it is ready, since scripts cannot sleep:

```text
1. Delay    "Wait 2 s"
2. Request  "Get order"
3. Script   "Shipped yet?"    ← the script below
4. Request  "Download invoice"
```

<!-- check: step vars="attempts=0" -->
```js
vars.attempts = Number(vars.attempts || 0) + 1;
if (previous.xpath('//*:Order/@status') !== 'SHIPPED') {
  assert(Number(vars.attempts) < 10, 'not shipped after 10 attempts');
  gotoStep('Wait 2 s');
}
log('shipped after', vars.attempts, 'attempts');
```

The first check also waits two seconds. Every jump counts towards the limit of 10 000 executed steps per case, which stops a loop that never ends. A case timeout (**Case timeout (ms)**) also stops it.

To skip ahead, jump to a later step:

<!-- check: step -->
```js
if (previous.xpath('//*:Order/@status') === 'SHIPPED') gotoStep('Done');
```

`gotoStep` ends the script immediately, so nothing after it runs. If you need to set variables, set them before the jump.

## Setup and teardown

- **Setup** runs once per case run (once per CSV row in a data-driven case), before the first step. Use it to create IDs, dates and counters. If setup fails or has an error, all steps are skipped and the case fails.
- **Teardown** runs after the last step, whatever happened: a failure, an error, skipped steps, a stopped run, or a case timeout. A teardown gets its own five seconds even when the case ran out of time. Use it to log a summary or to record state in variables for a following **Run test case** step.
- Both appear in the results as steps, count towards the pass/fail totals, and show their log lines.
- Teardown cannot send requests. To call a cleanup operation after a failure, put a request step at the end of the case and tick **continue after a failed step**, or jump to it with `gotoStep`.

## Limits and the sandbox

| Limit | Value |
|---|---|
| Time per script | 5 s. A script step can set its own **Time limit (ms)**. Assertions, setup and teardown use 5 s |
| Time per XPath call | 2 s |
| Script size | 256 KB |
| Log lines | 200 per run |
| XML document for XPath | 8 MiB |
| Call depth | 1 024 nested calls |
| Executed steps per case | 10 000, jumps included |

Scripts cannot read or write files, open network connections, start timers (`setTimeout` does not exist), load modules (`require`, `import`), run other programs, or reach the rest of SoapDeck. They only see the response, the variables and the helpers in this guide. This keeps a project from someone else safe to run: a script can make a test fail, but it cannot touch your computer.

A script that runs too long is stopped and reported as `the script ran longer than 5s`. Stopping a suite run stops its scripts at once.

## Error messages

| Message | Cause and fix |
|---|---|
| `ReferenceError: totl is not defined at line 3:5` | A typo, or a variable used before `const`/`let`. The line and column point at it |
| `TypeError: Cannot read property 'xpath' of undefined or null at line 1:10` | `previous` or `responseOf(...)` is `null`: no response yet, or the step name is wrong |
| `syntax error: SyntaxError: Unexpected token …` | Unbalanced brackets or quotes. The position may be one line after the real mistake |
| `xpath("//["): xpath: Error: …` | The XPath expression is not valid |
| `previous is not available here: in a Script assertion, use response` | Assertions see `response`; steps see `previous` |
| `gotoStep() only works in Script steps` | Use a Script step, or **Conditional goto** |
| `gotoStep(): this case has no step named "Done"` | Check the step name (as shown in the list) or use its id |
| `the script ran longer than 5s` | An endless loop, or a slow loop over a large response. Raise the step's time limit or simplify |
| `the script is empty` | Write some code, or delete the step or assertion |
| `expected "28", got "28.00"` | `assert.equal` compares text. Convert both sides with `Number(...)` to compare numbers |

## Cookbook

### The total equals the sum of the lines

<!-- check: assertion -->
```js
let sum = 0;
for (const i of [1, 2]) sum += Number(response.xpath(`(//*:Line)[${i}]/@qty`)) * Number(response.xpath(`(//*:Line)[${i}]/@price`));
assert.equal(sum.toFixed(2), response.xpath('//*:Total'), 'total');
```

For any number of lines, read the attributes into arrays and walk them together:

<!-- check: assertion -->
```js
const qty = response.xpathAll('//*:Line/@qty').map(Number);
const price = response.xpathAll('//*:Line/@price').map(Number);
const sum = qty.reduce((acc, q, i) => acc + q * price[i], 0);
assert.equal(sum.toFixed(2), response.xpath('//*:Total'), 'total');
```

### Every item passes a check

<!-- check: assertion -->
```js
const bad = response.xpathAll('//*:Line/@sku').filter(sku => !/^[A-Z]{2}-\d+$/.test(sku));
assert(bad.length === 0, 'malformed SKUs: ' + bad.join(', '));
```

### No duplicate values

<!-- check: assertion -->
```js
const skus = response.xpathAll('//*:Line/@sku');
const dupes = skus.filter((s, i) => skus.indexOf(s) !== i);
assert(dupes.length === 0, 'duplicate SKUs: ' + dupes.join(', '));
```

### Save a token from a login response

After a request step named **Login** that returns `<Token>…</Token>`:

<!-- check: step response=login -->
```js
const token = responseOf('Login').xpath('//*:Token');
assert(token, 'the login response has no token');
vars.token = token;
```

Later requests use `${token}`, for example in an `Authorization: Bearer ${token}` header. An **extraction** on the Login step does the same without a script; use the script when you also want to validate the token.

### Compare two responses

<!-- check: step -->
```js
const before = responseOf('Get order');
const after = previous;
assert.equal(after.xpath('//*:Total'), before.xpath('//*:Total'), 'total changed after update');
```

### Check expected values from a CSV row

With the case's **Data-driven** CSV set to:

```text
orderId,expectedStatus
A-1001,SHIPPED
A-1002,OPEN
```

a Script assertion on the request compares each row with its response:

<!-- check: assertion vars="orderId=A-1001,expectedStatus=SHIPPED" -->
```js
assert.equal(response.xpath('//*:Order/@status'), vars.expectedStatus, `status of ${vars.orderId}`);
```

### Build values for the next request

<!-- check: setup -->
```js
const inAWeek = new Date(Date.now() + 7 * 864e5);
vars.deliveryDate = inAWeek.toISOString().slice(0, 10);    // 2026-12-27
vars.reference = 'TEST-' + util.randomInt(100000, 999999);
vars.requestId = util.uuid();
```

### Sign a request with an HMAC

Some services want a signature header over a timestamp and nonce. In setup or a script step before the request:

<!-- check: setup vars="apiSecret=s3cret" -->
```js
vars.timestamp = util.now();
vars.nonce = util.uuid();
vars.signature = util.hexToBase64(util.hmacSha256(vars.apiSecret, vars.timestamp + vars.nonce));
```

Then add headers `X-Timestamp: ${timestamp}`, `X-Nonce: ${nonce}` and `X-Signature: ${signature}` to the request. Keep `apiSecret` in an environment variable, not in the script. For WS-Security UsernameToken digests, signatures and encryption, use the request's **WS-Security** tab instead.

### Response time and headers

<!-- check: assertion -->
```js
assert(response.timeMs < 2000, `slow response: ${response.timeMs} ms`);
assert.contains(response.header('Content-Type'), 'charset=utf-8');
```

### Keep a piece of XML for later

<!-- check: step -->
```js
vars.firstLine = previous.xpath('(//*:Line)[1]/@sku') + ';' + previous.xpath('(//*:Line)[1]/@qty');
const [sku, qty] = vars.firstLine.split(';');
assert.equal(sku, 'BK-1');
```

To insert a whole element into a later request, use an extraction with **XML subtree** and the step's **Insert** option, which keeps namespaces intact.

### Fail with context

A failure message is all you see in CI. Put the values in it:

<!-- check: assertion -->
```js
const status = response.xpath('//*:Order/@status');
if (!['OPEN', 'SHIPPED'].includes(status)) fail(`order ${response.xpath('//*:Order/@id')} has unexpected status ${status}`);
```

## Mock dispatch scripts

A mock service operation set to **JavaScript → name** dispatch runs a smaller kind of script for each incoming request. It returns the **name of the response** to send. Two names are available:

| Name | What it is |
|---|---|
| `body` | The incoming request as a string |
| `xpath(expr)` | The first match in the request, as text (`""` when nothing matches) |

```js
const qty = Number(xpath('//*:Quantity'));
if (xpath('//*:SKU') === 'OUT-1') return 'OutOfStock';
return qty > 100 ? 'NeedsApproval' : 'Accepted';
```

If the returned name matches no response, the operation's default response is sent. Dispatch scripts have none of the other helpers in this guide, no variables, and a two-second limit.

## Moving from SoapUI Groovy

SoapDeck does not run Groovy. When you import a SoapUI project:

- a **Groovy script step** becomes a disabled **Script step** with the original Groovy kept in a comment at the top and `fail('Not ported from Groovy yet')` below it;
- a **Script Assertion** becomes a **JavaScript** assertion in the same form, so it fails until ported instead of passing silently;
- case **setup** and **teardown** scripts arrive as comments with a `log` line.

The import warnings list each one. Port them using this table, then enable the step.

| SoapUI Groovy | SoapDeck JavaScript |
|---|---|
| `context.expand('${#TestCase#orderId}')` | `vars.orderId` |
| `testRunner.testCase.setPropertyValue('orderId', id)` | `vars.orderId = id` |
| `testRunner.testCase.testSuite.project.getPropertyValue('x')` | `vars.x` (project properties import as environment variables) |
| `messageExchange.responseContent` | `response.body` |
| `messageExchange.responseHeaders['X-Id']` | `response.header('X-Id')` |
| `messageExchange.timeTaken` | `response.timeMs` |
| `context.expand('${Properties#orderId}')` (a Properties step) | `vars.orderId` |
| `return id`, read as `${Make id#result}` | `vars['Make_id_result'] = id` (the import warning gives the name) |
| `context.expand('${Get order#Response}')` | `responseOf('Get order').body` |
| `def holder = groovyUtils.getXmlHolder(messageExchange.responseContent); holder['//ns:Total']` | `response.xpath('//*:Total')` |
| `holder.getNodeValues('//ns:Line/@sku')` | `response.xpathAll('//*:Line/@sku')` |
| `new XmlSlurper().parseText(xml).Order.Total.text()` | `xml.xpath(text, '//*:Order/*:Total')` |
| `assert total == '28.00'` | `assert.equal(total, '28.00')` |
| `assert total.toBigDecimal() > 0` | `assert(Number(total) > 0)` |
| `log.info "total: $total"` | `log('total:', total)` or `` log(`total: ${total}`) `` |
| `testRunner.fail('message')` | `fail('message')` |
| `testRunner.gotoStepByName('Done')` | `gotoStep('Done')` |
| `testRunner.status` in teardown | `testCase.status` |
| `Thread.sleep(2000)` | A **Delay** step |
| `testRunner.runTestStepByName('Login')` | Order the steps, or use a **Run test case** step |
| `java.util.UUID.randomUUID().toString()` | `util.uuid()` |
| `new Date().format("yyyy-MM-dd")` | `util.now().slice(0, 10)` |
| `'text'.bytes.encodeBase64().toString()` | `util.base64Encode('text')` |
| `'text'.digest('SHA-256')` | `util.sha256('text')` |

Groovy that reads files, queries databases, calls other HTTP services or uses Java libraries has no equivalent in a script. Typical replacements:

- **Test data from a file**: paste it into the case's **Data-driven** CSV.
- **A database check**: expose the check through a service and call it as a request step, or run it in your CI job next to `soapdeck test`.
- **An extra HTTP call**: add it as a request step (SoapDeck also sends raw requests without a WSDL).

## Scripts in project folders, CI, MCP and load tests

**Project folders.** When a project is saved to a folder for git, each script step and each setup or teardown script is written to its own file under `scripts/`, named after the suite, case and step, for example `scripts/smoke-create-order-check-total.js`. `soapdeck.json` refers to it with `"scriptFile"`. You can edit these files in any editor; SoapDeck notices the change and offers to reload. Script assertions stay inline in `soapdeck.json` because they are usually a few lines.

**Command line.** `soapdeck test` runs scripts exactly like the app. Log lines are printed under their step, and failures show the script's message:

```text
▸ Count up to 46
  ✔ Setup script                                 4 ms
      │ starting at 40
  ✔ Add                                        167 ms  HTTP 200
  ✔ Next number                                 54 ms
      │ a = 40 sum = 42
```

In JUnit reports, failures carry the message, and log lines go into `<system-out>` of their test case.

**MCP.** The `send_request` and `run_suite` tools of `soapdeck mcp` evaluate Script assertions and run script steps the same way.

**Load tests.** Script assertions run on every response when **Assertions** is ticked. A script costs about 0.15 ms of CPU, plus about 2 ms per XPath call. At high request rates, prefer a few XPath calls per script, or the built-in XPath assertion for single values.
