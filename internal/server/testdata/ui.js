'use strict';
// Test-only helpers for the browser tests in e2e_test.go, injected into the page before the steps of a test. The steps
// drive the UI like a user (clicks, typing); run() posts { pass, fail, console } to /e2e/result. Each step runs on its
// own; a failing step does not stop the rest.
window.UI = (() => {
  const C = window.E2E, res = { pass: [], fail: [], console: [] };
  window.addEventListener('error', e => res.console.push(String(e.message || e)));
  window.addEventListener('unhandledrejection', e => res.console.push('unhandled rejection: ' + (e.reason && e.reason.message || e.reason)));
  document.addEventListener('securitypolicyviolation', e => res.console.push(`blocked by the content policy: ${e.violatedDirective} ${e.blockedURI}`));
  const sleep = ms => new Promise(r => setTimeout(r, ms));
  const q = (s, root = document) => root.querySelector(s);
  const qa = (s, root = document) => [...root.querySelectorAll(s)];
  async function until(fn, what, ms = 8000) {
    const t0 = Date.now();
    for (;;) {
      let v; try { v = await fn(); } catch { v = null; }
      if (v) return v;
      if (Date.now() - t0 > ms) throw new Error('timed out waiting for ' + what);
      await sleep(50);
    }
  }
  const assert = (c, msg) => { if (!c) throw new Error(msg); };
  const click = el => { assert(el, 'element to click is missing'); el.click(); };
  const type = (el, v) => { el.value = v; el.dispatchEvent(new Event('input', { bubbles: true })); el.dispatchEvent(new Event('change', { bubbles: true })); };
  const treeNode = (text, nth = 0) => qa('#tree .node').filter(n => n.querySelector('.t').textContent.trim().startsWith(text))[nth];
  const button = (text, root = document) => qa('button', root).find(b => b.textContent.trim().startsWith(text));
  const pill = () => q('#respane .strip .pill');
  const setEndpoint = path => type(q('#ep'), C.soap + path);
  async function send(expect) {
    click(q('#send'));
    return until(() => !q('#send').disabled && pill() && (!expect || pill().textContent.includes(expect)) && pill(), 'a response' + (expect ? ' "' + expect + '"' : ''));
  }
  const steps = [];
  const step = (name, fn) => steps.push([name, fn]);
  async function run() {
    for (const [name, fn] of steps) {
      try { await fn(); res.pass.push(name); }
      catch (e) { res.fail.push({ Name: name, Err: String(e && e.message || e) }); if (q('#modal:not(.hidden)')) closeModal(); }
    }
    await fetch('/e2e/result', { method: 'POST', body: JSON.stringify(res) });
  }
  return { C, res, sleep, q, qa, until, assert, click, type, treeNode, button, pill, setEndpoint, send, step, run };
})();
