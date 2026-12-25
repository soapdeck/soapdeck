'use strict';
// The steps of TestE2EInterface, see ui.js.
(() => {
  const { sleep, q, qa, until, assert, click, step, run } = UI;
  const eq = (a, b, what) => assert(JSON.stringify(a) === JSON.stringify(b), `${what}: ${JSON.stringify(a)} instead of ${JSON.stringify(b)}`);
  const p = () => ws.projects.find(x => x.id === 'p');

  step('curl commands from every shell are read', async () => {
    await until(() => q('#tree .node'), 'the workspace');
    const B = `<a b="c">it's 100% & $5 é\\n!</a>`;
    // body, headers and address as each tool writes them
    for (const [name, cmd] of Object.entries({
      'quotes of sh': `curl 'http://h/x' -H 'X-A: 1' -d '<a b="c">it'\\''s 100% & $5 é\\n!</a>'`,
      'Chrome for bash': `curl 'http://h/x' \\\n  -H 'X-A: 1' \\\n  --data-raw $'<a b="c">it\\'s 100% & $5 \\u00e9\\\\n\\u0021</a>' \\\n  --insecure`,
      'bytes': `curl http://h/x -H 'X-A: 1' -d $'<a b="c">it\\x27s 100% & $5 \\xc3\\xa9\\\\n\\41</a>'`,
      'Chrome for cmd': `curl ^"http://h/x^" ^\n  -H ^"X-A: 1^" ^\n  --data-raw ^"^<a b=^\\^"c^\\^"^>it's 100^% ^& ^$5 é\\n^!^</a^>^"`,
      'cmd with Windows line ends': `curl "http://h/x" ^\r\n  -H "X-A: 1" ^\r\n  -d "<a b=""c"">it's 100% & $5 é\\n!</a>"`,
      'PowerShell': "curl.exe 'http://h/x' `\n  -H 'X-A: 1' `\n  -d '<a b=\"c\">it''s 100% & $5 é\\n!</a>'",
      'no spaces': `$ curl -sSXPOST -H'X-A: 1' -d'<a b="c">it'"'"'s 100% & $5 é\\n!</a>' h/x | xmllint --format -`,
      'joined and cut': `/usr/bin/curl --request=POST --url http://h/x --header='X-A: 1' --data='<a b="c">it'"'s 100% & "'$5 é\\n!</a>' > out.xml\ncurl http://other/`,
      'here document': `curl -X POST 'http://h/x' \\\n  -H 'X-A: 1' \\\n  --data-binary @- <<'SOAP'\n${B}\nSOAP`,
    })) {
      const r = parseCurl(cmd);
      eq([r.endpoint, r.body, r.headers], ['http://h/x', B, [{ k: 'X-A', v: '1' }]], name);
    }
    let r = parseCurl(`curl example.com:8080/svc -b 'a=1; b=2' -A Me -H 'Accept-Encoding: gzip, br' -H 'Content-Length: 9' -H 'X-Empty:' -u 'DOM\\me:p:w' --ntlm -m 7.5 --cacert ca.pem -k -d @body.xml`);
    eq([r.endpoint, r.headers, r.auth, r.timeoutSec, r.body], ['http://example.com:8080/svc', [{ k: 'Cookie', v: 'a=1; b=2' }, { k: 'User-Agent', v: 'Me' }], { type: 'ntlm', username: 'DOM\\me', password: 'p:w' }, 8, ''], 'options');
    assert(r.notes.length === 3 && /body\.xml/.test(r.notes.join()), 'notes: ' + r.notes);
    r = parseCurl('curl "$BASE/x" -H "Authorization: Bearer $TOKEN" -d "<a>${WHO} \\$5</a>"');
    eq([r.endpoint, r.auth, r.body], ['${BASE}/x', { type: 'bearer', token: '${TOKEN}' }, '<a>${WHO} $5</a>'], 'variables');
    assert(/BASE, TOKEN, WHO/.test(r.notes.join()), 'notes: ' + r.notes);
    r = parseCurl(`curl http://h/ -d a -d b --data-raw @c -H 'SOAPAction: "urn:x"' -H 'Content-Type: application/soap+xml; action="y"'`);
    eq([r.body, r.action, r.soapVersion], ['a&b&@c', 'y', '1.2'], 'several bodies');
    for (const bad of ['', 'hello there', 'curl', 'curl -d', "curl '", 'curl "', "curl $'", 'curl \\', 'curl ^', 'curl ^"', 'curl -H', '<<', "curl <<'E'"]) {
      let failed = false; try { parseCurl(bad); } catch { failed = true; } assert(failed, 'took ' + bad);
    }
    const long = "curl http://h/ -d '" + '<a>\\n</a>'.repeat(100000) + "'"; const t = performance.now(); eq(parseCurl(long).body.length, 900000, 'long'); assert(performance.now() - t < 3000, 'slow: ' + (performance.now() - t));
  });

  step('the curl code SoapDeck writes comes back as it was', async () => {
    for (const body of ['<a b="c">\n  it\'s $HOME `x` \\ é\n</a>', 'SOAP\nSOAP\n<a/>']) for (const auth of [{ type: 'basic', username: "o'x", password: 'p"w' }, { type: 'bearer', token: 't' }, { type: 'none' }]) {
      const code = await api('codegen', { body: { lang: 'curl', inlineSecrets: true, request: { endpoint: 'http://h/x?a=1&b=2', soapVersion: '1.1', action: 'urn:a', body, headers: { 'X-A': "it's" }, auth, timeoutSec: 9 } } });
      const r = parseCurl(code.code);
      eq([r.endpoint, r.body, r.action, r.headers, r.timeoutSec], ['http://h/x?a=1&b=2', body, 'urn:a', [{ k: 'X-A', v: "it's" }], 9], code.code);
      if (auth.type === 'none') eq(r.auth, null, 'auth'); else for (const k in auth) eq(r.auth[k], auth[k], 'auth ' + k);
    }
  });

  step('a WSDL is recognised after a long comment', async () => {
    const f = (...parts) => new File(parts, 'a.wsdl'), long = '<!--' + ' licence >'.repeat(5000) + '-->';
    for (const [want, file] of [['definitions', f('\ufeff<?xml version="1.0"?>\n', long, long, '<wsdl:definitions name="x"/>')], ['definitions', f('<!DOCTYPE x>', '<definitions>')], ['schema', f(long, '<xs:schema><!-- <definitions > --><xs:element name="description" />')],
      ['definitions', f(new Uint8Array([0xff, 0xfe, ...new Uint8Array(new Uint16Array([...('<!--' + 'x'.repeat(20000) + '--><definitions>')].map(c => c.charCodeAt(0))).buffer)]))], ['', f('<!-- never closed')], ['', f('')], ['', f('text')]]) eq(await rootName(file), want, 'root');
  });

  step('a load test without errors says 0, and stopping it keeps the results', async () => {
    const r = p().requests.find(x => x.id === 'ok'); r.load = { users: 2, durationSec: 60, thinkMs: 5 };
    openLoad(r); click(q('#lrun')); await until(() => loadSt.ok.run.series.length > 0, 'the first second');
    const cards = qa('.mcard').map(c => c.textContent); assert(cards.some(c => /^Errors0 \(0\.00%\)$/.test(c)), 'cards: ' + cards);
    click(q('#lstop')); await until(() => !loadSt.ok.run.running, 'the end');
    const run = loadSt.ok.run; assert(run.result && run.result.stopped && run.result.requests > 0 && !run.error, JSON.stringify(run.result) + run.error);
    assert(/Stopped early/.test(q('#lout').textContent) && /Throughput/.test(q('#lout').textContent), q('#lout').textContent);
  });

  step('stopping a suite keeps its results and the JUnit file', async () => {
    openSuite('s'); click(await until(() => q('#srun'), 'the button')); await until(() => (suiteSt.s.run.cases[0]?.steps.length || 0) > 0, 'the first step');
    const t = performance.now(); click(q('#sstop')); await until(() => !suiteSt.s.run.running, 'the end');
    const run = suiteSt.s.run; assert(performance.now() - t < 3000, 'slow');
    assert(run.summary && run.summary.stopped && run.summary.passed === 1 && run.summary.errors === 1 && run.summary.skipped === 1 && /<testsuite/.test(run.junit), JSON.stringify(run.summary));
    assert(!q('#sjun').disabled && /Stopped early/.test(q('#sres').textContent) && !run.error, q('#sres').textContent);
    assert(run.cases[0].steps[1].error === 'stopped before it was done', run.cases[0].steps[1].error);
  });

  step('Stop right after Start ends the run', async () => {
    const save = window.flushSave, was = window.fetch, calls = []; let go, early = true; const gate = new Promise(ok => go = ok);
    window.flushSave = async () => { await gate; return save(); };
    window.fetch = (u, o) => { calls.push(String(u)); return /run\/stop/.test(u) && early ? (early = false, Promise.resolve(Response.json({ stopped: false }))) : was(u, o); };
    const stop = async () => { openLoad(p().requests.find(x => x.id === 'ok')); click(q('#lrun')); click(await until(() => q('#lstop'), 'the button')); };
    try {
      await stop(); await sleep(200); go(); await until(() => !loadSt.ok.run.running, 'the end');
      assert(!loadSt.ok.run.total && !loadSt.ok.run.series.length, 'it ran while the workspace was being saved: ' + loadSt.ok.run.total);
      window.flushSave = async () => {}; // the request is on its way, but the server does not know the run yet
      const t = performance.now(); await stop(); await until(() => !loadSt.ok.run.running, 'the end'); assert(!early && performance.now() - t < 3000, 'slow: ' + calls);
      assert(loadSt.ok.run.result && loadSt.ok.run.result.stopped, 'the results are gone: ' + JSON.stringify(loadSt.ok.run));
    } finally { window.fetch = was; window.flushSave = save; }
  });

  step('a fault from the history says what it is', async () => {
    const { p: pr, r } = findReq('fault'); openReq('fault'); await send(pr, r); await until(() => results.fault?.response?.fault, 'the fault'); await sleep(100);
    const list = await api('history?request=fault'); results.fault = null;
    showHistory('fault'); click(await until(() => q('#modalCard .hname'), 'the entry')); click(await until(() => q('#hresp'), 'the button'));
    const x = results.fault.response; eq([x.fault.code, x.fault.reason], ['s:Client', 'No such order'], 'fault'); assert(list.length === 1, 'entries');
    assert(/s:Client.*No such order/.test(q('#respane').textContent), q('#respane').textContent);
  });

  run();
})();
