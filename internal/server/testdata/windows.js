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
      if (o && o.method === 'PUT' && !puts++) throw new TypeError('connection lost'); // stored, but the page does not know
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
