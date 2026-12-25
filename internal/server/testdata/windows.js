'use strict';
// The steps of TestE2ETwoWindows, see ui.js. The page is one window; the other one is played by requests to the API.
(() => {
  const { sleep, q, until, assert, click, type, treeNode, step, run } = UI;
  const headers = () => ({ 'X-SoapDeck-Token': TOKEN, 'Content-Type': 'application/json' });
  const stored = async () => { const r = await fetch('/api/workspace', { headers: headers() }); return [await r.json(), r.headers.get('X-SoapDeck-Rev')]; };
  async function other(change) { // the other window: loads, changes and saves
    const [w, rev] = await stored(); change(w);
    const r = await fetch('/api/workspace', { method: 'PUT', headers: { ...headers(), 'If-Match': `"${rev}"` }, body: JSON.stringify(w) });
    assert(r.ok, 'the other window could not save: ' + r.status);
  }
  const req = (w, id) => w.projects.flatMap(p => p.requests).find(r => r.id === id);
  const settled = async () => { await flushSave(); await sleep(50); };
  const focus = () => dispatchEvent(new Event('focus'));

  step('changes in different places are both kept', async () => {
    await until(() => treeNode('One'), 'the project');
    click(treeNode('First')); await until(() => q('#ep'), 'the editor');
    type(q('#ep'), 'http://here/'); const mine = req(ws, 'r1');
    await other(w => { req(w, 'r2').body = '<theirs/>'; w.projects[0].requests.push({ id: 'r3', name: 'Third', body: '<c/>' }); w.envs[0].vars.b = '2'; w.projects.push({ id: 'p2', name: 'Two', raw: true, requests: [] }); });
    await settled();
    const [w] = await stored();
    assert(req(w, 'r1').endpoint === 'http://here/', 'the change made here is gone');
    assert(req(w, 'r2').body === '<theirs/>' && req(w, 'r3') && w.envs[0].vars.b === '2' && w.projects.length === 2, 'the changes of the other window are gone: ' + JSON.stringify(w));
    assert(treeNode('Third') && treeNode('Two'), 'they are not shown');
    assert(req(ws, 'r1') === mine && q('#ep').value === 'http://here/', 'the open editor lost its request');
  });

  step('a window without changes takes over those of the other', async () => {
    await other(w => { req(w, 'r1').endpoint = 'http://there/'; w.projects[0].requests = w.projects[0].requests.filter(r => r.id !== 'r3'); w.activeEnv = 'e2'; });
    const [, rev] = await stored();
    focus();
    await until(() => q('#ep').value === 'http://there/', 'the new address in the open editor');
    assert(!treeNode('Third'), 'a deleted request is still shown');
    assert(ws.activeEnv === 'e1', 'the other window switched the environment here');
    await sleep(600);
    assert((await stored())[1] === rev, 'taking over changes caused a save'); // two windows would answer each other for ever
    type(q('#ep'), 'http://again/'); await settled();
    assert(req((await stored())[0], 'r1').endpoint === 'http://again/', 'the next change is not saved');
  });

  step('one request changed in both windows is kept twice', async () => {
    type(q('#ep'), 'http://mine/');
    await other(w => { req(w, 'r1').endpoint = 'http://yours/'; });
    await settled();
    const [w] = await stored(), names = w.projects[0].requests.map(r => r.name + ' ' + r.endpoint);
    assert(names.includes('First http://mine/') && names.includes('First (other window) http://yours/'), names.join());
    assert(new Set(w.projects[0].requests.map(r => r.id)).size === w.projects[0].requests.length, 'two requests have one id');
    assert(/Both versions are kept: One › First \(other window\)/.test(q('#toast').textContent), q('#toast').textContent);
    // other values: the one of this window, with a message
    ws.envs[0].vars.a = 'mine'; save();
    await other(w2 => { w2.envs[0].vars.a = 'theirs'; w2.envs[0].vars.c = '3'; });
    await settled();
    const v = (await stored())[0].envs[0].vars;
    assert(v.a === 'mine' && v.c === '3' && /version is kept: Dev › a/.test(q('#toast').textContent), JSON.stringify(v) + q('#toast').textContent);
  });

  step('saves that overlap, and an answer that gets lost, are no conflict', async () => {
    const [, before] = await stored(); let puts = 0;
    const real = window.fetch;
    window.fetch = async (u, o) => {
      const r = await real(u, o);
      if (o && /^P(UT|ATCH)$/.test(o.method) && !puts++) throw new TypeError('connection lost'); // stored, but the page does not know
      return r;
    };
    try {
      req(ws, 'r1').body = '<v1/>'; await flushSave().then(() => assert(false, 'no error'), () => { });
      req(ws, 'r1').body = '<v2/>'; const a = flushSave(); req(ws, 'r1').body = '<v3/>'; const b = flushSave();
      await a; await b;
      req(ws, 'r1').body = '<v4/>'; const c = flushSave(); saveTimer = 1; req(ws, 'r1').body = '<v5/>'; flushPending(); // the page closes during a save
      await c.catch(() => { }); await sleep(300);
    } finally { window.fetch = real; }
    const [w, after] = await stored();
    assert(before !== after && req(w, 'r1').body === '<v5/>', 'stored: ' + req(w, 'r1').body);
    assert(w.projects[0].requests.filter(r => /other window/.test(r.name)).length === 1, 'a copy was made without a conflict');
    await settled();
  });

  step('a save sends only what changed, and stores the same as a save of everything', async () => {
    const real = window.fetch, sent = [];
    window.fetch = (u, o) => { if (/api.workspace$/.test(u) && o && o.body) sent.push([o.method, o.body.length]); return real(u, o); };
    try {
      const big = { id: 'big', name: 'Big', raw: true, requests: [], suites: [{ id: 'bs', name: 'S', cases: [] }] };
      for (let i = 0; i < 40; i++) big.requests.push({ id: 'b' + i, name: 'R' + i, body: 'x'.repeat(5000) });
      ws.projects.push(big); await settled(); sent.length = 0;
      big.requests[7].name = 'renamed'; await settled();
      assert(sent.length === 1 && sent[0][0] === 'PATCH' && sent[0][1] < 9000, 'sent ' + JSON.stringify(sent));
      let seed = 7; const rnd = n => (seed = seed * 16807 % 2147483647) % n; // the same changes in every run
      const pick = l => l[rnd(l.length)];
      const changes = [
        () => { const p = pick(ws.projects); if (p.requests.length) pick(p.requests).body = 'b' + rnd(1e6); },
        () => { pick(ws.projects).requests.splice(rnd(3), 0, { id: uid(), name: 'new "\u2028' + rnd(1e6), body: 'ž' }); },
        () => { const p = pick(ws.projects); p.requests.splice(rnd(p.requests.length + 1), 1); },
        () => { const p = pick(ws.projects); p.requests.reverse(); },
        () => { pick(ws.projects).name = 'P' + rnd(1e6); },
        () => { ws.projects.reverse(); },
        () => { ws.projects.push({ id: uid(), name: 'N', raw: true, requests: [{ id: uid(), name: 'x', body: '' }] }); },
        () => { if (ws.projects.length > 2) ws.projects.splice(rnd(ws.projects.length), 1); },
        () => { ws.envs[0].vars['v' + rnd(5)] = String(rnd(1e6)); },
        () => { const a = pick(ws.projects), b = pick(ws.projects); if (a !== b && a.requests.length) b.requests.push(a.requests.pop()); },
      ];
      const sorted = v => JSON.stringify(v, (k, x) => x && typeof x === 'object' && !Array.isArray(x) ? Object.fromEntries(Object.entries(x).sort(([a], [b]) => a < b ? -1 : 1)) : x);
      for (let i = 0; i < 60; i++) {
        for (let n = rnd(4); n >= 0; n--) pick(changes)();
        const want = sorted(ws);
        if (i % 7 === 3) { // the answer to a save gets lost, and what it changed is changed back
          const again = window.fetch; window.fetch = async (u, o) => { const r = await again(u, o); if (o && o.body) throw new TypeError('lost'); return r; };
          const p = ws.projects[0], name = p.name; p.name = 'for a moment'; await flushSave().catch(() => { }); p.name = name; window.fetch = again;
        }
        await flushSave();
        const got = sorted((await stored())[0]);
        assert(got === want, `round ${i}: stored ${got.length} characters instead of ${want.length}`);
      }
      assert(sent.every(([m]) => m === 'PATCH'), 'something was saved as a whole');
      ws.projects[0].requests.push({ id: 'twice', body: 'a' }, { id: 'twice', body: 'b' }); // cannot be told apart
      await flushSave().catch(() => { }); assert(sent.at(-1)[0] === 'PUT', 'ids that are not unique');
      ws.projects[0].requests = ws.projects[0].requests.filter(r => r.id !== 'twice'); await settled();
    } finally { window.fetch = real; }
  });

  step('an edit right before the window closes is kept, also in a large project', async () => {
    const p = { id: 'large', name: 'Large', raw: true, requests: [{ id: 'l1', name: 'A', body: 'x'.repeat(200000) }, { id: 'l2', name: 'B', body: 'b' }] };
    ws.projects.push(p); await settled();
    p.requests[1].body = 'last words'; save(); flushPending();
    await until(async () => req((await stored())[0], 'l2').body === 'last words', 'the edit to be stored');
    await settled(); // the page lives on: no conflict with its own save
    assert(!(await stored())[0].projects.some(x => x.requests.some(r => /other window/.test(r.name))), 'a copy was made');
    // a change that is too long for a page that closes: the user is asked to stay until it is saved
    const closing = () => { const e = new Event('beforeunload', { cancelable: true }); dispatchEvent(e); return e.defaultPrevented; };
    assert(!closing(), 'asked although everything is saved');
    p.requests[1].body = 'more'; save(); assert(!closing(), 'asked for a short change');
    p.requests[0].body = 'ž'.repeat(40000); save(); assert(closing(), 'not asked');
    await until(async () => req((await stored())[0], 'l1').body === p.requests[0].body, 'the long change to be stored');
    await settled(); assert(!closing(), 'asked again');
  });

  step('merging', async () => {
    const m = (base, mine, theirs) => { const kept = [], copies = [], c = x => JSON.parse(JSON.stringify(x)); const out = merge3(c(base), c(mine), c(theirs), [], kept, copies); return JSON.stringify([out, kept, copies]); };
    const eq = (got, want, what) => assert(got === JSON.stringify(want), `${what}: ${got}`);
    const l = (...ids) => ids.map(id => ({ id, v: 1 }));
    eq(m({ l: l('a', 'b', 'c') }, { l: l('c', 'a', 'b') }, { l: l('a', 'b', 'c', 'd') }), [{ l: l('c', 'd', 'a', 'b') }, [], []], 'moved here, added there');
    eq(m({ l: l('a', 'b') }, { l: l('a', 'x', 'b') }, { l: l('b', 'a') }), [{ l: l('b', 'a', 'x') }, [], []], 'added here, moved there');
    eq(m({ l: l('a', 'b') }, { l: l('a') }, { l: [{ id: 'a', v: 1 }, { id: 'b', v: 2 }] }), [{ l: [{ id: 'a', v: 1 }, { id: 'b', v: 2 }] }, [], []], 'deleted here, changed there');
    eq(m({ l: l('a', 'b') }, { l: l('a') }, { l: l('a', 'b') }), [{ l: l('a') }, [], []], 'deleted here');
    eq(m({ a: 1, b: 1 }, { a: 1 }, { a: 2, b: 1 }), [{ a: 2 }, [], []], 'field deleted here');
    eq(m({ h: [{ k: 'x' }] }, { h: [{ k: 'x' }, { k: 'y' }] }, { h: [] }), [{ h: [{ k: 'x' }, { k: 'y' }] }, ['h'], []], 'a list without ids');
    eq(m({ l: l('a') }, { l: [...l('a'), ...l('a')] }, { l: [] }), [{ l: [...l('a'), ...l('a')] }, ['l'], []], 'ids that are not unique');
    eq(m({}, JSON.parse('{"a":1}'), JSON.parse('{"__proto__":{"evil":1},"b":2}')), [{ a: 1, b: 2 }, [], []], '__proto__');
    assert(({}).evil === undefined, 'the prototype was changed');
  });

  run();
})();
