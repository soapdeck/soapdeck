'use strict';
let TOKEN = ''; // for the API, see unlock()
const $ = (s, r = document) => r.querySelector(s);
const esc = s => String(s ?? '').replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
const uid = () => Math.random().toString(36).slice(2, 10);

async function api(path, opts = {}) {
  const r = await fetch('/api/' + path, {
    method: opts.method || (opts.body ? 'POST' : 'GET'),
    headers: { 'X-SoapDeck-Token': TOKEN, 'Content-Type': 'application/json', ...opts.headers },
    body: typeof opts.body === 'string' ? opts.body : opts.body ? JSON.stringify(opts.body) : undefined,
    signal: opts.signal,
  });
  if (opts.onResponse) opts.onResponse(r);
  if (r.status === 204) return {};
  if (r.status === 401 && !loaded) showLocked(); // once loaded, the page stays usable, so that work can be copied out of it
  const j = await r.json().catch(e => { if (r.ok) throw new Error('The answer from SoapDeck was cut off: ' + e.message); return {}; });
  if (!r.ok) throw Object.assign(new Error(j.error || r.statusText), { status: r.status });
  return j;
}

function toast(msg, bad, undo) {
  const t = $('#toast');
  t.textContent = msg; t.className = bad ? 'bad' : '';
  if (undo) { const b = document.createElement('button'); b.className = 'small'; b.textContent = 'Undo'; b.onclick = () => { t.className = 'hidden'; undo(); }; t.append(b); }
  clearTimeout(toast.t); toast.t = setTimeout(() => t.className = 'hidden', undo ? 10000 : bad ? 7000 : 2500);
}
// removeItem deletes item from the list that list() returns, and offers to put it back where it was. The list is asked for
// again then: the project can have been reloaded meanwhile.
function removeItem(list, item, what, after, back) {
  const l = list(), i = l.indexOf(item); if (i < 0) return;
  l.splice(i, 1); save(); after();
  toast(`Deleted ${what}`, false, () => {
    const now = list(); if (!now) return toast('It cannot be put back: its project is gone.', true);
    if (!now.some(x => x === item || (item.id && x.id === item.id))) now.splice(Math.min(i, now.length), 0, item);
    if (back) back(); save(); after();
  });
}
const quoted = s => { s = String(s || 'Unnamed'); return `“${s.length > 60 ? s.slice(0, 60) + '…' : s}”`; };

// ---------- icons (one consistent 24px stroke set) ----------
const ICONS = {
  book: '<path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H20v20H6.5a2.5 2.5 0 0 1 0-5H20"/>',
  folder: '<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>',
  move: '<path d="M5 9l-3 3 3 3M9 5l3-3 3 3M15 19l-3 3-3-3M19 9l3 3-3 3M2 12h20M12 2v20"/>',
  chevron: '<path d="m9 18 6-6-6-6"/>', search: '<circle cx="11" cy="11" r="7"/><path d="m21 21-4.3-4.3"/>', down: '<path d="m6 9 6 6 6-6"/>', x: '<path d="M18 6 6 18M6 6l12 12"/>', plus: '<path d="M5 12h14M12 5v14"/>',
  refresh: '<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>',
  edit: '<path d="M17 3a2.85 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z"/><path d="m15 5 4 4"/>',
  trash: '<path d="M3 6h18M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/>',
  sliders: '<path d="M21 4h-7M10 4H3M21 12h-9M8 12H3M21 20h-5M12 20H3M14 2v4M8 10v4M16 18v4"/>',
  lock: '<rect width="18" height="11" x="3" y="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>',
  unlock: '<rect width="18" height="11" x="3" y="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 9.9-1"/>',
  zap: '<path d="M13 2 3 14h9l-1 8 10-12h-9z"/>', send: '<path d="m22 2-7 20-4-9-9-4Z"/><path d="M22 2 11 13"/>',
  server: '<rect width="20" height="8" x="2" y="2" rx="2"/><rect width="20" height="8" x="2" y="14" rx="2"/><path d="M6 6h.01M6 18h.01"/>',
  plug: '<path d="M12 22v-5M9 8V2M15 8V2M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z"/>',
  braces: '<path d="M8 3H7a2 2 0 0 0-2 2v5a2 2 0 0 1-2 2 2 2 0 0 1 2 2v5c0 1.1.9 2 2 2h1M16 21h1a2 2 0 0 0 2-2v-5c0-1.1.9-2 2-2a2 2 0 0 1-2-2V5a2 2 0 0 0-2-2h-1"/>',
  file: '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4M10 9H8M16 13H8M16 17H8"/>',
  flask: '<path d="M10 2v7.527a2 2 0 0 1-.211.896L4.72 20.55a1 1 0 0 0 .9 1.45h12.76a1 1 0 0 0 .9-1.45l-5.069-10.127A2 2 0 0 1 14 9.527V2"/><path d="M8.5 2h7M7 16h10"/>',
  checks: '<path d="m3 17 2 2 4-4M3 7l2 2 4-4M13 6h8M13 12h8M13 18h8"/>',
  history: '<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5M12 7v5l4 2"/>',
  copy: '<rect width="14" height="14" x="8" y="8" rx="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>',
  terminal: '<path d="m4 17 6-6-6-6M12 19h8"/>', play: '<path d="M6 4v16l14-8Z"/>', stop: '<rect x="5" y="5" width="14" height="14" rx="2"/>',
  up: '<path d="m5 12 7-7 7 7M12 19V5"/>', downArrow: '<path d="M12 5v14M19 12l-7 7-7-7"/>', clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
  upload: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M17 8l-5-5-5 5M12 3v12"/>', alert: '<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3ZM12 9v4M12 17h.01"/>',
};
const icon = (n, cls = '') => `<svg class="ic ${cls}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${ICONS[n] || ''}</svg>`;

// ---------- state ----------
const DEF_SETTINGS = { userAgent: '', timeoutSec: 60, followRedirects: true, headers: [], fontSize: 13, indent: 2, prettyResponse: true, wrapResponse: false, history: true, historyKeep: 5000 };
let ws = { projects: [], profiles: [], envs: [{ id: 'default', name: 'Default', vars: {} }], activeEnv: 'default', settings: { ...DEF_SETTINGS } };
const ST = () => ws.settings || DEF_SETTINGS;
function applyUiSettings() { // editor font size
  const s = ST(); document.documentElement.style.setProperty('--fs-code', Math.min(20, Math.max(10, +s.fontSize || 13)) + 'px');
}
const models = {};      // projectId -> parsed WSDL definitions (not persisted)
const openTabs = [];    // request ids
let activeReq = null;
const results = {};     // reqId -> {response, assertions, error}
const ui = {};          // reqId -> {reqTab, resTab}
const collapsed = {};

let loaded = false; // nothing is saved before the stored workspace is here: it would be replaced by an empty one
let saveTimer;
function save() { if (!loaded) return; takeDrafts(); clearTimeout(saveTimer); saveTimer = setTimeout(() => { saveTimer = 0; storeWs().catch(e => toast('Save failed: ' + e.message, true)); }, 400); }

// ---------- several windows ----------
// Every stored workspace has a version. A save names the one it is based on and is refused if another window has saved
// since; then both sides are merged and saved again. A window without unsaved changes takes over what others saved.
let wsKnown = []; // the versions a save may replace, {rev, snap}: the one this page knows, and its own saves that got no answer yet
let wsBase = { text: '{}' }; // the snapshot of that version, to tell the changes made here from those made elsewhere
const ifMatch = () => wsKnown.map(k => `"${k.rev}"`).join(', ');
// A snapshot holds a workspace as text, project by project and request by request, so a save can send only what changed.
function snapshot(w, last) {
  const keep = (now, old) => now === old ? old : now; // equal texts are kept once
  const { projects, ...top } = w, ps = new Map();
  for (const p of projects) {
    const { requests, ...own } = p, was = last && last.ps && last.ps.get(p.id), rs = new Map();
    for (const r of requests) { if (!r.id || rs.has(r.id)) return { text: JSON.stringify(w) }; rs.set(r.id, keep(JSON.stringify(r), was && was.rs.get(r.id))); }
    if (!p.id || ps.has(p.id)) return { text: JSON.stringify(w) }; // ids that are not unique: only as a whole
    ps.set(p.id, { own: keep(JSON.stringify(own), was && was.own), rs });
  }
  return { top: JSON.stringify(top), ps };
}
const withKey = (obj, key, text) => `${obj.slice(0, -1)}${obj === '{}' ? '' : ','}${JSON.stringify(key)}:${text}}`;
const projectText = p => withKey(p.own, 'requests', `[${[...p.rs.values()].join()}]`);
const snapText = s => s.text || withKey(s.top, 'projects', `[${[...s.ps.values()].map(projectText).join()}]`);
// saveBody is what a save sends: the differences to every version that can be the stored one, or everything.
function saveBody(snap) {
  if (!snap.ps || !wsKnown.length || wsKnown.length > 5 || wsKnown.some(k => !k.snap.ps)) return { method: 'PUT', body: snapText(snap) };
  const old = wsKnown.map(k => k.snap.ps), changed = [], same = [], requests = {};
  for (const [id, p] of snap.ps) {
    const was = old.map(ps => ps.get(id)), ids = [...p.rs.keys()], own = was.every(w => w && w.own === p.own);
    const rs = [...p.rs].filter(([rid, text]) => !was.every(w => w && w.rs.get(rid) === text)).map(([, text]) => text);
    if (own && !rs.length && was.every(w => [...w.rs.keys()].join() === ids.join())) continue;
    if (own) same.push(id);
    changed.push(withKey(own ? JSON.stringify({ id }) : p.own, 'requests', `[${rs.join()}]`)); requests[id] = ids;
  }
  const rest = JSON.stringify({ projects: [...snap.ps.keys()], requests, same });
  return { method: 'PATCH', body: withKey(rest, 'workspace', withKey(snap.top, 'projects', `[${changed.join()}]`)) };
}
async function fetchWs() {
  let rev = ''; const w = await api('workspace', { onResponse: r => { rev = r.headers.get('X-SoapDeck-Rev') || ''; } });
  if (!Array.isArray(w.projects || [])) throw new Error('The answer from SoapDeck is not a workspace.');
  w.projects = (w.projects || []).map(p => ({ requests: [], ...p })); w.settings = { ...DEF_SETTINGS, ...(w.settings || {}) }; w.profiles = w.profiles || [];
  if (!w.envs || !w.envs.length) w.envs = [{ id: 'default', name: 'Default', vars: {} }];
  if (!w.workspaces || !w.workspaces.length) w.workspaces = [{ id: 'default', name: 'Default' }];
  wsBase = snapshot(w); wsKnown = [{ rev, snap: wsBase }];
  return w;
}
function pickActive() { // a workspace and an environment that exist
  if (!ws.workspaces.find(x => x.id === ws.activeWorkspace)) ws.activeWorkspace = ws.workspaces[0].id;
  if (!visEnvs().length) ws.envs.unshift({ id: uid(), name: 'Default', vars: {} });
  if (!visEnvs().find(e => e.id === ws.activeEnv)) ws.activeEnv = visEnvs()[0].id;
}
let storing = Promise.resolve(), storesWaiting = 0;
function storeWs() { // one save at a time, each with the newest state
  storesWaiting++;
  const run = storing.then(async () => {
    try {
      for (let i = 0; ; i++) {
        const snap = snapshot(ws, wsBase), save = saveBody(snap), rev = uid() + uid(), from = ifMatch();
        wsKnown.push({ rev, snap }); // until the answer is here, either version can be the stored one
        try {
          await api('workspace', { ...save, headers: { 'If-Match': from, 'X-SoapDeck-Rev': rev } });
          wsKnown = [{ rev, snap }]; wsBase = snap; return;
        } catch (e) {
          if (e.status !== 409 || i > 4) throw e;
          await mergeWs();
        }
      }
    } finally { storesWaiting--; }
  });
  storing = run.catch(() => { });
  return run;
}
function followWs(rev) { // rev is the stored version, if the server knows
  const known = () => rev === null || wsKnown.some(k => k.rev === rev);
  if (!loaded || known() || saveTimer || storesWaiting) return; // a save finds out by itself
  storing = storing.then(() => known() ? undefined : mergeWs()).catch(() => { }); // the next heartbeat tries again
}
async function mergeWs() {
  const base = JSON.parse(snapText(wsBase)), theirs = await fetchWs(), kept = [], copies = [];
  const shown = () => { const id = (activeReq || '').replace(/^\w+:/, ''), f = findReq(id) || findSuite(id); return JSON.stringify(f ? [f.r || f.su, f.p.name, f.p.profileId] : ws.projects.find(p => p.id === id)); };
  const before = shown(), known = new Set(ws.projects.map(p => p.id + ' ' + p.source));
  merge3(base, ws, theirs, [], kept, copies);
  pickActive();
  for (const id of [...openTabs]) if (!tabExists(id)) closeTab(id, true);
  applyUiSettings(); renderEnvSel(); renderTree(); renderTabs();
  if (shown() !== before) renderEditor(); // only then: it takes the cursor out of a field
  for (const p of ws.projects) if (!known.has(p.id + ' ' + p.source)) loadModel(p, true);
  refreshLinkStatus();
  if (copies.length) toast(`Changed in two windows at once. Both versions are kept: ${copies.join(', ')}.`, true);
  else if (kept.length) toast(`Changed in two windows at once. This window’s version is kept: ${kept.join(', ')}.`, true);
}
const isObj = v => !!v && typeof v === 'object' && !Array.isArray(v);
const byId = v => { // a list of things with ids of their own, by id
  if (!Array.isArray(v)) return null;
  const m = new Map(); for (const x of v) { if (!isObj(x) || typeof x.id !== 'string' || m.has(x.id)) return null; m.set(x.id, x); }
  return m;
};
function same(a, b) {
  if (a === b) return true;
  if (!a || !b || typeof a !== 'object' || typeof b !== 'object' || Array.isArray(a) !== Array.isArray(b)) return false;
  const k = Object.keys(a).filter(x => a[x] !== undefined);
  return k.length === Object.keys(b).filter(x => b[x] !== undefined).length && k.every(x => Object.hasOwn(b, x) && same(a[x], b[x]));
}
const WINDOW_ONLY = new Set(['activeWorkspace', 'activeEnv', 'loadError', 'env']); // what a window shows; each keeps its own
const skipKey = (k, mine) => k === '__proto__' || (WINDOW_ONLY.has(k) && typeof mine[k] === 'string');
// become makes mine equal to theirs. Objects stay the same ones, because editors and dialogs that are open hold them.
function become(mine, theirs) {
  if (isObj(mine) && isObj(theirs)) {
    for (const k of Object.keys(mine)) if (!Object.hasOwn(theirs, k) && !skipKey(k, mine)) delete mine[k];
    for (const k of Object.keys(theirs)) if (!skipKey(k, mine)) mine[k] = become(mine[k], theirs[k]);
    return mine;
  }
  if (Array.isArray(mine) && Array.isArray(theirs)) {
    const m = byId(mine); mine.splice(0, mine.length, ...theirs.map(x => m && isObj(x) && m.has(x.id) ? become(m.get(x.id), x) : x));
    return mine;
  }
  return theirs;
}
// merge3 brings the changes from base to theirs into mine and returns it. Of a value changed on both sides, mine stays and
// kept names it; of a request or suite, both versions stay and copies names it.
function merge3(base, mine, theirs, path, kept, copies) {
  if (same(mine, theirs) || same(theirs, base)) return mine;
  if (same(mine, base)) return become(mine, theirs);
  if (isObj(mine) && isObj(theirs)) {
    const b = isObj(base) ? base : {}, at = mine.name ? [...path, String(mine.name)] : path;
    for (const k of new Set([...Object.keys(mine), ...Object.keys(theirs)])) {
      if (skipKey(k, mine)) continue;
      const v = merge3(b[k], mine[k], theirs[k], isObj(theirs[k]) || byId(theirs[k])?.size ? at : [...at, k], kept, copies);
      if (v === undefined) delete mine[k]; else mine[k] = v;
    }
    return mine;
  }
  const m = byId(mine), t = byId(theirs), b = byId(base) || new Map();
  if (m && t) {
    const common = l => l.filter(x => m.has(x.id) && t.has(x.id) && b.has(x.id)).map(x => x.id).join();
    const mineFirst = common(mine) !== common(base || []); // the order of the side that moved something
    const order = (mineFirst ? mine : theirs).map(x => x.id), rest = (mineFirst ? theirs : mine).map(x => x.id);
    rest.forEach((id, i) => { if (!order.includes(id)) order.splice(i ? order.indexOf(rest[i - 1]) + 1 : 0, 0, id); });
    const out = [];
    for (const id of order) {
      const x = m.get(id), y = t.get(id), o = b.get(id);
      if (!x || !y) { if (!o || !same(x || y, o)) out.push(x || y); continue; } // new, or deleted on one side and changed on the other
      const own = [], other = JSON.parse(JSON.stringify(y));
      out.push(merge3(o, x, y, path, own, copies));
      if (!own.length) continue;
      const copy = Array.isArray(x.cases) ? cloneSuite(other) : typeof x.body === 'string' ? { ...other, id: uid() } : null;
      if (!copy) { kept.push(...own); continue; }
      copy.name = `${other.name} (other window)`; out.push(copy); copies.push([...path, copy.name].join(' › '));
    }
    mine.splice(0, mine.length, ...out);
    return mine;
  }
  if (mine === undefined) return theirs; // deleted here, changed there
  if (theirs !== undefined) kept.push(path.join(' › '));
  return mine;
}

const findReq = id => { for (const p of ws.projects) { const r = p.requests.find(r => r.id === id); if (r) return { p, r }; } return null; };
const profileOf = p => ws.profiles.find(x => x.id === p.profileId) || null;
// effective connection profile of a request: its own override, else the project's. '-' = none.
const profileFor = (p, r) => r && r.profileId ? (r.profileId === '-' ? null : ws.profiles.find(x => x.id === r.profileId) || profileOf(p)) : profileOf(p);
const envVars = () => (ws.envs.find(e => e.id === ws.activeEnv) || { vars: {} }).vars;
// Workspaces are named sets of projects. Projects and environments carry the id of their workspace; an
// environment without one is shared by all workspaces.
const curWs = () => ws.activeWorkspace || 'default';
const inWs = p => (p.workspace || 'default') === curWs();
const visProjects = () => ws.projects.filter(inWs);
const visEnvs = () => ws.envs.filter(e => !e.workspace || e.workspace === curWs());

// ---------- XML helpers ----------
// splitXml cuts a document into [kind, start, end] pieces: '<' start tag, '/' end tag, '0' empty element, 'd' CDATA, '!' comment,
// declaration or processing instruction, 't' text. It returns null when a piece has no end.
function splitXml(x) {
  const out = []; let i = 0;
  const upTo = (from, end) => { const k = x.indexOf(end, from); return k < 0 ? -1 : k + end.length; };
  while (i < x.length) {
    let kind = 't', e;
    if (x[i] !== '<') { e = x.indexOf('<', i); if (e < 0) e = x.length; }
    else if (x.startsWith('<!--', i)) { kind = '!'; e = upTo(i + 4, '-->'); }
    else if (x.startsWith('<![CDATA[', i)) { kind = 'd'; e = upTo(i + 9, ']]>'); }
    else if (x.startsWith('<?', i)) { kind = '!'; e = upTo(i + 2, '?>'); }
    else if (x.startsWith('<!', i)) { // <!DOCTYPE …>, which can have declarations of its own in [ ]
      kind = '!'; const a = x.indexOf('[', i); e = upTo(i, '>');
      if (a >= 0 && a < e) { e = upTo(a, ']'); if (e > 0) e = upTo(e, '>'); }
    } else {
      kind = x[i + 1] === '/' ? '/' : '<';
      for (e = i + 1; e < x.length && x[e] !== '>'; e++) if (x[e] === '"' || x[e] === "'") { e = x.indexOf(x[e], e + 1); if (e < 0) return null; }
      if (e >= x.length || e === i + 1) return null;
      if (kind === '<' && x[e - 1] === '/') kind = '0';
      e++;
    }
    if (e < 0) return null;
    out.push([kind, i, e]); i = e;
  }
  return out;
}
// prettyXml puts every element on a line of its own. It leaves alone what can be data: an element with text in it (also if the
// text is only spaces) stays exactly as it is. What is not XML stays as it is too.
function prettyXml(x) {
  if (!x || !x.trim().startsWith('<')) return x || '';
  const parts = splitXml(x); if (!parts) return x;
  const name = ([, a, b]) => /^<\/?([^\s\/>]*)/.exec(x.slice(a, Math.min(b, a + 1000)))[1];
  const ends = new Map(), keep = new Set(), open = []; // start tag -> its end tag; elements to leave alone
  for (let i = 0; i < parts.length; i++) {
    const t = parts[i], top = open[open.length - 1];
    if (t[0] === '<' || t[0] === '0') {
      if (top) top.elems = true;
      if (t[0] === '<') open.push({ i, name: name(t), preserve: /\sxml:space\s*=\s*["']preserve/.test(x.slice(t[1], t[2])) });
    } else if (t[0] === '/') {
      if (!top || top.name !== name(t)) return x;
      open.pop(); ends.set(top.i, i);
      if (top.text || !top.elems || top.preserve) keep.add(top.i);
    } else if (top && (t[0] === 'd' || (t[0] === 't' && /\S/.test(x.slice(t[1], t[2]))))) top.text = true;
  }
  const IND = ST().indent === 'tab' ? '\t' : ' '.repeat(+ST().indent || 2), pads = [''], out = [];
  const pad = n => { n = Math.min(n, 200); while (pads.length <= n) pads.push(pads[pads.length - 1] + IND); return pads[n]; };
  let ind = 0;
  for (let i = 0; i < parts.length; i++) {
    const [kind, a, b] = parts[i];
    if (kind === '<' && keep.has(i)) { i = ends.get(i); out.push(pad(ind) + x.slice(a, parts[i][2])); }
    else if (kind === '<') out.push(pad(ind++) + x.slice(a, b));
    else if (kind === '/') out.push(pad(--ind) + x.slice(a, b));
    else if (kind !== 't') out.push(pad(ind) + x.slice(a, b));
    else { const t = x.slice(a, b).trim(); if (t) out.push(pad(ind) + t); } // in a message that was cut off
  }
  return out.join('\n');
}
function hl(x) { // a comment or tag without an end runs to the end of the text
  return esc(x).replace(/&lt;\?[\s\S]*?(?:\?&gt;|$)|&lt;!--[\s\S]*?(?:--&gt;|$)|(&lt;\/?)([\w:.-]+)([\s\S]*?)(\/?&gt;|$)/g, (m, a, b, c, d) => {
    if (!a) return `<span class="${m.startsWith('&lt;?') ? 't-pi' : 't-com'}">${m}</span>`;
    c = c.replace(/([\w:.-]+)=(&quot;[\s\S]*?&quot;|'[^']*')/g, '<span class="t-attr">$1</span>=<span class="t-val">$2</span>');
    return `<span class="t-tag">${a}${b}</span>${c}<span class="t-tag">${d}</span>`;
  }).replace(/\$\{[^}\n<]*\}/g, '<span class="t-var">$&</span>');
}

// Fold ranges for pretty-printed XML: every element (or comment) that spans several lines.
function foldRanges(lines) {
  const text = lines.join('\n'), starts = []; let o = 0;
  for (const l of lines) { starts.push(o); o += l.length + 1; }
  let li = 0; const lineAt = off => { while (li + 1 < starts.length && starts[li + 1] <= off) li++; return li; };
  const re = /<!--[\s\S]*?-->|<!\[CDATA\[[\s\S]*?\]\]>|<\?[\s\S]*?\?>|<\/([\w:.-]+)\s*>|<([\w:.-]+)((?:"[^"]*"|'[^']*'|[^>"'])*)>/g;
  const out = [], stack = []; let m;
  while ((m = re.exec(text))) {
    const sl = lineAt(m.index); // offsets only ever increase, so the line pointer just advances
    if (m[0].startsWith('<!--') || m[0].startsWith('<![')) { const el = lineAt(m.index + m[0].length - 1); if (el > sl) out.push({ s: sl, e: el, d: stack.length }); continue; }
    if (m[0].startsWith('<?')) continue;
    if (m[1]) { // closing tag: pop to the matching opener
      let k = stack.length - 1; while (k >= 0 && stack[k].n !== m[1]) k--;
      if (k < 0) continue;
      const open = stack[k]; stack.length = k;
      const el = lineAt(m.index); if (el > open.l) out.push({ s: open.l, e: el, d: k });
    } else if (!m[3].endsWith('/')) stack.push({ n: m[2], l: lineAt(m.index) });
  }
  // the start line of a fold must be its own line: keep only the outermost range per start line
  const by = new Map(); for (const r of out) { const p = by.get(r.s); if (!p || r.e > p.e) by.set(r.s, r); }
  return [...by.values()].sort((a, b) => a.s - b.s);
}

// Keep <span> pairs balanced inside each line so lines can be rendered independently.
function splitHighlighted(html) {
  const open = []; const res = [];
  for (const line of html.split('\n')) {
    let s = open.join(''); const re = /<span class="([^"]*)">|<\/span>/g; let m;
    while ((m = re.exec(line))) { if (m[1] !== undefined) open.push(`<span class="${m[1]}">`); else open.pop(); }
    res.push(s + line + '</span>'.repeat(open.length));
  }
  return res;
}

// Read-only XML viewer: line numbers, folding, copy, wrap and pretty-print toggles.
function codeView(text, opt = {}) {
  const wrapKey = 'soapdeck-wrap';
  const box = div('cv' + (ST().wrapResponse ? ' wrap' : '') + (opt.compact ? ' compact' : ''));
  const bar = div('cv-bar'); bar.innerHTML = '<span class="cv-info"></span><span class="sp"></span>';
  const scroll = div('cv-scroll'), rowsEl = div('cv-rows'); scroll.append(rowsEl); box.append(bar, scroll);
  let frame = null;
  let pretty = opt.pretty !== undefined ? opt.pretty !== false : ST().prettyResponse !== false, rows = [], ranges = [], byStart = new Map(), folded = new Set(), lines = [];
  const btn = (label, title, fn) => { const b = document.createElement('button'); b.className = 'ghost small'; b.textContent = label; b.title = title; b.onclick = fn; bar.append(b); return b; };
  const applyFolds = () => {
    let hideTo = -1;
    for (let i = 0; i < rows.length; i++) {
      const r = rows[i], hidden = i <= hideTo;
      r.el.classList.toggle('hid', hidden);
      if (!hidden && folded.has(i)) hideTo = Math.max(hideTo, byStart.get(i).e);
      const rg = byStart.get(i);
      if (rg) { r.arrow.textContent = folded.has(i) ? '▸' : '▾'; r.chip.classList.toggle('hid', !folded.has(i)); }
    }
  };
  const descendants = rg => ranges.filter(x => x.s >= rg.s && x.e <= rg.e);
  const toggle = (i, deep) => {
    const rg = byStart.get(i); if (!rg) return;
    const on = !folded.has(i);
    for (const x of deep ? descendants(rg) : [rg]) on ? folded.add(x.s) : folded.delete(x.s);
    applyFolds();
  };
  let gen = 0;
  const draw = () => {
    const my = ++gen; // a newer draw() cancels the chunked build of an older one
    const t = pretty ? prettyXml(text) : text;
    lines = t.split('\n'); const n = lines.length;
    rowsEl.innerHTML = ''; rows = []; folded = new Set();
    const huge = t.length > 30e6; // computing is cheap (5 MB highlights in ~0.5 s); only absurd sizes skip it
    ranges = huge ? [] : foldRanges(lines); byStart = new Map(ranges.map(r => [r.s, r]));
    const hlLines = huge ? lines.map(esc) : splitHighlighted(hl(t));
    const info = bar.querySelector('.cv-info');
    const base = `${n} line${n === 1 ? '' : 's'} · ${(t.length / 1024).toFixed(1)} KB` + (ranges.length ? ` · ${ranges.length} foldable` : '');
    foldBtns.forEach(b => b.classList.toggle('hidden', !ranges.length));
    // Build the rows in chunks so a huge document never freezes the page.
    const CH = 3000;
    const build = from => {
      if (my !== gen) return;
      const frag = document.createDocumentFragment(), to = Math.min(n, from + CH);
      for (let i = from; i < to; i++) {
        const el = document.createElement('div'); el.className = 'cv-row';
        const rg = byStart.get(i);
        el.innerHTML = `<span class="cv-g"><span class="cv-n">${i + 1}</span><span class="cv-a"></span></span><span class="cv-l">${hlLines[i] || ''}</span>`;
        const row = { el, arrow: el.querySelector('.cv-a'), chip: null };
        if (rg) {
          row.arrow.classList.add('on'); row.arrow.title = 'Fold / unfold (Alt-click: including nested)';
          row.arrow.onclick = e => toggle(i, e.altKey);
          const tail = lines[rg.e].trim();
          const chip = document.createElement('span'); chip.className = 'cv-chip hid'; chip.title = `${rg.e - rg.s} hidden line${rg.e - rg.s === 1 ? '' : 's'} — click to expand`;
          chip.textContent = `⋯ ${rg.e - rg.s} lines` + (tail.length < 70 && /^<\//.test(tail) ? '  ' + tail : '');
          chip.onclick = () => toggle(i, false);
          el.querySelector('.cv-l').append(chip); row.chip = chip;
        }
        rows.push(row); frag.append(el);
      }
      rowsEl.append(frag);
      if (folded.size) applyFolds();
      if (to < n) { info.textContent = `${base} · loading ${Math.round(100 * to / n)}%`; setTimeout(() => build(to), 0); }
      else info.textContent = base;
    };
    build(0);
  };
  const foldBtns = [
    btn('Fold all', 'Collapse every element except the root', () => { ranges.filter(r => r.d >= 2).forEach(r => folded.add(r.s)); if (!folded.size) ranges.forEach(r => folded.add(r.s)); applyFolds(); }),
    btn('Unfold', 'Expand everything', () => { folded.clear(); applyFolds(); }),
  ];
  const pb = btn('Pretty', 'Toggle pretty-printing', () => { pretty = !pretty; pb.style.opacity = pretty ? 1 : .55; draw(); });
  pb.style.opacity = pretty ? 1 : .55;
  const wb = btn('Wrap', 'Toggle line wrapping (remembered in Settings)', () => { box.classList.toggle('wrap'); ws.settings.wrapResponse = box.classList.contains('wrap'); wb.classList.toggle('on', ws.settings.wrapResponse); save(); });
  wb.classList.toggle('on', !!ST().wrapResponse);
  if (opt.preview) { // rendered view for HTML (error pages from IIS, proxies, gateways…)
    const pvKey = 'soapdeck-preview';
    const pv = btn('Preview', 'Show the HTML rendered (scripts, forms and remote content are blocked)', () => setPv(!frame || frame.classList.contains('hidden')));
    bar.insertBefore(pv, bar.querySelector('.sp').nextSibling);
    const setPv = on => {
      if (on && !frame) {
        frame = document.createElement('iframe'); frame.className = 'cv-frame'; frame.setAttribute('sandbox', ''); frame.setAttribute('referrerpolicy', 'no-referrer');
        const csp = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:">`;
        frame.srcdoc = /<head[^>]*>/i.test(text) ? text.replace(/<head[^>]*>/i, m => m + csp) : csp + text;
        box.append(frame);
      }
      if (frame) frame.classList.toggle('hidden', !on);
      scroll.classList.toggle('hidden', on);
      pv.classList.toggle('on', on); [...bar.querySelectorAll('button')].forEach(b => { if (b !== pv && b.textContent !== 'Copy') { b.disabled = on; b.classList.toggle('pv-off', on); } });
      try { localStorage.setItem(pvKey, on ? '1' : '0'); } catch { }
    };
    queueMicrotask(() => setPv(localStorage.getItem(pvKey) !== '0'));
  }
  btn('Copy', 'Copy to clipboard', e => { navigator.clipboard.writeText(pretty ? prettyXml(text) : text).then(() => { const o = e.target.textContent; e.target.textContent = 'Copied ✓'; setTimeout(() => e.target.textContent = o, 1200); }); });
  draw();
  return box;
}

// Editable XML with syntax highlighting: a highlighted <pre> under a transparent <textarea>.
function xmlEditor(host, value, onInput, highlight = hl) {
  host.innerHTML = '<div class="xed"><pre class="xed-hl" aria-hidden="true"></pre><textarea spellcheck="false" wrap="off" autocomplete="off" autocapitalize="off"></textarea></div>';
  const box = host.firstChild, pre = box.firstChild, ta = box.lastChild;
  let raf = 0, win = null; // win: the lines that are highlighted, when the text is too large to do them all
  const paint = () => {
    raf = 0;
    const v = ta.value;
    win = highlight === hl && v.length > 20000 ? paintWindow(v) : null;
    if (win) return;
    if (box.classList.toggle('plain', v.length > 800000)) { pre.textContent = ''; return; } // typing stays quick
    pre.innerHTML = highlight(v) + '\n';
    pre.scrollTop = ta.scrollTop; pre.scrollLeft = ta.scrollLeft;
  };
  // paintWindow highlights the lines in view and some around them. Very long lines are shown without colours.
  const paintWindow = v => {
    if (!win || win.text !== v) { const starts = [0]; for (let i = v.indexOf('\n'); i >= 0; i = v.indexOf('\n', i + 1)) starts.push(i + 1); win = { text: v, starts }; }
    const { starts } = win, n = starts.length, cs = getComputedStyle(ta);
    const top = parseFloat(cs.paddingTop) || 0, left = parseFloat(cs.paddingLeft) || 0;
    const lh = ta.scrollHeight > ta.clientHeight ? (ta.scrollHeight - top - (parseFloat(cs.paddingBottom) || 0)) / n : parseFloat(cs.lineHeight); // as laid out: rounding adds up
    let first = Math.max(0, Math.floor(ta.scrollTop / lh) - 40), last = Math.min(n, Math.ceil((ta.scrollTop + ta.clientHeight) / lh) + 40);
    const need = [first, last]; let from = starts[first]; const to = last < n ? starts[last] - 1 : v.length;
    if (!(lh > 0) || to - from > 100000) { pre.textContent = ''; box.classList.add('plain'); return { ...win, lh: 0 }; }
    // a comment or a tag that begins above the first line
    let before = '';
    const comment = v.lastIndexOf('<!--', from - 1), tag = v.lastIndexOf('<', from - 1);
    if (from && comment >= 0) { const e = v.indexOf('-->', comment + 4); if (e < 0 || e + 3 > from) before = '<!--'; }
    if (from && !before && tag >= 0 && from - tag < 20000 && v.slice(tag, from).indexOf('>') < 0) { while (starts[first] > tag) first--; from = starts[first]; }
    let html = highlight(before + v.slice(from, to));
    if (before) html = html.replace('&lt;!--', '');
    box.classList.remove('plain');
    pre.scrollTop = pre.scrollLeft = 0;
    pre.innerHTML = '<div class="xed-win">' + html + '\n</div>';
    const w = { ...win, lh, need, top: top + first * lh, left }; place(w);
    return w;
  };
  const place = w => { pre.firstChild.style.transform = `translate(${w.left - ta.scrollLeft}px, ${w.top - ta.scrollTop}px)`; };
  const sched = () => { if (!raf) raf = requestAnimationFrame(paint); };
  ta.value = value ?? '';
  ta.addEventListener('input', () => { onInput && onInput(ta.value); sched(); });
  ta.addEventListener('scroll', () => {
    if (!win) { pre.scrollTop = ta.scrollTop; pre.scrollLeft = ta.scrollLeft; return; }
    if (!win.lh) return sched();
    place(win);
    const a = ta.scrollTop / win.lh, b = (ta.scrollTop + ta.clientHeight) / win.lh;
    if ((a < win.need[0] + 10 && win.need[0] > 0) || (b > win.need[1] - 10 && win.need[1] < win.starts.length)) sched();
  });
  new ResizeObserver(() => { if (win) sched(); }).observe(ta);
  ta.addEventListener('keydown', e => { // Tab inserts two spaces instead of leaving the field
    if (e.key !== 'Tab' || e.shiftKey || e.ctrlKey || e.altKey || e.metaKey) return;
    e.preventDefault(); ta.setRangeText('  ', ta.selectionStart, ta.selectionEnd, 'end'); ta.dispatchEvent(new Event('input'));
  });
  paint();
  return { ta, set(v) { ta.value = v; paint(); } };
}

// ---------- JavaScript scripts (script steps, script assertions, setup/teardown; docs/scripting.md) ----------
const JS_KW = new Set('const let var if else for while do return function true false null undefined new delete typeof instanceof in of break continue throw try catch finally switch case default this'.split(' '));
const JS_GLOBALS = new Set('vars response previous responseOf xml util assert fail log console testCase gotoStep JSON Math Number String Array Object Date RegExp'.split(' '));
function hlJs(src) {
  const re = /(\/\/[^\n]*|\/\*[\s\S]*?(?:\*\/|$))|('(?:\\.|[^'\\\n])*'?|"(?:\\.|[^"\\\n])*"?|`(?:\\.|[^`\\])*`?)|\b(\d+(?:\.\d+)?)\b|([A-Za-z_$][\w$]*)/g;
  let out = '', last = 0, m;
  while ((m = re.exec(src))) {
    out += esc(src.slice(last, m.index)); last = re.lastIndex;
    const t = esc(m[0]);
    if (m[1]) out += `<span class="t-com">${t}</span>`;
    else if (m[2]) out += `<span class="t-val">${t}</span>`;
    else if (m[3]) out += `<span class="t-attr">${t}</span>`;
    else if (JS_KW.has(m[4])) out += `<span class="t-tag">${t}</span>`;
    else if (JS_GLOBALS.has(m[4])) out += `<span class="t-var">${t}</span>`;
    else out += t;
  }
  return out + esc(src.slice(last));
}
// What each kind of script can use. Every entry inserts a working line at the cursor.
const SCRIPT_REF = {
  common: [
    ['vars.name', 'Read a variable (always a string). Assign to set it for later steps, delete to remove it.', "vars.orderId = previous.xpath('//*:OrderId');"],
    ['assert(cond, msg)', 'Fail with msg when cond is false.', "assert(Number(vars.total) > 0, 'total should be positive');"],
    ['assert.equal(a, b)', 'Compare as text: 42 equals "42". Also notEqual, contains, notContains, match, number.', "assert.equal(vars.status, 'OK');"],
    ['fail(msg)', 'Stop and fail with this message.', "fail('unexpected state: ' + vars.state);"],
    ['log(...)', 'Write a line to the run results.', "log('order', vars.orderId);"],
    ['xml.xpath(text, expr)', 'XPath on any XML string. Also xpathAll, exists, escape.', "const v = xml.xpath(vars.saved, '//*:Id');"],
    ['util.*', 'uuid(), now(), randomInt(a, b), base64Encode/Decode, md5, sha1, sha256, hmacSha256(key, text), hexToBase64.', "vars.nonce = util.uuid();"],
    ['testCase', 'name, iteration (CSV row, 0 without data) and status ("pass" or "fail" so far).', "log(testCase.name, testCase.iteration);"],
  ],
  response: [
    ['xpath(expr)', 'First match as text, "" if none. Use *: for any namespace.', "const total = R.xpath('//*:Total');"],
    ['xpathAll(expr)', 'Every match as an array of strings.', "const ids = R.xpathAll('//*:Item/@id');"],
    ['exists(expr)', 'true when the XPath matches anything.', "assert(R.exists('//*:Confirmation'), 'no confirmation');"],
    ['status · timeMs · body', 'HTTP status, response time, body text. Also requestBody, headers.', "assert(R.status === 200 && R.timeMs < 2000);"],
    ['header(name)', 'A response header, case-insensitive; null when missing.', "log(R.header('content-type'));"],
    ['fault', 'null, or { code, reason, detail } for a SOAP Fault.', "assert(R.fault === null, R.fault && R.fault.reason);"],
  ],
};
const SCRIPT_KIND = {
  assertion: { r: 'response', intro: '<b>response</b> is this request’s response. Pass by finishing without an error; fail with <code>assert</code>, <code>fail</code> or <code>return false</code>.', extra: [] },
  step: { r: 'previous', intro: '<b>previous</b> is the last response in this case; <code>responseOf(\'Step name\')</code> is any earlier one. Variables you set are visible to later steps.', extra: [['gotoStep(name)', 'End this script now and continue at that step (loops, retries).', "if (previous.xpath('//*:Status') !== 'READY') gotoStep('Get status');"]] },
  setup: { r: 'previous', intro: 'Runs before the first step. If it fails, the steps are skipped but teardown still runs.', extra: [] },
  teardown: { r: 'previous', intro: 'Runs after the last step, also after a failure or timeout. <code>testCase.status</code> tells you how the case went.', extra: [] },
};
function scriptEditor(host, value, onInput, kind, opt = {}) {
  const k = SCRIPT_KIND[kind];
  host.innerHTML = `<div class="sced${opt.short ? ' short' : ''}"><div class="sced-box"></div><details class="sced-ref"><summary>${icon('book')} Script reference</summary><p>${k.intro}</p><div class="sced-list"></div><p class="muted">Modern JavaScript without files, network or timers. 5 s limit by default. Full guide with examples: <code>docs/scripting.md</code>.</p></details></div>`;
  const ed = xmlEditor($('.sced-box', host), value, onInput, hlJs);
  const list = $('.sced-list', host);
  const rows = [...SCRIPT_REF.common.slice(0, 1), ...k.extra, ...SCRIPT_REF.response.map(([n, d, c]) => [k.r + '.' + n, d, c.replace(/\bR\./g, k.r + '.')]), ...SCRIPT_REF.common.slice(1)];
  if (kind !== 'assertion') rows.splice(1 + k.extra.length + SCRIPT_REF.response.length, 0, ["responseOf('Step name')", 'The response of an earlier request step, by name or id. Same fields as previous.', "const login = responseOf('Login');"]);
  for (const [name, desc, code] of rows) {
    const b = document.createElement('button'); b.type = 'button'; b.className = 'sced-item'; b.title = 'Insert: ' + code;
    b.innerHTML = `<code>${esc(name)}</code><span>${esc(desc)}</span>`;
    b.onclick = () => { const ta = ed.ta, at = ta.selectionStart, pre = ta.value.slice(0, at), nl = pre && !pre.endsWith('\n') ? '\n' : ''; ta.setRangeText(nl + code + '\n', at, ta.selectionEnd, 'end'); ta.focus(); ta.dispatchEvent(new Event('input')); };
    list.append(b);
  }
  return ed;
}
const SCRIPT_TEMPLATES = {
  assertion: "// Runs after this response arrives. Fail with assert(...) or fail(...).\nassert.equal(response.xpath('//*:Result'), '42');\n",
  step: "// previous = the last response in this case. Set vars.* for later steps.\nconst value = previous.xpath('//*:Result');\nlog('result', value);\nvars.result = value;\n",
  setup: "// Runs before the first step.\nvars.runId = util.uuid();\n",
  teardown: "// Runs after the last step, even when the case failed.\nlog('case finished:', testCase.status);\n",
};

// ---------- sidebar ----------
function renderTree() { // rebuild without losing the scroll position
  const el = $('#tree'), keep = el.scrollTop;
  try { renderTreeInner(); } finally { el.scrollTop = keep; }
}
function renderTreeInner() {
  const t = $('#tree'); t.innerHTML = '';
  renderWsSel();
  if (!visProjects().length) t.innerHTML = `<div class="tree-empty">${icon('server')}<div>No projects ${ws.workspaces.length > 1 ? 'in this workspace' : 'yet'}</div><button class="primary" id="teAdd">${icon('plus')} Add WSDL</button></div>`;
  if ($('#teAdd')) $('#teAdd').onclick = () => editProject();
  for (const p of visProjects()) {
    const m = models[p.id];
    const open = !collapsed[p.id];
    const pp = profileOf(p);
    const ls = p.file ? linkStatus[p.id] : null;
    const linkBadge = !p.file ? '' : ls && ls.state !== 'ok' ? ` <span class="badge warn" data-link="${esc(p.id)}" title="${esc(ls.state === 'changed' ? 'The project folder changed outside SoapDeck (for example a git pull). Click to reload it.' : ls.state === 'missing' ? 'The project folder is missing: ' + p.file : 'Writing the project folder failed: ' + (ls.message || ''))}">${icon('folder')} ${ls.state === 'changed' ? 'changed' : ls.state}</span>` : ` <span class="badge" title="Saved to ${esc(p.file)} on every change">${icon('folder')}</span>`;
    const n = node(icon('chevron'), `<b>${esc(p.name)}</b>${pp ? ` <span class="badge acc" title="Connection profile: ${esc(pp.name)}">${icon('lock')} ${esc(pp.name)}</span>` : ''}${linkBadge}`, [
      ...(!p.raw ? [['checks', 'WSDL tools: suite, HTML, offline copy and WS-I report', () => wsdlTools(p)]] : []),
      ...(p.raw ? [['plus', 'New raw request', () => newRawRequest(p)]] : [['refresh', 'Reload WSDL', () => { if (reviewSource(p)) loadModel(p, true); }]]), ['folder', 'Project file (save to a folder for git, export, reload)', () => projectFileDialog(p)], ['edit', 'Edit project', () => editProject(p)], ...(ws.workspaces.length > 1 ? [['move', 'Move to another workspace', () => moveProject(p)]] : []), ['trash', 'Remove project', () => { if (confirm(`Remove project "${p.name}"?`)) removeProject(p); }]
    ], () => { collapsed[p.id] = open; renderTree(); }, tipOf(p));
    n.classList.add('proj'); n.classList.toggle('open', open);
    const lb = n.querySelector('[data-link]'); if (lb) lb.onclick = e => { e.stopPropagation(); projectFileDialog(p); };
    t.append(n);
    if (!open) continue;
    const kids = div('kids'); t.append(kids);
    if (p.loadError) kids.append(div('tree-note err', icon('alert') + '<span>' + esc(p.loadError) + '</span>'));
    if (m) {
      (m.warnings || []).forEach(w => kids.append(div('tree-note warn', icon('alert') + '<span>' + esc(w) + '</span>')));
      for (const s of (m.services || [])) {
        const sKey = p.id + '/' + s.name, sOpen = !collapsed[sKey];
        const sn = node(icon('chevron'), icon('server') + ' ' + esc(s.name) + (m.wsdlVersion === '2.0' ? ' <span class="badge">WSDL 2.0</span>' : ''), [], () => { collapsed[sKey] = sOpen; renderTree(); });
        sn.classList.add('fold'); sn.classList.toggle('open', sOpen); kids.append(sn);
        if (!sOpen) continue;
        const sk = div('kids'); kids.append(sk);
        for (const port of (s.ports || [])) {
          const pKey = sKey + '/' + port.name, pOpen = !collapsed[pKey];
          const pn = node(icon('chevron'), `${icon('plug')} ${esc(port.name)} <span class="badge v${port.soapVersion === '1.2' ? '12' : '11'}">SOAP ${port.soapVersion}</span>${port.addressing ? ' <span class="badge" title="The binding requires WS-Addressing headers; new requests enable them">WS-A</span>' : ''}`, [], () => { collapsed[pKey] = pOpen; renderTree(); });
          pn.classList.add('fold'); pn.classList.toggle('open', pOpen); sk.append(pn);
          if (!pOpen) continue;
          const pk = div('kids'); sk.append(pk);
          for (const op of (port.operations || [])) {
            pk.append(node(icon('braces'), `${esc(op.name)}${op.oneWay ? ' <span class="badge">one-way</span>' : ''}`, [['plus', 'New request', () => newRequest(p, s, port, op)]], () => openOperation(p, s, port, op), op.documentation));
          }
        }
      }
    } else if (!p.loadError) kids.append(div('tree-note', 'Loading…'));
    if (m && !p.raw) {
      for (const x of mocksOf(p)) {
        const acts = x.more ? [['trash', 'Delete mock service', () => deleteMock(x)]] : [['plus', 'Add another mock service', () => addMock(p)]];
        const mn = node(icon('flask') + (mockRuns(x) ? '<i class="live"></i>' : ''), `${esc(mockName(x))}${mockRuns(x) ? ' <span class="badge ok">running</span>' : ''}`, acts, () => openMock(x), tipOf(x.more ? moreMock(p, x.more) : p.mock));
        if (activeReq === 'mock:' + x.id) mn.classList.add('sel');
        kids.append(mn);
      }
    }
    kids.append(div('tree-sec', `<span>Test suites</span>`));
    const sh = kids.lastChild; const addS = document.createElement('button'); addS.className = 'ghost iconbtn'; addS.title = 'New test suite'; addS.innerHTML = icon('plus'); addS.onclick = () => newSuite(p); sh.append(addS);
    if (!(p.suites || []).length) kids.append(div('tree-note', 'No suites yet'));
    for (const su of (p.suites || [])) {
      const sn = node(icon('checks'), esc(su.name) + ` <span class="badge">${esc(su.cases.length)} case${su.cases.length === 1 ? '' : 's'}</span>`, [['play', 'Run suite', () => runSuite(p, su)], ['copy', 'Duplicate suite', () => duplicateSuite(p, su)], ['trash', 'Delete suite', () => deleteSuite(p, su)]], () => openSuite(su.id), tipOf(su));
      if (activeReq === 'suite:' + su.id) sn.classList.add('sel');
      kids.append(sn);
    }
    kids.append(div('tree-sec', '<span>Requests</span>'));
    if (!p.requests.length) kids.append(div('tree-note', p.raw ? 'Use + on the project to add one' : 'Click + next to an operation'));
    for (const r of p.requests) {
      const x = node(icon('file'), esc(r.name), [['copy', 'Duplicate request', () => duplicateReq(p, r)], ['trash', 'Delete request', () => deleteReq(p, r)]], () => openReq(r.id), tipOf(r));
      if (r.id === activeReq) x.classList.add('sel');
      kids.append(x);
    }
  }
}
function div(cls, html) { const d = document.createElement('div'); d.className = cls || ''; if (html) d.innerHTML = html; return d; }
function node(tw, html, acts, click, title) {
  const d = div('node'); d.innerHTML = `<span class="tw">${tw}</span><span class="t">${html}</span>`;
  if (title) d.title = title;
  const a = div('acts');
  for (const [ic, tt, fn] of acts) { const b = document.createElement('button'); b.className = 'ghost iconbtn'; b.innerHTML = ICONS[ic] ? icon(ic) : esc(ic); b.title = tt; b.setAttribute('aria-label', tt); b.onclick = e => { e.stopPropagation(); fn(); }; a.append(b); }
  d.append(a); if (click) d.onclick = click;
  return d;
}

// An imported project whose WSDL address uses ${variables} (sourceReview, set by the server) is not loaded until
// the user has seen the address: loading fills in values, which may be passwords, and sends them there.
const sourceVars = p => [...new Set([...`${p.source || ''} ${p.remoteSource || ''}`.matchAll(/\$\{([^}]+)\}/g)].map(m => m[1]))].join(', ');
// importAddresses lists the addresses in WSDL text that use ${variables}. It returns null if the text cannot be
// read reliably: a DOCTYPE can define text that the browser and the WSDL loader read differently.
function importAddresses(xml) {
  const doc = new DOMParser().parseFromString(xml, 'text/xml');
  if (doc.doctype || doc.querySelector('parsererror')) return null;
  return [...doc.querySelectorAll('*')].filter(e => /^(import|include|redefine|override)$/.test(e.localName))
    .flatMap(e => [...e.attributes].map(a => a.value)).filter(v => v.includes('${'));
}
function reviewSource(p) {
  if (!p.sourceReview || !sourceVars(p)) { delete p.sourceReview; return true; }
  const refuse = why => { toast(`WSDL not loaded: ${why}. Edit the project to change its WSDL address.`, true); return false; };
  // no line breaks or invisible characters: they could make the project's own text look like part of the question
  const line = s => String(s).replace(/[\p{C}\s]+/gu, ' ').trim();
  const cut = (s, n) => s.length > n ? s.slice(0, n) + '…' : s;
  // name the server on its own line: in a long address it can hide behind "user@" or far to the right.
  // A long name is cut at the start, because its end says whose server it is.
  const server = s => {
    const m = s.replace(/\$\{[^}]*\}/g, v => v.replace(/[\\\/?#@]/g, '_')).match(/^(?:https?:)?[\\\/]{2}([^\\\/?#]*)/i);
    if (!m) return 'set by the variables or a local path';
    const h = line(m[1].split('@').pop()); return h.length > 100 ? '…' + h.slice(-100) : h;
  };
  const byServer = new Map();
  for (const src of [p.source, p.remoteSource]) {
    const s = String(src || '').replace(/^[\s\u0085]+/, '');
    if (!s.includes('${')) continue;
    const list = s.startsWith('<') ? importAddresses(s) : [s];
    if (!list) return refuse('its text uses your variables and cannot be read reliably');
    for (const a of list) { const k = server(a); byServer.set(k, [...(byServer.get(k) || []), a]); }
  }
  if (byServer.size > 8) return refuse(`it uses your variables in the addresses of ${byServer.size} servers, too many to review`);
  const from = [...byServer].map(([s, l]) => `Server: ${s}\nAddress: ${cut(line(l[0]), 200)}${l.length > 1 ? ` (and ${l.length - 1} more on this server)` : ''}`).join('\n\n');
  // variables that have a value come first, so made-up names cannot push them out of the list
  const known = envVars(), names = sourceVars(p).split(', ').sort((a, b) => (b in known) - (a in known)).join(', ');
  if (!confirm(`The imported project "${cut(line(p.name), 60)}" uses your variables in its WSDL${from ? ' address' : ' text, but in no import address'}.\n\n${from ? from + '\n\nLoading it sends the values of these variables there: ' : 'Variables: '}${cut(line(names), 300)}\n\nLoad it?`)) return false;
  delete p.sourceReview; save(); return true;
}
async function loadModel(p, force) {
  checkMocks(p);
  if (p.raw) { models[p.id] = { services: [], warnings: [] }; renderTree(); return; }
  if (p.sourceReview) {
    delete models[p.id]; p.loadError = `WSDL not loaded: its address uses your variables (${sourceVars(p)}). Choose Reload WSDL to review it.`; renderTree(); return;
  }
  if (models[p.id] && !force) return;
  p.loadError = ''; delete models[p.id]; renderTree();
  try {
    const prof = profileOf(p);
    models[p.id] = await api('wsdl', { body: { source: p.source, tls: prof ? prof.tls : {}, proxy: prof ? prof.proxy : '', vars: envVars() } });
    if (!p.name || p.name === p.source) p.name = models[p.id].name || p.name;
    resolveOpHints(p);
  } catch (e) { p.loadError = e.message; toast('WSDL load failed: ' + e.message, true); }
  renderTree();
}
// Imported SoapUI requests know their binding and operation, not SoapDeck's service/port/operation key.
function resolveOpHints(p) {
  const m = models[p.id]; let changed = false;
  for (const r of p.requests) {
    if (r.opKey || !r.opHint) continue;
    let hit = null;
    for (const s of m.services || []) for (const port of s.ports || []) for (const op of port.operations || []) {
      if (op.name !== r.opHint.operation) continue;
      const exact = port.binding === r.opHint.binding, sameVer = port.soapVersion === r.soapVersion;
      if (!hit || (exact && !hit.exact) || (!hit.exact && sameVer && !hit.sameVer)) hit = { key: `${s.name}/${port.name}/${op.name}`, exact, sameVer };
    }
    if (hit) { r.opKey = hit.key; delete r.opHint; changed = true; }
  }
  if (changed) save();
}
// copyName picks "X (copy)", "X (copy 2)", … not already in names.
function copyName(name, names) {
  const base = name.replace(/ \(copy(?: \d+)?\)$/, '');
  for (let i = 1; ; i++) { const n = `${base} (copy${i > 1 ? ' ' + i : ''})`; if (!names.includes(n)) return n; }
}
function cloneCase(c) {
  const d = JSON.parse(JSON.stringify(c)), ids = new Map(); d.id = uid();
  for (const step of d.steps) { const id = uid(); ids.set(step.id, id); step.id = id; }
  for (const step of d.steps) for (const b of step.branches || []) {
    b.target = ids.get(b.target) || b.target; b.source = ids.get(b.source) || b.source;
  }
  return d;
}
function duplicateReq(p, r) {
  const d = JSON.parse(JSON.stringify(r)); d.id = uid(); d.name = copyName(r.name, p.requests.map(x => x.name));
  p.requests.splice(p.requests.indexOf(r) + 1, 0, d); save(); renderTree(); openReq(d.id); toast(`Duplicated as "${d.name}"`);
}
function cloneSuite(su) {
  const d = JSON.parse(JSON.stringify(su)); d.id = uid(); d.cases = su.cases.map(cloneCase);
  const ids = new Map(su.cases.map((c,i) => [c.id,d.cases[i].id]));
  for (const c of d.cases) for (const step of c.steps) if (ids.has(step.caseId)) step.caseId = ids.get(step.caseId);
  return d;
}
function duplicateSuite(p, su) {
  const d = cloneSuite(su); d.name = copyName(su.name, p.suites.map(x => x.name));
  p.suites.splice(p.suites.indexOf(su) + 1, 0, d); save(); renderTree(); openSuite(d.id); toast(`Duplicated as "${d.name}"`);
}
function removeProject(p) {
  p.requests.forEach(r => { closeTab(r.id, true); closeTab('load:' + r.id, true); }); (p.suites || []).forEach(x => closeTab('suite:' + x.id, true));
  for (const x of mocksOf(p)) { closeTab('mock:' + x.id, true); api('mock/stop', { body: { id: x.id } }).catch(() => { }); }
  ws.projects = ws.projects.filter(x => x !== p); save(); renderTree(); renderEditor();
}
const projectById = id => ws.projects.find(p => p.id === id);
function deleteReq(p, r) {
  closeTab(r.id, true); closeTab('load:' + r.id, true);
  const steps = (p.suites || []).flatMap(s => s.cases || []).flatMap(c => c.steps || []).filter(s => s.requestId === r.id).length;
  removeItem(() => projectById(p.id)?.requests, r, `${quoted(r.name)}${steps ? `, which ${plural(steps, 'test step')} used` : ''}`, () => { renderTree(); renderTabs(); renderEditor(); });
}

// ---------- requests ----------
function mkRequest(p, s, port, op, name) {
  return {
    id: uid(), name: name || op.name, opKey: `${s.name}/${port.name}/${op.name}`,
    endpoint: port.address, action: op.action, soapVersion: port.soapVersion, body: op.request,
    headers: [], auth: { type: 'none' }, security: { usernameToken: false, passwordType: 'text', nonce: false, created: false, timestamp: false, mustUnderstand: false, addressing: !!port.addressing },
    assertions: [{ type: 'status', value: '200' }, { type: 'noFault', value: '' }],
  };
}
function openOperation(p, s, port, op) {
  const key = `${s.name}/${port.name}/${op.name}`;
  const ex = p.requests.find(r => r.opKey === key);
  if (ex) return openReq(ex.id);
  newRequest(p, s, port, op);
}
function newRequest(p, s, port, op) {
  const n = p.requests.filter(r => r.opKey === `${s.name}/${port.name}/${op.name}`).length;
  const r = mkRequest(p, s, port, op, n ? `${op.name} ${n + 1}` : op.name);
  p.requests.push(r); save(); openReq(r.id);
}
function openReq(id) { if (!openTabs.includes(id)) openTabs.push(id); activeReq = id; renderTree(); renderTabs(); renderEditor(); }
function closeTab(id, silent) {
  const i = openTabs.indexOf(id); if (i < 0) return;
  openTabs.splice(i, 1);
  if (activeReq === id) activeReq = openTabs[Math.max(0, i - 1)] || null;
  if (!silent) { renderTabs(); renderEditor(); renderTree(); }
}
function renderTabs() {
  const t = $('#tabs'); t.innerHTML = '';
  for (const id of openTabs) {
    let ic, label;
    if (id.startsWith('mock:')) { const x = findMock(id); if (!x) continue; ic = icon('flask') + (mockRuns(x) ? '<i class="live"></i>' : ''); label = `<span class="muted">Mock ›</span> ${esc(x.p.name)}${mocksOf(x.p).length > 1 ? ' › ' + esc(mockName(x)) : ''}`; }
    else if (id.startsWith('suite:')) { const f = findSuite(id.slice(6)); if (!f) continue; ic = icon('checks'); label = esc(f.su.name); }
    else if (id.startsWith('load:')) { const f = loadTarget(id.slice(5)); if (!f) continue; ic = icon('zap'); label = `<span class="muted">Load ›</span> ${esc(f.r.name)}`; }
    else { const f = findReq(id); if (!f) continue; ic = icon('file'); label = `<span class="muted">${esc(f.p.name)} ›</span> ${esc(f.r.name)}`; }
    const d = div('tab' + (id === activeReq ? ' on' : ''), `<span class="tab-ic">${ic}</span><span class="tab-t">${label}</span><button class="x ghost iconbtn" title="Close" aria-label="Close tab">${icon('x')}</button>`);
    d.onclick = () => { activeReq = id; renderTabs(); renderEditor(); renderTree(); };
    d.querySelector('.x').onclick = e => { e.stopPropagation(); closeTab(id); };
    t.append(d);
  }
}

function renderEditor() {
  const ed = $('#editor');
  if (activeReq && activeReq.startsWith('load:')) { const f = loadTarget(activeReq.slice(5)); if (f) return renderLoad(f.p, f.r, ed, f.su); }
  if (activeReq && activeReq.startsWith('suite:')) { const f = findSuite(activeReq.slice(6)); if (f) return renderSuite(f.p, f.su, ed); }
  if (activeReq && activeReq.startsWith('mock:')) { const x = findMock(activeReq); if (x) return renderMock(x, ed); }
  const f = activeReq && findReq(activeReq);
  if (!f) {
    ed.innerHTML = `<div class="empty"><div class="empty-logo"><img src="/favicon.svg" alt="" width="84" height="84"></div><h2>Welcome to SoapDeck</h2>
      <p>Load a WSDL, then pick an operation in the sidebar to build and send a request. Or start with a raw request when there is no WSDL.</p>
      <div class="row"><button class="primary" id="eAdd">${icon('plus')} Add WSDL</button><button id="eRaw">${icon('terminal')} Raw request</button><button id="eImp">${icon('folder')} Import project</button></div>
      <div class="hints"><span><kbd>Ctrl</kbd> <kbd>Enter</kbd> send</span><span>Drop WSDL / XSD files anywhere in the Add dialog</span></div></div>`;
    $('#eAdd').onclick = () => editProject(); $('#eRaw').onclick = () => $('#btnRaw').click(); $('#eImp').onclick = () => importProject(); return;
  }
  const { p, r } = f;
  const u = ui[r.id] = ui[r.id] || { req: 'body', res: 'body' };
  ed.innerHTML = '';
  const bar = div('urlbar');
  bar.innerHTML = `<span class="m">POST</span><input id="ep" value="${esc(r.endpoint)}" placeholder="https://host/service  (supports \${vars})">
    <select id="ver"><option value="1.1">SOAP 1.1</option><option value="1.2">SOAP 1.2</option></select>
    <span class="connwrap" title="Connection profile (TLS / mTLS / proxy) used for this request">${icon('lock')}<select id="conn" class="conn"></select></span>
    <button id="send" class="primary">${icon('send')} Send</button><button id="cancel" class="danger hidden" title="Cancel the request (Esc)">${icon('stop')} Cancel</button><span class="tb-sec"><button id="codegen" title="Generate curl or client code">${icon('braces')}<span class="lbl">Code</span></button><button id="hist" title="Previous requests sent from this request">${icon('history')}<span class="lbl">History</span></button><button id="load" title="Load test this request">${icon('zap')}<span class="lbl">Load test</span></button></span>`;
  ed.append(bar);
  $('#ver', bar).value = r.soapVersion;
  const cs = $('#conn', bar), dp = profileOf(p);
  cs.innerHTML = `<option value="">${dp ? 'Project: ' + esc(dp.name) : 'Project default (none)'}</option><option value="-">No profile (system trust)</option>` +
    ws.profiles.filter(x => !dp || x.id !== dp.id).map(x => `<option value="${esc(x.id)}">${esc(x.name)} (this request only)</option>`).join('') + '<option value="__new">Manage connections…</option>';
  cs.value = r.profileId || '';
  if (cs.value !== (r.profileId || '')) cs.value = '';
  cs.onchange = () => {
    if (cs.value === '__new') { cs.value = r.profileId || ''; const eff = profileFor(p, r); return editProfiles({ id: eff && eff.id, url: r.endpoint, onDone: id => { if (id && !profileFor(p, r)) { p.profileId = id; save(); renderTree(); } renderEditor(); } }); }
    r.profileId = cs.value; save(); renderEditor();
  };
  $('#ep', bar).oninput = e => { r.endpoint = e.target.value; save(); };
  $('#ver', bar).onchange = e => { r.soapVersion = e.target.value; switchEnvelope(r); save(); renderEditor(); };
  $('#send', bar).onclick = () => send(p, r);
  $('#cancel', bar).onclick = () => cancelSend(r);
  $('#codegen', bar).onclick = () => openCode(p, r);
  $('#load', bar).onclick = () => openLoad(r);
  $('#hist', bar).onclick = () => showHistory(r.id);

  const split = div('split'); ed.append(split);
  const left = div('pane'), right = div('pane'); split.append(left, right);
  // request side
  const cnt = n => n ? `<span class="n">${esc(n)}</span>` : '', dot = on => on ? '<span class="dot" title="On"></span>' : '';
  const sc = r.security || {}, secOn = sc.usernameToken || sc.timestamp || sc.addressing || sc.reliable || sc.sign || sc.encrypt || (r.verify || {}).enabled || (r.decrypt || {}).enabled;
  const tabs = [['body', 'Body'], ['att', 'Attachments', cnt((r.attachments || []).length)], ['headers', 'Headers', cnt(r.headers.filter(h => h.k).length)], ['auth', 'Auth', dot(r.auth && r.auth.type && r.auth.type !== 'none')], ['sec', 'WS-Security', dot(secOn)], ['asrt', 'Assertions', cnt((r.assertions || []).length)], ['desc', 'Description', r.description ? '<span class="dot" title="Has a description"></span>' : '']];
  left.append(subTabs(tabs, u.req, k => { u.req = k; renderEditor(); }));
  const lstrip = div('strip'); lstrip.innerHTML = `<input id="rname" class="name" value="${esc(r.name)}" title="Request name" placeholder="Request name"><span class="sp"></span>`; left.append(lstrip);
  $('#rname', left).oninput = e => { r.name = e.target.value; save(); renderTabs(); renderTree(); };
  const body = div('body'); left.append(body);
  if (u.req === 'body') {
    body.className = 'body flush';
    const xe = xmlEditor(body, r.body, v => { r.body = v; save(); });
    const fmt = document.createElement('button'); fmt.className = 'ghost small'; fmt.textContent = 'Format XML'; fmt.title = 'Pretty-print the body';
    fmt.onclick = () => { r.body = prettyXml(r.body); xe.set(r.body); save(); };
    lstrip.append(fmt);
    const validate = document.createElement('button'); validate.className='small'; validate.textContent='Validate';
    validate.onclick=()=>validateDraft(p,r);lstrip.append(validate);
    const op = opFor(p, r);
    if (op) {
      const rs = document.createElement('button'); rs.className = 'small'; rs.innerHTML = icon('refresh') + ' Reset'; rs.title = 'Recreate the body from the WSDL operation';
      rs.onclick = () => resetBody(p, r, op, v => xe.set(v));
      lstrip.append(rs);
    }
  } else if (u.req === 'headers') headersPane(body, r);
  else if (u.req === 'att') attPane(body, r);
  else if (u.req === 'auth') authPane(body, r);
  else if (u.req === 'sec') secPane(body, r);
  else if (u.req === 'desc') descriptionPane(body, r, 'What this request is for');
  else asrtPane(body, r);
  // response side
  right.id = 'respane'; renderResponse(right, r, u); paintBusy();
}

function subTabs(tabs, cur, on, extraHtml) {
  const s = div('sub');
  for (const [k, l, extra] of tabs) { const a = document.createElement('a'); a.textContent = l; if (extra) a.insertAdjacentHTML('beforeend', extra); if (k === cur) a.className = 'on'; a.onclick = () => on(k); s.append(a); }
  const sp = div('sp'); s.append(sp);
  if (extraHtml) { const w = document.createElement('span'); w.innerHTML = extraHtml; s.append(w); }
  return s;
}


// The WSDL operation a saved request was made from (null for raw requests or when the WSDL is not loaded).
function opFor(p, r) {
  const m = models[p.id]; if (!m || !r.opKey) return null;
  const [sn, pn, on] = r.opKey.split('/');
  const s = (m.services || []).find(x => x.name === sn), port = s && (s.ports || []).find(x => x.name === pn);
  const op = port && (port.operations || []).find(x => x.name === on);
  return op ? { s, port, op } : null;
}
// Fill a fresh sample with the values of the current body, element by element (like SoapUI's "keep existing values"). The
// sample has one of each repeated element; the body can have more.
function mergeValues(sample, current) {
  const P = new DOMParser(), XSI = 'http://www.w3.org/2001/XMLSchema-instance';
  const sd = P.parseFromString(sample, 'application/xml'), cd = P.parseFromString(current, 'application/xml');
  if (sd.getElementsByTagName('parsererror').length || cd.getElementsByTagName('parsererror').length) return null;
  let kept = 0;
  const byName = e => { const m = new Map(); for (const c of e.children) m.set(c.localName, [...(m.get(c.localName) || []), c]); return m; };
  const merge = (e, o) => {
    for (const at of o.attributes) {
      if (at.namespaceURI === XSI) e.setAttributeNS(XSI, at.name, at.value); // xsi:nil and xsi:type
      else if (!at.name.startsWith('xmlns') && e.hasAttribute(at.name)) e.setAttribute(at.name, at.value);
    }
    if (!e.children.length) {
      if (o.children.length) { e.textContent = ''; for (const c of o.childNodes) e.appendChild(sd.importNode(c, true)); kept++; } // a header, or deeper than the sample goes
      else if (e.textContent !== o.textContent) { e.textContent = o.textContent; kept++; }
      return;
    }
    if (o.getAttributeNS(XSI, 'nil') === 'true') { e.textContent = ''; return; }
    const have = byName(o);
    for (const [name, slots] of byName(e)) {
      const values = have.get(name) || [], more = values.slice(slots.length).map(() => slots[slots.length - 1].cloneNode(true));
      slots[slots.length - 1].after(...more);
      [...slots, ...more].forEach((slot, i) => { if (values[i]) merge(slot, values[i]); });
    }
  };
  if (sd.documentElement.localName === cd.documentElement.localName) merge(sd.documentElement, cd.documentElement);
  return { xml: prettyXml(new XMLSerializer().serializeToString(sd)), kept };
}
function resetBody(p, r, { op }, apply) {
  modal(`<h3>Reset body</h3><p>Recreate the body of <b>${esc(r.name)}</b> from the WSDL operation <code>${esc(op.name)}</code>.</p>
    <p class="muted">Keep existing values copies the values you entered into the fresh template, matched by element path. Elements the WSDL no longer has are dropped.</p>
    <div class="row"><button id="rc" style="margin-right:auto">Cancel</button><button id="rz" class="danger">Reset all values</button><button id="rk" class="primary">Keep existing values</button></div>`, c => {
    const done = (v, msg) => { r.body = v; if (r.soapVersion) switchEnvelope(r); apply(r.body); save(); closeModal(); toast(msg); };
    $('#rc', c).onclick = closeModal;
    $('#rz', c).onclick = () => done(op.request, 'Body reset to the WSDL template');
    $('#rk', c).onclick = () => {
      const m = mergeValues(op.request, r.body);
      if (!m) return toast('The current body is not well-formed XML, so its values cannot be kept. Fix it or reset all values.', true);
      done(m.xml, `Body recreated; ${m.kept} value${m.kept === 1 ? '' : 's'} kept`);
    };
  });
}
// Faults that mean the service wants WS-Addressing headers (WCF wsHttpBinding and friends).
const needsAddressing = x => x && x.fault && /ActionMismatch|does not match the HTTP SOAP Action|MessageAddressingHeaderRequired|Message Addressing Property|DestinationUnreachable.*To/i.test([x.fault.code, x.fault.reason, x.fault.detail, x.body].join(' '));
function switchEnvelope(r) { // keep the envelope namespace in sync with the SOAP version
  const to = r.soapVersion === '1.2' ? 'http://www.w3.org/2003/05/soap-envelope' : 'http://schemas.xmlsoap.org/soap/envelope/';
  r.body = r.body.replace(/http:\/\/schemas\.xmlsoap\.org\/soap\/envelope\/|http:\/\/www\.w3\.org\/2003\/05\/soap-envelope/g, to);
}

function pickAttachment(cb) {
  const i = document.createElement('input'); i.type = 'file';
  i.onchange = () => {
    const f = i.files[0]; if (!f) return;
    if (f.size > 10 << 20) return toast('File is larger than 10 MB: use its path instead', true);
    const r = new FileReader(); r.onload = () => cb(f.name, f.type, String(r.result).split(',')[1] || ''); r.readAsDataURL(f);
  }; i.click();
}
// The list is stored in owner only once a file is added: looking at a request must not change it.
function attachEditor(host, owner, onchange) {
  const list = owner.attachments || [];
  const draw = () => {
    host.innerHTML = '';
    list.forEach((a, i) => {
      const row = div('asrt'); row.style.alignItems = 'center';
      row.innerHTML = `<input style="width:110px" placeholder="name" value="${esc(a.name)}" title="Referenced as \${attachment:name}"><input style="width:150px" placeholder="content type (auto)" value="${esc(a.contentType)}">
        <input style="flex:1" placeholder="file path on this machine…" value="${esc(a.file)}"><button class="ghost small" title="Embed a file from your computer">Choose…</button><button class="ghost small" title="Copy placeholder">⧉</button><button class="ghost small">✕</button>`;
      const [n, t, f] = row.querySelectorAll('input'); const [ch, cp, rm] = row.querySelectorAll('button');
      n.oninput = () => { a.name = n.value; onchange(); }; t.oninput = () => { a.contentType = t.value; onchange(); };
      f.oninput = () => { a.file = f.value; if (f.value) { a.base64 = ''; } onchange(); };
      if (a.base64) { f.placeholder = `embedded: ${a.filename || 'file'} (${Math.round(a.base64.length * 0.75 / 1024)} KB)`; }
      ch.onclick = () => pickAttachment((fn, ty, b64) => { a.base64 = b64; a.file = ''; a.filename = fn; if (!a.name) a.name = fn.replace(/\W+/g, '_'); if (!a.contentType) a.contentType = ty; onchange(); draw(); });
      cp.onclick = () => navigator.clipboard.writeText('${attachment:' + a.name + '}').then(() => toast('Placeholder copied — paste it into the body'));
      rm.onclick = () => { list.splice(i, 1); onchange(); draw(); };
      host.append(row);
    });
    const b = document.createElement('button'); b.className = 'ghost small'; b.textContent = '+ Add attachment';
    b.onclick = () => { owner.attachments = list; list.push({ name: 'file' + (list.length + 1), contentType: '', file: '', base64: '' }); onchange(); draw(); }; host.append(b);
  }; draw();
}
function attPane(body, r) {
  body.innerHTML = `<div class="grid2">${field('Packaging', '<select id="pkg"><option value="">None (plain XML)</option><option value="mtom">MTOM / XOP (multipart/related)</option><option value="swa">SOAP with Attachments (SwA)</option></select>')}
    ${field('Auto-optimize base64', '<div class="check"><input id="thr" type="number" style="width:110px"> characters or more (MTOM; 0 = off)</div>')}</div>
    <p class="muted">Put <code>\${attachment:name}</code> where the binary belongs. MTOM: it must be the whole text of a base64Binary element — it is sent as a binary part with an <code>xop:Include</code> (after any signing/encryption, which see the inline base64 form). SwA: it becomes a <code>cid:</code> reference for your href/swaRef element. Attachments that are not referenced travel as extra parts.</p><div id="atl"></div>`;
  bind(body, r, { pkg: 'packaging', thr: 'mtomThreshold' });
  attachEditor($('#atl', body), r, save);
}

function kvTable(host, list, onchange, kp = 'Name', vp = 'Value') {
  host.innerHTML = '';
  const t = document.createElement('table'); t.className = 'kv'; host.append(t);
  const draw = () => {
    t.innerHTML = '';
    list.forEach((row, i) => {
      const tr = document.createElement('tr');
      tr.innerHTML = `<td><input placeholder="${kp}" value="${esc(row.k)}"></td><td><input placeholder="${vp}" value="${esc(row.v)}"></td><td style="width:30px"><button class="ghost small">✕</button></td>`;
      const [a, b] = tr.querySelectorAll('input');
      a.oninput = () => { row.k = a.value; onchange(); }; b.oninput = () => { row.v = b.value; onchange(); };
      tr.querySelector('button').onclick = () => { list.splice(i, 1); onchange(); draw(); };
      t.append(tr);
    });
    const tr = document.createElement('tr'); tr.innerHTML = '<td colspan=3><button class="ghost small">+ Add</button></td>';
    tr.querySelector('button').onclick = () => { list.push({ k: '', v: '' }); draw(); };
    t.append(tr);
  };
  draw();
}
// Descriptions are plain text, for the people who work with a project.
const tipOf = x => String(x?.description || '').slice(0, 600);
function descriptionBox(o, placeholder) {
  const t = document.createElement('textarea'); t.className = 'desc'; t.placeholder = placeholder; t.setAttribute('aria-label', 'Description');
  t.value = o.description ?? '';
  t.oninput = () => { if (t.value) o.description = t.value; else delete o.description; save(); };
  t.onchange = renderTree; // the tooltips
  return t;
}
function descriptionPane(body, o, placeholder) { const t = descriptionBox(o, placeholder); t.classList.add('fill'); body.append(t); }
// descriptionFold takes a line until there is something to read.
function descriptionFold(o, placeholder, key) {
  const d = document.createElement('details'); d.className = 'desc-fold'; d.open = descOpen[key] ?? !!o.description;
  d.innerHTML = '<summary class="muted">Description</summary>'; d.append(descriptionBox(o, placeholder));
  d.ontoggle = () => { descOpen[key] = d.open; };
  return d;
}
const descOpen = {}; // what was opened or closed by hand
function headersPane(body, r) {
  body.innerHTML = `<div class="fold-group"><h4>HTTP headers <span class="muted">Content-Type and SOAPAction come from the SOAP version</span></h4><div id="kv"></div></div>
    <div class="fold-list">${foldHTML('req.opts', 'Request options', '<div id="topts"></div>')}</div>`;
  kvTable($('#kv', body), r.headers, save);
  transportOptions($('#topts', body), r);
  const t = r.transport || {};
  wireFolds(body, { 'req.opts': () => joinOn(t.encoding && t.encoding.toUpperCase(), t.timeoutSec && `timeout ${t.timeoutSec} s`, t.followRedirects === false && 'no redirects', t.followRedirects === true && 'follow redirects', t.skipAction && 'no SOAPAction', t.escapeXml && 'escape variables', r.validateBeforeSend && 'validate first') || 'defaults' });
}
function field(label, html) { return `<label>${label}</label><div>${html}</div>`; }
function authPane(body, r) {
  const a = r.auth;
  body.innerHTML = `<div class="grid2">${field('Type', `<select id="at"><option value="none">None</option><option value="basic">HTTP Basic</option><option value="bearer">Bearer token</option><option value="digest">HTTP Digest</option><option value="ntlm">NTLM (v2)</option></select>`)}
   <div class="full" id="af"></div></div>`;
  const sel = $('#at', body); sel.add(new Option('Kerberos / SPNEGO','kerberos')); sel.value = a.type;
  const draw = () => {
    const f = $('#af', body);
    if (a.type === 'basic' || a.type === 'digest') f.innerHTML = `<div class="grid2">${field('Username', '<input id="u">')}${field('Password', '<input id="p" type="password">')}</div>`;
    else if (a.type === 'ntlm') f.innerHTML = `<div class="grid2">${field('Username', '<input id="u" placeholder="user, DOMAIN\\user or user@domain">')}${field('Password', '<input id="p" type="password">')}${field('Domain', '<input id="d" placeholder="optional">')}</div>`;
    else if (a.type === 'kerberos') f.innerHTML = `<div class="grid2">${field('Username', '<input id="u" placeholder="user@REALM">')}${field('Password', '<input id="p" type="password">')}${field('Realm', '<input id="d" placeholder="Default from krb5.conf">')}</div><p class="muted">Uses KRB5_CONFIG and the endpoint’s HTTP service principal. Redirects stop at the first response.</p>`;
    else if (a.type === 'bearer') f.innerHTML = `<div class="grid2">${field('Token', '<input id="t">')}</div>`;
    else f.innerHTML = '';
    bind(f, a, { u: 'username', p: 'password', t: 'token', d: 'domain' });
  };
  sel.onchange = () => { a.type = sel.value; save(); draw(); }; draw();
}
// Number fields hold whole numbers, as the Go side does. Those with step="any" may have decimals.
function wholeNumber(el) { const n = +el.value || 0; return el.step === 'any' ? n : Math.max(-2147483648, Math.min(2147483647, Math.round(n))); }
function bind(root, obj, map) {
  for (const [id, key] of Object.entries(map)) { const el = $('#' + id, root); if (!el) continue; if (el.type === 'checkbox') { el.checked = !!obj[key]; el.onchange = () => { obj[key] = el.checked; save(); }; } else { el.value = obj[key] ?? ''; el.oninput = el.onchange = () => { obj[key] = el.type === 'number' ? wholeNumber(el) : el.value; save(); }; } }
}
// ---------- folds: collapsible sections with a status line and an optional on/off switch ----------
const foldState = (() => { try { return JSON.parse(localStorage.getItem('soapdeck.folds') || '{}'); } catch { return {}; } })();
function foldHTML(key, title, body, sw, open) {
  return `<div class="fold" data-fold="${key}"${sw ? ` data-sw="${sw}"` : ''}${open ? ' data-open="1"' : ''}><div class="fold-h"><button type="button" class="fold-t" aria-expanded="false"><span class="chev">${icon('chevron')}</span><span class="fold-name">${title}</span><span class="fold-s"></span></button>` +
    (sw ? `<label class="switch" title="Turn ${title} on or off"><input type="checkbox" id="${sw}" aria-label="${title}"><span></span></label>` : '') +
    `</div><div class="fold-b">${body}</div></div>`;
}
// wireFolds opens a section when its feature is on (or as the user last left it) and keeps its status line current.
function wireFolds(root, status = {}) {
  root.querySelectorAll('.fold').forEach(f => {
    const key = f.dataset.fold, sw = f.dataset.sw ? $('#' + f.dataset.sw, f) : null, t = $('.fold-t', f), st = $('.fold-s', f);
    const paint = () => {
      const on = sw ? sw.checked : true;
      f.classList.toggle('on', !!sw && on); f.classList.toggle('off', !!sw && !on);
      st.textContent = status[key] ? status[key](on) : sw ? (on ? 'On' : 'Off') : '';
    };
    const setOpen = o => { f.classList.toggle('open', o); t.setAttribute('aria-expanded', String(o)); };
    setOpen(key in foldState ? foldState[key] : sw ? sw.checked : !!f.dataset.open);
    t.onclick = () => { const o = !f.classList.contains('open'); setOpen(o); foldState[key] = o; localStorage.setItem('soapdeck.folds', JSON.stringify(foldState)); };
    if (sw) sw.addEventListener('change', () => { if (sw.checked) setOpen(true); });
    f.addEventListener('input', paint); f.addEventListener('change', paint); paint();
  });
}
const joinOn = (...xs) => xs.filter(Boolean).join(' · ');
function secPane(body, r) {
  const s = r.security;
  r.verify = r.verify || {}; r.decrypt = r.decrypt || {};
  const keyRefs = '<option value="bst">BinarySecurityToken</option><option value="issuerSerial">Issuer name + serial</option><option value="ski">Subject Key Identifier</option><option value="thumbprint">SHA-1 thumbprint</option>';
  const identity = (tls, p12, p12p, cf, kf, kp, what) => `
    ${field('Key source', `<label class="check"><input type="checkbox" id="${tls}"> Use the connection profile’s client certificate</label>`)}
    ${field('PKCS#12 file', `<div class="row-inline"><input id="${p12}" placeholder="path to .p12 / .pfx"><input id="${p12p}" type="password" placeholder="password" style="max-width:150px"></div>`)}
    ${field('or PEM files', `<div class="row-inline"><input id="${cf}" placeholder="${what}.crt"><input id="${kf}" placeholder="${what}.key"><input id="${kp}" type="password" placeholder="key password" style="max-width:150px"></div>`)}`;
  body.innerHTML = `
  <div class="fold-group"><h4>Outgoing request <span class="muted">headers added to the SOAP envelope when you send</span></h4><div class="fold-list">
   ${foldHTML('sec.ut', 'UsernameToken', `<div class="grid2">
     ${field('Username', '<input id="un" autocomplete="off">')}${field('Password', '<input id="pw" type="password" autocomplete="off">')}
     ${field('Password type', '<select id="pt"><option value="text">PasswordText</option><option value="digest">PasswordDigest (SHA-1)</option></select>')}
     ${field('Include', '<div class="checks"><label><input type="checkbox" id="nn"> Nonce</label><label><input type="checkbox" id="cr"> Created</label></div>')}</div>`, 'ut')}
   ${foldHTML('sec.ts', 'Timestamp', `<div class="grid2">
     ${field('Expires after', '<div class="row-inline"><input id="ttl" type="number" min="1" style="max-width:110px" placeholder="300"><span class="muted">seconds</span></div>')}</div>`, 'ts')}
   ${foldHTML('sec.wsa', 'WS-Addressing', `<div class="grid2">
     ${field('Version', '<select id="wav"><option value="">W3C 1.0 (2005/08)</option><option value="2004/08">Member Submission (2004/08)</option></select>')}
     ${field('To', '<input id="to" placeholder="the endpoint; “none” leaves it out">')}
     ${field('Action', '<input id="waa" placeholder="the SOAPAction">')}
     ${field('MessageID', '<input id="wam" placeholder="random urn:uuid; “none” leaves it out">')}
     <div class="sub-h">Optional headers</div>
     ${field('ReplyTo', '<input id="wrt" placeholder="anonymous">')}
     ${field('FaultTo', '<input id="wft">')}${field('From', '<input id="waf">')}${field('RelatesTo', '<input id="war">')}
     ${field('mustUnderstand', '<label class="check"><input type="checkbox" id="wmu"> Set on the addressing headers</label>')}</div>`, 'wa')}
   ${foldHTML('sec.rm', 'WS-ReliableMessaging 1.1', `<p class="muted" style="margin-top:0">Each send creates a sequence, sends the message, waits for the acknowledgement and terminates the sequence. It adds WS-Addressing 1.0 and two control requests; nothing is retried.</p>`, 'rm')}
   ${foldHTML('sec.sig', 'XML Signature', `<div class="grid2">
     ${field('Sign', '<div class="checks"><label><input type="checkbox" id="sb"> Body</label><label><input type="checkbox" id="sts"> Timestamp</label><label><input type="checkbox" id="sad"> Addressing headers</label></div>')}
     ${identity('utls', 'sp12', 'sp12p', 'scf', 'skf', 'skp', 'signer')}
     ${field('Hash', '<select id="dg"><option value="sha256">SHA-256</option><option value="sha1">SHA-1 (legacy)</option><option value="sha384">SHA-384</option><option value="sha512">SHA-512</option></select>')}
     ${field('Key reference', `<select id="kr">${keyRefs.replace('BinarySecurityToken', 'BinarySecurityToken (certificate in the message)')}</select>`)}</div>
     <p class="muted">Exclusive c14n with RSA or ECDSA keys. The signature goes last in the Security header; the Raw request tab shows the signed message.</p>`, 'sg')}
   ${foldHTML('sec.enc', 'XML Encryption', `<div class="grid2">
     ${field('Encrypt', '<div class="checks"><label><input type="checkbox" id="eb"> Body content</label><label><input type="checkbox" id="eut"> UsernameToken</label></div>')}
     ${field('Recipient certificate', '<input id="ecf" placeholder="the service’s public certificate (PEM)">')}
     ${field('Data cipher', '<select id="bk"><option value="aes256-cbc">AES-256-CBC</option><option value="aes128-cbc">AES-128-CBC</option><option value="aes192-cbc">AES-192-CBC</option><option value="aes256-gcm">AES-256-GCM</option><option value="aes128-gcm">AES-128-GCM</option></select>')}
     ${field('Key transport', '<div class="row-inline"><select id="kt"><option value="rsa-oaep">RSA-OAEP (xmlenc11)</option><option value="rsa-oaep-mgf1p">RSA-OAEP MGF1P (SHA-1)</option><option value="rsa-1_5">RSA-1.5 (legacy)</option></select><select id="od"><option value="sha256">SHA-256 digest</option><option value="sha1">SHA-1 digest</option><option value="sha512">SHA-512 digest</option></select></div>')}
     ${field('Key reference', `<select id="ekr">${keyRefs}</select>`)}
     ${field('With signing', '<select id="eord"><option value="sign">Sign, then encrypt</option><option value="enc">Encrypt, then sign</option></select>')}</div>`, 'ee')}
  </div></div>
  <div class="fold-group"><h4>Response <span class="muted">checks on what the service sends back</span></h4><div class="fold-list">
   ${foldHTML('sec.vf', 'Verify signature', `<div class="grid2">
     ${field('Require', '<div class="checks"><label><input type="checkbox" id="vrs"> A signature</label><label><input type="checkbox" id="vrb"> Signed Body</label><label><input type="checkbox" id="vts"> Fresh Timestamp</label></div>')}
     ${field('Trusted signer', '<input id="vcf" placeholder="pinned certificate (PEM): the signer must be exactly this one">')}
     ${field('or CA file', '<input id="vca" placeholder="ca.pem: the signer’s certificate must chain to it">')}</div>`, 'vf')}
   ${foldHTML('sec.de', 'Decrypt', `<div class="grid2">${identity('dtls', 'dp12', 'dp12p', 'dcf', 'dkf', 'dkp', 'client')}</div>`, 'de')}
  </div></div>
  <label class="check muted" style="font-size:var(--fs-sm)"><input type="checkbox" id="mu"> Set mustUnderstand on the Security header</label>`;

  bind(body, s, { ee: 'encrypt', eb: 'encryptBody', eut: 'encryptUsernameToken', ecf: 'encryptCertFile', bk: 'blockAlg', kt: 'keyTransport', od: 'oaepDigest', ekr: 'encKeyRef' });
  $('#bk', body).value = s.blockAlg || 'aes256-cbc'; $('#kt', body).value = s.keyTransport || 'rsa-oaep'; $('#od', body).value = s.oaepDigest || 'sha256'; $('#ekr', body).value = s.encKeyRef || 'bst';
  $('#eord', body).value = s.encryptFirst ? 'enc' : 'sign'; $('#eord', body).onchange = e => { s.encryptFirst = e.target.value === 'enc'; save(); };
  $('#ee', body).addEventListener('change', e => { if (e.target.checked && s.encryptBody === undefined) { s.encryptBody = true; $('#eb', body).checked = true; save(); } });
  bind(body, r.decrypt, { de: 'enabled', dtls: 'useTlsIdentity', dp12: 'p12File', dp12p: 'p12Password', dcf: 'certFile', dkf: 'keyFile', dkp: 'keyPassword' });
  bind(body, r.verify, { vf: 'enabled', vrs: 'requireSignature', vrb: 'requireBody', vts: 'checkTimestamp', vcf: 'certFile', vca: 'caFile' });
  $('#vf', body).addEventListener('change', e => { if (e.target.checked && r.verify.requireBody === undefined) { r.verify.requireBody = true; $('#vrb', body).checked = true; save(); } });
  bind(body, s, { sg: 'sign', sb: 'signBody', sts: 'signTimestamp', sad: 'signAddressing', utls: 'useTlsIdentity', sp12: 'signP12File', sp12p: 'signP12Password', scf: 'signCertFile', skf: 'signKeyFile', skp: 'signKeyPassword', dg: 'digestAlg', kr: 'keyRef' });
  $('#dg', body).value = s.digestAlg || 'sha256'; $('#kr', body).value = s.keyRef || 'bst';
  $('#sg', body).addEventListener('change', e => { if (e.target.checked && s.signBody === undefined) { s.signBody = true; $('#sb', body).checked = true; save(); } });
  bind(body, s, { rm:'reliable', ut: 'usernameToken', un: 'username', pw: 'password', pt: 'passwordType', nn: 'nonce', cr: 'created', ts: 'timestamp', ttl: 'ttlSeconds', mu: 'mustUnderstand', wa: 'addressing', to: 'to', wav: 'wsaVersion', waa: 'wsaAction', wam: 'wsaMessageId', war: 'wsaRelatesTo', waf: 'wsaFrom', wrt: 'wsaReplyTo', wft: 'wsaFaultTo', wmu: 'wsaMustUnderstand' });
  const keySrc = (tls, p12, cf) => tls ? 'connection certificate' : p12 ? 'PKCS#12' : cf ? 'PEM files' : 'no key yet';
  const ALG = { 'aes256-cbc': 'AES-256-CBC', 'aes128-cbc': 'AES-128-CBC', 'aes192-cbc': 'AES-192-CBC', 'aes256-gcm': 'AES-256-GCM', 'aes128-gcm': 'AES-128-GCM' };
  wireFolds(body, {
    'sec.ut': on => on ? joinOn(s.username || 'no username', s.passwordType === 'digest' ? 'digest' : 'text', s.nonce && 'nonce', s.created && 'created') : 'Off',
    'sec.ts': on => on ? `expires after ${s.ttlSeconds || 300} s` : 'Off',
    'sec.wsa': on => on ? joinOn(s.wsaVersion === '2004/08' ? '2004/08' : '1.0', s.to === 'none' ? 'no To' : s.to ? 'To ' + s.to : 'To endpoint', s.wsaMustUnderstand && 'mustUnderstand') : 'Off',
    'sec.rm': on => on ? 'one sequence per send' : 'Off',
    'sec.sig': on => on ? joinOn([s.signBody && 'Body', s.signTimestamp && 'Timestamp', s.signAddressing && 'Addressing'].filter(Boolean).join(', ') || 'nothing selected', (s.digestAlg || 'sha256').toUpperCase().replace('SHA', 'SHA-'), keySrc(s.useTlsIdentity, s.signP12File, s.signCertFile)) : 'Off',
    'sec.enc': on => on ? joinOn([s.encryptBody && 'Body', s.encryptUsernameToken && 'UsernameToken'].filter(Boolean).join(', ') || 'nothing selected', ALG[s.blockAlg || 'aes256-cbc'], s.encryptCertFile ? '' : 'no recipient certificate') : 'Off',
    'sec.vf': on => on ? joinOn(r.verify.requireSignature && 'signature required', r.verify.requireBody && 'Body signed', r.verify.checkTimestamp && 'timestamp', r.verify.certFile ? 'pinned signer' : r.verify.caFile ? 'CA' : 'any signer') : 'Off',
    'sec.de': on => on ? keySrc(r.decrypt.useTlsIdentity, r.decrypt.p12File, r.decrypt.certFile) : 'Off',
  });
  // keep the tab's "on" dot in step with the switches
  body.addEventListener('change', () => {
    const tab = [...document.querySelectorAll('#editor .sub a')].find(a => a.firstChild && a.firstChild.textContent === 'WS-Security'); if (!tab) return;
    const on = s.usernameToken || s.timestamp || s.addressing || s.reliable || s.sign || s.encrypt || r.verify.enabled || r.decrypt.enabled;
    const d = tab.querySelector('.dot'); if (on && !d) tab.insertAdjacentHTML('beforeend', '<span class="dot" title="On"></span>'); else if (!on && d) d.remove();
  });
}
function asrtPane(body, r) { assertionEditor(body, r.assertions, save); }

// ---------- send / response ----------
function buildRequest(p, r) {
  const prof = profileFor(p, r) || { tls: {}, proxy: '', timeoutSec: 60 };
  const st = ST(), headers = {};
  if ((st.userAgent || '').trim()) headers['User-Agent'] = st.userAgent.trim();
  (st.headers || []).forEach(h => { if (h.k) headers[h.k] = h.v; }); // app-wide headers; the request's own win
  r.headers.forEach(h => { if (h.k) headers[h.k] = h.v; });
  return {
    endpoint: r.endpoint, action: r.action, soapVersion: r.soapVersion, body: r.body, headers, transport:r.transport,
    auth: r.auth, security: r.security, verify: r.verify || {}, decrypt: r.decrypt || {}, attachments: (r.attachments || []).map(a => ({ name: a.name, contentType: a.contentType, file: a.file, base64: a.base64, contentId: a.contentId })), packaging: r.packaging || '', mtomThreshold: +r.mtomThreshold || 0, tls: prof.tls || {}, proxy: prof.proxy || '', timeoutSec: prof.timeoutSec || +st.timeoutSec || 60, followRedirects: st.followRedirects !== false,
  };
}
const inflight = {}; // request id -> { t0, timer }
const SPIN = '<span class="spin" aria-hidden="true"></span>';
function paintBusy() { // keep the Send button and progress bar in step with the active request
  const f = inflight[activeReq], btn = $('#send'), bar = btn && btn.closest('.urlbar');
  if (!btn) return;
  btn.disabled = !!f; if (bar) bar.classList.toggle('busy', !!f);
  $('#cancel')?.classList.toggle('hidden', !f);
  btn.innerHTML = f ? `${SPIN} Sending… <span class="el">${((Date.now() - f.t0) / 1000).toFixed(1)}s</span>` : `${icon('send')} Send`;
  const ph = $('#sendwait .el'); if (ph && f) ph.textContent = ((Date.now() - f.t0) / 1000).toFixed(1) + 's';
}
async function send(p, r) {
  if (inflight[r.id]) return;
  const ctl = new AbortController();
  inflight[r.id] = { t0: Date.now(), timer: setInterval(paintBusy, 100), ctl };
  paintBusy();
  const w = $('#respane'); if (w) { w.innerHTML = ''; renderResponse(w, r, ui[r.id]); }
  try {
    results[r.id] = await api('send', { body: { request: buildRequest(p, r), validateBeforeSend:r.validateBeforeSend, vars: envVars(), assertions: r.assertions, source: p.source || '', sourceReview: !!p.sourceReview, ...(profileOf(p) && { sourceConn: { tls: profileOf(p).tls || {}, proxy: profileOf(p).proxy || '' } }), opKey: r.opKey || '', meta: { projectId: p.id, requestId: r.id, name: r.name }, history: { enabled: ST().history !== false, keep: +ST().historyKeep || 5000 } }, signal: ctl.signal });
    ui[r.id].res = ui[r.id].res === 'tls' ? 'tls' : 'body';
  } catch (e) {
    if (e.name === 'AbortError') toast('Request cancelled'); // keep the previous response on screen
    else results[r.id] = { error: e.message };
  }
  clearInterval(inflight[r.id].timer); delete inflight[r.id];
  if (activeReq === r.id) renderEditor();
}
const cancelSend = r => { const f = inflight[r.id]; if (f) f.ctl.abort(); };
function renderResponse(pane, r, u) {
  const res = results[r.id]; const x0 = res && res.response;
  const nAtt = (x0 && x0.attachments || []).length, as0 = (res && res.assertions) || [];
  const tabs = [['body', 'Response'], ['hdr', 'Headers'], ['raw', 'Raw request']];
  if (nAtt) tabs.push(['att', 'Attachments', `<span class="n">${nAtt}</span>`]);
  if (x0 && (x0.signature || x0.decryption)) tabs.push(['sig', 'Security', x0.signature ? `<span class="dot" style="background:var(${x0.signature.valid ? '--ok' : '--bad'})"></span>` : '']);
  if (x0 && x0.tls) tabs.push(['tls', 'TLS']);
  tabs.push(['as', 'Assertions', as0.length ? `<span class="n" style="color:var(${as0.every(z => z.pass) ? '--ok' : '--bad'})">${as0.filter(z => z.pass).length}/${as0.length}</span>` : '']);
  if (x0 && !tabs.some(t => t[0] === u.res)) u.res = 'body';
  pane.append(subTabs(tabs, u.res, k => { u.res = k; renderEditor(); }));
  const body = div('body');
  if (inflight[r.id]) { const st = div('strip stat'); st.innerHTML = '<span class="muted">Waiting for the server…</span>'; pane.append(st); body.innerHTML = `<div class="placeholder" id="sendwait"><span class="spin big"></span><div>Sending request… <span class="el">0.0s</span></div><button class="small danger" id="wcancel">${icon('stop')} Cancel</button></div>`; $('#wcancel', body).onclick = () => cancelSend(r); pane.append(body); return; }
  if (!res) { const st = div('strip stat'); st.innerHTML = '<span class="muted">No response yet</span>'; pane.append(st); body.innerHTML = `<div class="placeholder">${icon('send')}<div>Press <b>Send</b> or <kbd>Ctrl</kbd> <kbd>Enter</kbd></div></div>`; pane.append(body); return; }
  if (res.error) { const st = div('strip stat'); st.innerHTML = '<span class="pill r">Error</span>'; pane.append(st); body.innerHTML = `<pre class="xml err">${esc(res.error)}</pre>`;
    if (/x509|tls:|certificate|handshake/i.test(res.error)) {
      const tip = div('', `<div style="margin:12px 0"><div class="muted" style="margin-bottom:8px">This looks like a TLS / certificate problem. The connection tester shows the server’s certificate chain, whether it is trusted, and whether it wants a client certificate (mTLS).</div><button class="primary" id="diag">Diagnose connection…</button></div>`);
      body.append(tip); $('#diag', body).onclick = () => diagnoseTls(r);
    }
    pane.append(body); return; }
  const x = res.response;
  const cls = x.status < 300 ? 'g' : x.status < 500 ? 'y' : 'r';
  const st = div('strip stat');
  st.innerHTML = `<span class="pill ${cls}">${esc(x.statusText)}</span><span>${x.durationMs} ms</span><span>${(x.size / 1024).toFixed(1)} KB</span>${x.fault ? '<span class="pill r">SOAP Fault</span>' : ''}${x.decryption && x.decryption.encrypted ? `<span class="pill ${x.decryption.success ? 'g' : 'r'}">${x.decryption.success ? '🔓 decrypted' : '🔒 decryption FAILED'}</span>` : ''}${x.signature ? `<span class="pill ${x.signature.valid ? (x.signature.signed ? 'g' : 'y') : 'r'}">${x.signature.signed ? (x.signature.valid ? '🔏 signature valid' : '🔏 signature INVALID') : (x.signature.valid ? 'unsigned' : 'unsigned ✘')}</span>` : ''}${x.tls ? `<span class="muted">${esc(x.tls.version)}${x.tls.clientCertConfigured ? ' · mTLS' : ''}</span>` : ''}`;
  pane.append(st);
  const a = res.assertions || [];
  if (a.length) { const ok = a.every(z => z.pass); st.insertAdjacentHTML('beforeend', `<span class="pill ${ok ? 'g' : 'r'}">${a.filter(z => z.pass).length}/${a.length} assertions</span>`); }
  if (u.res === 'body') {
    let h = '';
    const plain = x.decryptedBody && !u.rawBody;
    if (x.decryptedBody) h += `<div style="margin-bottom:8px"><button class="ghost small" id="tgl">${plain ? 'Showing decrypted — show as received' : 'Showing as received (encrypted) — show decrypted'}</button></div>`;
    if (x.fault) h += `<div class="err" style="margin-bottom:8px"><b>${esc(x.fault.code)}</b>: ${esc(x.fault.reason)}${x.fault.detail ? `<br><span class="muted">${esc(x.fault.detail)}</span>` : ''}</div>`;
    const fixWsa = needsAddressing(x) && !(r.security && r.security.addressing);
    if (fixWsa) h += `<div class="tip">${icon('alert')}<div><b>The service expects WS-Addressing headers.</b> It compares the SOAP action with a <code>wsa:Action</code> header that this request does not send.<br><button class="primary small" id="wsafix">${icon('send')} Enable WS-Addressing and resend</button></div></div>`;
    body.className = 'body cv-host';
    if (h) { const nt = div('cv-note'); nt.innerHTML = h; body.append(nt); }
    const ct = Object.entries(x.headers || {}).find(([k]) => k.toLowerCase() === 'content-type');
    const isHtml = /html/i.test(ct ? ct[1] : '') || /^\s*(<!DOCTYPE html|<html[\s>])/i.test(x.body || '');
    body.append(codeView(plain ? x.decryptedBody : x.body, { preview: isHtml && !plain }));
    const tg = $('#tgl', body); if (tg) tg.onclick = () => { u.rawBody = !u.rawBody; renderEditor(); };
    const wf = $('#wsafix', body); if (wf) wf.onclick = () => { r.security = r.security || {}; r.security.addressing = true; save(); const f = findReq(r.id); if (f) send(f.p, f.r); };
  } else if (u.res === 'hdr') {
    body.innerHTML = '<div class="section">Response headers</div>' + kvRo(x.headers);
  } else if (u.res === 'raw') {
    body.innerHTML = `<div class="section">POST ${esc(x.sentUrl)}</div>${kvRo(x.sentHeaders)}${x.sentParts ? `<div class="section" style="margin-top:12px">MIME parts</div>` + x.sentParts.map(p => `<div class="muted">${esc(p.contentId)} · ${esc(p.contentType)} · ${p.size} B${p.root ? ' · root' : ''}${p.xop ? ' · XOP' : ''}</div>`).join('') : ''}<div class="section" style="margin-top:12px">Body as sent</div><div id="sentcv" style="border:1px solid var(--line);border-radius:6px;overflow:hidden;height:340px;display:flex"></div>`;
    $('#sentcv', body).append(codeView(x.sentBody));
  } else if (u.res === 'att') {
    const at = x.attachments || [];
    body.innerHTML = at.length ? '<table class="kv"><tr class="muted"><td>Content-ID</td><td>Type</td><td>Size</td><td></td></tr>' + at.map((a, i) => `<tr><td>${esc(a.contentId)}${a.xop ? ' <span class="badge">XOP</span>' : ''}</td><td>${esc(a.contentType)}</td><td>${a.size} B</td><td>${a.data ? `<button class="ghost small" data-dl="${i}">Download</button> <button class="ghost small" data-pv="${i}">Preview</button>` : '<span class="muted">too large</span>'}</td></tr>`).join('') + '</table><div id="pv"></div>' : '<div class="muted">This response has no attachments (it is not a multipart message).</div>';
    body.querySelectorAll('[data-dl]').forEach(b => b.onclick = () => { const a = at[b.dataset.dl]; const bytes = Uint8Array.from(atob(a.data), c => c.charCodeAt(0)); const l = document.createElement('a'); l.href = URL.createObjectURL(new Blob([bytes], { type: (a.contentType || '').split(';')[0] || 'application/octet-stream' })); l.download = a.contentId.split('@')[0] || 'attachment'; l.click(); });
    body.querySelectorAll('[data-pv]').forEach(b => b.onclick = () => { const a = at[b.dataset.pv]; const pv = $('#pv', body); const ty = (a.contentType || '').split(';')[0];
      if (ty.startsWith('image/')) pv.innerHTML = `<img style="max-width:100%;margin-top:10px" src="data:${esc(ty)};base64,${a.data}">`;
      else { let t; try { t = new TextDecoder('utf-8', { fatal: true }).decode(Uint8Array.from(atob(a.data), c => c.charCodeAt(0))); } catch (e) { t = null; } pv.innerHTML = t === null ? `<div class="muted" style="margin-top:10px">Binary content — first bytes (hex): ${[...atob(a.data).slice(0, 48)].map(c => c.charCodeAt(0).toString(16).padStart(2, '0')).join(' ')}</div>` : `<pre class="xml" style="margin-top:10px">${esc(t.slice(0, 20000))}</pre>`; } });
  } else if (u.res === 'sig') {
    const sg = x.signature, dc = x.decryption;
    const mark = c => `<div class="${c.status === 'ok' ? 'ok' : c.status === 'warn' ? '' : 'err'}" style="${c.status === 'warn' ? 'color:var(--warn)' : ''}">${c.status === 'ok' ? '✔' : c.status === 'warn' ? '⚠' : '✘'} ${esc(c.name)} <span class="muted">${esc(c.detail || '')}</span></div>`;
    let pre = '';
    if (dc && dc.encrypted) pre = `<div class="section">Decryption</div>` + dc.checks.map(mark).join('') + '<div style="height:14px"></div>';
    else if (dc) pre = '<div class="muted" style="margin-bottom:10px">Decryption is on, but this response contained no encrypted data.</div>';
    if (!sg) body.innerHTML = pre + '<div class="muted">Signature verification is off. Turn on <b>Verify signature</b> on the request’s WS-Security tab.</div>';
    else body.innerHTML = pre + '<div class="section">Signature</div>' + `<div style="margin-bottom:10px"><span class="pill ${sg.valid ? 'g' : 'r'}">${sg.valid ? 'VALID' : 'NOT VALID'}</span> ${sg.signer ? `<span class="muted">signer</span> ${esc(sg.signer)}` : ''}</div>` +
      sg.checks.map(c => `<div class="${c.status === 'ok' ? 'ok' : c.status === 'warn' ? '' : 'err'}" style="${c.status === 'warn' ? 'color:var(--warn)' : ''}">${c.status === 'ok' ? '✔' : c.status === 'warn' ? '⚠' : '✘'} ${esc(c.name)} <span class="muted">${esc(c.detail || '')}</span></div>`).join('') +
      (sg.signedParts?.length ? `<div class="section" style="margin-top:12px">Signed parts</div>${esc([...new Set(sg.signedParts)].join(', '))}` : '');
  } else if (u.res === 'tls') {
    if (!x.tls) body.innerHTML = '<div class="muted">Plain HTTP — no TLS.</div>';
    else body.innerHTML = `<div class="grid2">${field('Protocol', esc(x.tls.version))}${field('Cipher', esc(x.tls.cipherSuite))}${field('Client certificate', x.tls.clientCertConfigured ? '<span class="ok">configured, sent whenever the server asks</span>' : '<span class="muted">none configured</span>')}</div>` +
      x.tls.peerCertificates.map((c, i) => `<div class="section" style="margin-top:14px">Server certificate #${i}</div><div class="grid2">${field('Subject', esc(c.subject))}${field('Issuer', esc(c.issuer))}${field('Valid', esc(c.notBefore) + ' → ' + esc(c.notAfter))}${c.dnsNames ? field('SANs', esc(c.dnsNames.join(', '))) : ''}</div>`).join('');
  } else {
    body.innerHTML = a.map(z => `<div class="${z.pass ? 'ok' : 'err'}">${z.pass ? '✔' : '✘'} ${asrtLabel(z)} <span class="muted">— ${esc(z.message)}</span></div>`).join('') || '<div class="muted">No assertions.</div>';
  }
  pane.append(body);
}
function kvRo(o) { return '<table class="kv">' + Object.entries(o || {}).sort().map(([k, v]) => `<tr><td class="muted">${esc(k)}</td><td>${esc(v)}</td></tr>`).join('') + '</table>'; }

// ---------- mock services ----------
const mockSt = {};  // mock id -> {status, log, sel, open}
// A project has a mock service of its own, p.mock, and can have more of them in p.mocks, each with an id and a name.
// mockRef points at one: {p, more, id}. "more" is its id in p.mocks, "id" the one it runs under.
const mockRef = (p, more) => more ? { p, more, id: p.id + '/' + more } : { p, id: p.id };
const mocksOf = p => [mockRef(p), ...(p.mocks || []).map(m => mockRef(p, m.id))];
function checkMocks(p) { // in a project file that was edited by hand, they can be without an id or have the same one
  if (!p.mocks) return;
  const seen = new Set();
  p.mocks = (Array.isArray(p.mocks) ? p.mocks : []).filter(isObj);
  for (const m of p.mocks) { if (typeof m.id !== 'string' || !m.id || seen.has(m.id)) m.id = uid(); seen.add(m.id); m.tls = isObj(m.tls) ? m.tls : {}; }
}
function findMock(tab) { for (const p of ws.projects) for (const x of mocksOf(p)) if ('mock:' + x.id === tab) return x; return null; }
const mockName = x => String((x.more ? moreMock(x.p, x.more) : x.p.mock)?.name || 'Mock service');
const mockRuns = x => !!mockSt[x.id]?.status?.running;
function addMock(p) {
  const names = mocksOf(p).map(mockName); let n = 2; while (names.includes('Mock service ' + n)) n++;
  const m = { id: uid(), name: 'Mock service ' + n, ...blankMock() };
  (p.mocks ??= []).push(m); save(); openMock(mockRef(p, m.id));
}
function deleteMock(x) {
  const m = moreMock(x.p, x.more); if (!m) return;
  if (mockRuns(x)) stopMock(x).catch(() => { });
  closeTab('mock:' + x.id, true);
  removeItem(() => projectById(x.p.id) && (projectById(x.p.id).mocks ??= []), m, quoted(m.name), () => { renderTree(); renderTabs(); renderEditor(); });
}
function openMock(x) { const id = 'mock:' + x.id; if (!openTabs.includes(id)) openTabs.push(id); activeReq = id; renderTree(); renderTabs(); renderEditor(); }

// What the user did not set yet is a draft: a value that becomes part of the project (put) once it is changed and saved.
// Looking at the mock service does not change the project.
const drafts = new Map(); // projectId -> path -> {value, was, put}
function draft(p, path, make, put) {
  if (!drafts.has(p.id)) drafts.set(p.id, new Map());
  const of = drafts.get(p.id), fresh = make(), text = JSON.stringify(fresh), d = of.get(path);
  if (!d || (d.was !== text && JSON.stringify(d.value) === d.was)) of.set(path, { value: fresh, was: text, put });
  return of.get(path).value;
}
function takeDrafts() {
  for (const [id, of] of drafts) {
    const p = projectById(id); if (!p) { drafts.delete(id); continue; }
    for (const [path, d] of of) if (JSON.stringify(d.value) !== d.was) { of.delete(path); d.put(p, d.value); }
  }
}
const blankMock = () => ({ bind: '127.0.0.1', port: 0, path: '/', portKey: '', tls: { enabled: false, requireClientCert: false }, ops: {} });
const moreMock = (p, id) => (p.mocks || []).find(m => m.id === id);
const mockOf = x => x.more ? moreMock(x.p, x.more) || blankMock() : x.p.mock || draft(x.p, 'mock', blankMock, (p, v) => { p.mock = p.mock || v; });
const ownMock = (p, more) => more ? moreMock(p, more) || {} : p.mock || (p.mock = mockOf(mockRef(p))); // {}: it was deleted
const mockPart = (x, key, make) => mockOf(x)[key] || draft(x.p, `mock.${x.more || ''}.${key}`, make, (p, v) => { ownMock(p, x.more)[key] = v; });
function mockOps(x) {
  const m = models[x.p.id], mk = mockOf(x);
  const ports = (m.services || []).flatMap(s => (s.ports || []).map(pt => ({ pt, key: `${s.name}/${pt.name}` })));
  const sel = ports.find(x => x.key === mk.portKey) || ports[0];
  const ops = (sel ? (sel.pt.operations || []) : []).map(op => {
    const key = `${sel.key}/${op.name}`;
    const st = (mk.ops || {})[key] || draft(x.p, `op ${x.more || ''} ${key}`, () => ({ dispatch: 'match', responses: [{ name: 'Response 1', body: op.oneWay ? '' : op.response, status: op.oneWay ? 202 : 200, delayMs: 0, matchType: '', matchValue: '' }] }), (p, v) => { const mk = ownMock(p, x.more); (mk.ops = mk.ops || {})[key] = v; });
    return { op, key, st };
  });
  return { ports, ops, sel };
}
function mockConfig(x) {
  const { ops } = mockOps(x), mk = mockOf(x);
  return {
    id: x.id, project: x.p.id, name: mockName(x), bind: mk.bind || '127.0.0.1', port: +mk.port || 0, path: mk.path || '/', tls: mk.tls,
    sign: (() => { const m = mk.sign; if (!m) return undefined; const sg = !!m.enabled && (!!m.signBody || !!m.signTimestamp), en = !!m.encrypt;
      if (!sg && !en) return undefined;
      return { ...m, sign: sg, timestamp: !!m.enabled && !!m.signTimestamp, signBody: sg && !!m.signBody, signTimestamp: sg && !!m.signTimestamp, encrypt: en, encryptBody: en, encryptFirst: false }; })(),
    decrypt: mk.decrypt && mk.decrypt.enabled ? mk.decrypt : undefined,
    routes: ops.map(({ op, key, st }) => ({ opKey: key, action: op.action, inputNs: op.inputNs, inputName: op.inputName, dispatch: st.dispatch, expression: st.expression, defaultResponse: st.defaultResponse, responses: st.responses.map(r => ({ ...r, status: +r.status || 200, delayMs: +r.delayMs || 0 })) })),
  };
}
const mockPushT = {};
function mockChanged(x) {
  const mk = x.more ? moreMock(x.p, x.more) : x.p.mock;
  if (mk?.portKey && models[x.p.id]) { const { sel } = mockOps(x); if (sel) mk.portKey = sel.key; } // renamed in the WSDL: the one on the page
  save();
  if (mockRuns(x)) { clearTimeout(mockPushT[x.id]); mockPushT[x.id] = setTimeout(() => { if (mockRuns(x) && (!x.more || moreMock(x.p, x.more))) startMock(x, true); }, 400); }
}
async function startMock(x, hot) {
  const st = mockSt[x.id] = mockSt[x.id] || { status: {}, log: [] };
  const url = st.status.url;
  try { st.status = await api('mock/start', { body: mockConfig(x) }); pollMock(x); if (!hot || st.status.url !== url) toast('Mock listening on ' + st.status.url); }
  catch (e) { toast('Mock: ' + e.message, true); }
  renderTree(); renderTabs(); if ((!hot || st.status.url !== url) && activeReq === 'mock:' + x.id) renderEditor();
}
async function stopMock(x) {
  const st = mockSt[x.id] = mockSt[x.id] || { status: {}, log: [] };
  st.status = await api('mock/stop', { body: { id: x.id } });
  renderTree(); renderTabs(); if (activeReq === 'mock:' + x.id) renderEditor();
}
function pollMock(x) {
  const st = mockSt[x.id]; if (st.timer) return;
  st.timer = setInterval(async () => {
    if (!st.status.running) { clearInterval(st.timer); st.timer = 0; return; }
    try { const r = await api('mock/status?id=' + encodeURIComponent(x.id)); st.log = r.log; st.status = r.status; if (activeReq === 'mock:' + x.id) renderMockLog(x, true); } catch (e) { }
  }, 1200);
}

const SOAP_FAULT = { '1.1': '<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/">\n  <soapenv:Body>\n    <soapenv:Fault>\n      <faultcode>soapenv:Server</faultcode>\n      <faultstring>Simulated failure</faultstring>\n    </soapenv:Fault>\n  </soapenv:Body>\n</soapenv:Envelope>',
  '1.2': '<soapenv:Envelope xmlns:soapenv="http://www.w3.org/2003/05/soap-envelope">\n  <soapenv:Body>\n    <soapenv:Fault>\n      <soapenv:Code><soapenv:Value>soapenv:Receiver</soapenv:Value></soapenv:Code>\n      <soapenv:Reason><soapenv:Text xml:lang="en">Simulated failure</soapenv:Text></soapenv:Reason>\n    </soapenv:Fault>\n  </soapenv:Body>\n</soapenv:Envelope>' };

function renderMock(x, ed) {
  if (!models[x.p.id]) { ed.innerHTML = '<div class="empty">Loading WSDL…</div>'; return; }
  const { ports, ops, sel } = mockOps(x);
  const st = mockSt[x.id] = mockSt[x.id] || { status: {}, log: [] };
  const mk = mockOf(x), run = !!st.status.running;
  if (!st.sel || !ops.find(o => o.key === st.sel.key)) st.sel = ops[0] ? { key: ops[0].key, i: 0 } : null;
  ed.innerHTML = '';
  const bar = div('urlbar mock-bar');
  bar.innerHTML = `<span class="pill ${run ? 'g' : 'y'}">${run ? 'Running' : 'Stopped'}</span>
    <input id="mname" aria-label="Name" title="Name of this mock service" placeholder="Mock service">
    <select id="mport" style="width:auto" title="Which port's operations to mock">${ports.map(o => `<option value="${esc(o.key)}">${esc(o.key)} (SOAP ${o.pt.soapVersion})</option>`).join('')}</select>
    <span class="addr" title="Address the mock listens on"><input id="mbind" aria-label="Bind address" title="Bind address. 0.0.0.0 makes the mock reachable from the network."><span>:</span><input id="mport2" type="number" aria-label="Port" placeholder="0" title="Port. 0 picks a free one."><input id="mpath" aria-label="Path" title="URL path"></span>
    <label class="check"><input type="checkbox" id="mtls"> HTTPS</label>
    <button id="mtog" class="${run ? 'danger' : 'primary'}">${run ? icon('stop') + ' Stop' : icon('play') + ' Start'}</button>`;
  ed.append(bar);
  $('#mport', bar).value = sel?.key || ''; $('#mport', bar).onchange = e => { mk.portKey = e.target.value; st.sel = null; mockChanged(x); renderEditor(); };
  $('#mname', bar).value = mk.name || ''; $('#mname', bar).oninput = e => { mk.name = e.target.value; save(); renderTree(); renderTabs(); };
  $('#mname', bar).addEventListener('change', () => mockChanged(x));
  bind(bar, mk, { mbind: 'bind', mport2: 'port', mpath: 'path' });
  for (const id of ['mbind', 'mport2']) $('#' + id, bar).addEventListener('change', () => { if (run) toast('Bind/port changes apply after restart'); });
  $('#mpath', bar).addEventListener('change', () => mockChanged(x));
  $('#mtls', bar).checked = !!mk.tls.enabled; $('#mtls', bar).onchange = e => { mk.tls.enabled = e.target.checked; save(); renderEditor(); };
  $('#mtog', bar).onclick = () => run ? stopMock(x) : startMock(x);

  const info = div('stat');
  if (run) info.innerHTML = `<span>Endpoint:</span> <code>${esc(st.status.url)}</code> <button class="small ghost" id="mcopy">Copy</button> <span class="muted">WSDL: add <code>?wsdl</code></span>${st.status.selfSigned ? ' <button class="small ghost" id="mcert" title="Add as extra CA in a connection profile to trust this mock">Copy self-signed cert (PEM)</button>' : ''}`;
  else info.innerHTML = '<span class="muted">Responses use the WSDL-generated samples. Edit them, then Start. Edits apply live while running. Placeholders: <code>${req.Name}</code> (text of element Name in the request), <code>${=uuid}</code> <code>${=now}</code> <code>${=random}</code></span>';
  if (st.status.error) info.innerHTML += `<span class="err">${esc(st.status.error)}</span>`;
  ed.append(info);
  if (run) {
    $('#mcopy', info).onclick = () => navigator.clipboard.writeText(st.status.url).then(() => toast('Copied'));
    const cb = $('#mcert', info); if (cb) cb.onclick = () => navigator.clipboard.writeText(st.status.serverCertPem).then(() => toast('Certificate copied'));
  }
  const split = div('split'); ed.append(split);
  const left = div('pane'); left.style.cssText = 'flex:none;width:280px'; const right = div('pane');
  split.append(left, right);
  // operations: one foldable group per operation, filterable when there are many
  const lb = div('body flush mock-ops');
  left.append(subTabs([['x', 'Operations', `<span class="n">${ops.length}</span>`]], 'x', () => { }), lb);
  st.open = st.open || {};
  if (st.sel && !(st.sel.key in st.open)) st.open[st.sel.key] = true;
  const addResp = (o, fault) => {
    const os = o.st;
    os.responses.push(fault ? { name: 'Fault', body: SOAP_FAULT[sel.pt.soapVersion], status: 500, delayMs: 0, matchType: 'contains', matchValue: '' }
      : { name: 'Response ' + (os.responses.length + 1), body: o.op.response, status: 200, delayMs: 0, matchType: 'contains', matchValue: '' });
    st.sel = { key: o.key, i: os.responses.length - 1 }; st.open[o.key] = true; mockChanged(x); renderEditor();
  };
  const listEl = div('mo-list');
  if (ops.length > 6) {
    const fl = div('mo-filter', `${icon('search')}<input type="search" placeholder="Filter ${ops.length} operations" aria-label="Filter operations">`);
    const inp = $('input', fl); inp.value = st.filter || '';
    inp.oninput = () => { st.filter = inp.value; drawOps(); };
    lb.append(fl);
  }
  lb.append(listEl);
  function drawOps() {
    const q = (st.filter || '').trim().toLowerCase();
    listEl.innerHTML = '';
    let shown = 0;
    for (const o of ops) {
      const { op, key, st: os } = o;
      if (q && !op.name.toLowerCase().includes(q)) continue;
      shown++;
      const open = !!st.open[key];
      const edited = os.responses.length > 1 || os.responses.some(r => r.body !== op.response || +r.status !== 200);
      const g = div('mo-op' + (open ? ' open' : '') + (st.sel && st.sel.key === key ? ' has-sel' : ''));
      g.innerHTML = `<button type="button" class="mo-h" aria-expanded="${open}" title="${esc(op.name)}"><span class="chev">${icon('chevron')}</span><span class="mo-name">${esc(op.name)}</span>${op.oneWay ? '<span class="badge">one-way</span>' : ''}${edited ? '<span class="dot" title="Customized"></span>' : ''}${os.responses.length > 1 ? `<span class="mo-count" title="${esc(os.responses.length)} responses">${esc(os.responses.length)}</span>` : ""}</button>`;
      $('.mo-h', g).onclick = () => { st.open[key] = !st.open[key]; drawOps(); };
      if (open) {
        const rs = div('mo-resps');
        os.responses.forEach((r, i) => {
          const on = st.sel && st.sel.key === key && st.sel.i === i;
          const st5 = +r.status >= 500 ? 'r' : +r.status >= 400 ? 'y' : 'g';
          const row = document.createElement('button'); row.type = 'button'; row.className = 'mo-r' + (on ? ' sel' : '');
          row.innerHTML = `<span class="mo-rn">${esc(r.name)}</span><span class="pill ${st5}">${esc(r.status)}</span>`;
          row.onclick = () => { st.sel = { key, i }; st.tab = 'resp'; renderEditor(); };
          rs.append(row);
        });
        const add = div('mo-add', `<button type="button" class="ghost small" data-a="r">${icon('plus')} Response</button><button type="button" class="ghost small" data-a="f">${icon('plus')} Fault</button>`);
        $('[data-a=r]', add).onclick = () => addResp(o, false); $('[data-a=f]', add).onclick = () => addResp(o, true);
        rs.append(add); g.append(rs);
      }
      listEl.append(g);
    }
    if (!shown) listEl.append(div('muted mo-empty', 'No operation matches.'));
  }
  drawOps();
  if (ops.length > 6) {
    const bar2 = div('mo-foot', '<button type="button" class="ghost small" id="moex">Expand all</button><button type="button" class="ghost small" id="moco">Collapse all</button>');
    $('#moex', bar2).onclick = () => { ops.forEach(o => st.open[o.key] = true); drawOps(); };
    $('#moco', bar2).onclick = () => { ops.forEach(o => st.open[o.key] = false); drawOps(); };
    lb.append(bar2);
  }
  // response editor
  const cur = st.sel && ops.find(o => o.key === st.sel.key);
  const resp = cur && cur.st.responses[st.sel.i];
  const sign = mockPart(x, 'sign', () => ({ keyRef: 'bst' })), dec = mockPart(x, 'decrypt', () => ({}));
  const secOn = mk.tls.enabled || sign.enabled || dec.enabled || sign.encrypt;
  st.tab = st.tab || 'resp';
  right.append(subTabs([['resp', resp ? resp.name : 'Response'], ['sec', 'Security', secOn ? '<span class="dot" title="On"></span>' : ''], ['desc', 'Description', mk.description ? '<span class="dot" title="Has a description"></span>' : '']], st.tab, k => { st.tab = k; renderEditor(); }));
  if (st.tab === 'sec') {
    const sb = div('body'); right.append(sb);
    const restart = () => { if (run) toast('TLS changes apply after restart'); };
    sb.innerHTML = `<div class="fold-group"><h4>Security <span class="muted">applies to every operation of this mock</span></h4></div><div class="fold-list">
      ${foldHTML('mock.tls', 'HTTPS', `<div class="grid2">
        ${field('Server certificate', '<div class="row-inline"><input id="tc" placeholder="server.crt"><input id="tk" placeholder="server.key"></div><div class="help">Leave blank to use a self-signed certificate.</div>')}
        ${field('Key password', '<input id="tkp" type="password" autocomplete="off" placeholder="only for an encrypted key">')}
        ${field('Client certificates', '<label class="check"><input type="checkbox" id="trq"> Require a client certificate (mTLS)</label>')}
        ${field('Client CA', '<input id="tca" placeholder="client-ca.pem (optional)">')}</div>`, 'mtls2')}
      ${foldHTML('mock.sign', 'Sign responses', `<div class="grid2">
        ${field('Sign', '<div class="checks"><label><input type="checkbox" id="msb"> Body</label><label><input type="checkbox" id="mst"> Timestamp</label></div>')}
        ${field('Signing certificate', '<div class="row-inline"><input id="mscf" placeholder="signer.crt"><input id="mskf" placeholder="signer.key"></div>')}
        ${field('Key password', '<input id="mskp" type="password" autocomplete="off">')}
        ${field('Key reference', '<select id="msk" style="max-width:240px"><option value="bst">BinarySecurityToken</option><option value="issuerSerial">Issuer and serial</option><option value="thumbprint">Thumbprint</option><option value="ski">Subject key identifier</option></select>')}</div>`, 'mse')}
      ${foldHTML('mock.dec', 'Decrypt requests', `<div class="grid2">
        ${field('Mock certificate', '<div class="row-inline"><input id="mdc" placeholder="server.crt"><input id="mdk" placeholder="server.key"></div>')}
        ${field('Key password', '<input id="mdkp" type="password" autocomplete="off">')}</div>`, 'mde')}
      ${foldHTML('mock.enc', 'Encrypt responses', `<div class="grid2">
        ${field('Client certificate', '<input id="mec" placeholder="client.crt"><div class="help">The response Body is encrypted for this certificate.</div>')}</div>`, 'men')}
      </div>`;
    bind(sb, mk.tls, { mtls2: 'enabled', tc: 'certFile', tk: 'keyFile', tkp: 'keyPassword', trq: 'requireClientCert', tca: 'clientCaFile' });
    bind(sb, sign, { mse: 'enabled', msb: 'signBody', mst: 'signTimestamp', mscf: 'signCertFile', mskf: 'signKeyFile', mskp: 'signKeyPassword', msk: 'keyRef', men: 'encrypt', mec: 'encryptCertFile' });
    bind(sb, dec, { mde: 'enabled', mdc: 'certFile', mdk: 'keyFile', mdkp: 'keyPassword' });
    for (const id of ['mtls2', 'tc', 'tk', 'trq', 'tca']) $('#' + id, sb).addEventListener('change', restart);
    $('#mtls2', sb).addEventListener('change', () => { const c = $('#mtls', bar); if (c) c.checked = mk.tls.enabled; });
    for (const id of ['mse', 'msb', 'mst', 'mscf', 'mskf', 'msk', 'mde', 'mdc', 'mdk', 'men', 'mec']) $('#' + id, sb).addEventListener('change', () => mockChanged(x));
    $('#mse', sb).addEventListener('change', e => { if (e.target.checked && sign.signBody === undefined) { sign.signBody = true; $('#msb', sb).checked = true; save(); } });
    const fn = x => x ? x.split(/[\\/]/).pop() : '';
    wireFolds(sb, {
      'mock.tls': on => on ? joinOn(mk.tls.certFile ? fn(mk.tls.certFile) : 'self-signed', mk.tls.requireClientCert && 'client certificate required') : 'Off: plain HTTP',
      'mock.sign': on => on ? joinOn([sign.signBody && 'Body', sign.signTimestamp && 'Timestamp'].filter(Boolean).join(', ') || 'nothing selected', fn(sign.signCertFile) || 'no certificate') : 'Off',
      'mock.dec': on => on ? (fn(dec.certFile) || 'no certificate') : 'Off',
      'mock.enc': on => on ? (fn(sign.encryptCertFile) || 'no client certificate') : 'Off',
    });
  }
  else if (st.tab === 'desc') { const b = div('body'); right.append(b); descriptionPane(b, mk, 'What this mock service is for'); }
  else if (!resp) { right.append(div('empty', 'Select a response.')); }
  else {
    const os = cur.st;
    const head = div('body'); head.style.cssText = 'flex:none;border-bottom:1px solid var(--line)';
    head.innerHTML = `<div class="grid2" style="grid-template-columns:110px 1fr 110px 1fr">
      <label>Name</label><input id="rn"><label>HTTP status</label><input id="rs" type="number" min="200" max="599">
      <label>Delay (ms)</label><input id="rd" type="number"><label title="How the mock picks a response for this operation">Dispatch</label><select id="dp"><option value="match">first matching response</option><option value="sequence">round-robin</option><option value="xpath">XPath → name</option><option value="script">JavaScript → name</option></select>
      ${os.dispatch === 'match' ? `<label>Use when</label><select id="mt"><option value="">always</option><option value="contains">request contains text</option><option value="regex">request matches regex</option><option value="element">request has element</option><option value="xpath">XPath equals</option></select><input id="mv" placeholder="value">${resp.matchType === 'xpath' ? '<input id="expected" placeholder="Expected result">' : '<span></span>'}` : ''}
      ${['xpath','script'].includes(os.dispatch) ? `<label>Response name</label><textarea style="grid-column:span 3;height:65px" id="expression" spellcheck="false" placeholder="${os.dispatch === 'script' ? `return xpath('//*:Type') === 'A' ? 'First' : 'Other';` : '//*:ResponseName'}"></textarea><label>Fallback</label><select id="fallback"><option value="">Fault</option>${os.responses.map(o => `<option>${esc(o.name)}</option>`).join('')}</select><span></span><span></span>` : ''}
      <label>Packaging</label><select id="rpk"><option value="">plain XML</option><option value="mtom">MTOM / XOP</option><option value="swa">SwA</option></select><label>Attachments</label><div id="ratt"></div>
      </div><div style="margin-top:8px;display:flex;gap:6px"><button id="fmt" class="ghost small">Format</button><button id="rst" class="ghost small">Reset to sample</button><button id="del" class="ghost small danger">Delete response</button>
      ${os.dispatch === 'match' ? '<span class="muted">Conditions are tried top to bottom. A response used “always” answers when none of them fits.</span>' : ''}</div>`;
    right.append(head);
    bind(head, resp, { rn: 'name', rs: 'status', rd: 'delayMs', mt: 'matchType', mv: 'matchValue', expected:'expected', rpk: 'packaging' });
    attachEditor($('#ratt', head), resp, () => mockChanged(x)); bind(head, os, { dp: 'dispatch', expression:'expression', fallback:'defaultResponse' });
    for (const id of ['rn', 'rs', 'rd', 'mt', 'mv', 'dp', 'rpk','expected','expression','fallback']) $('#' + id, head)?.addEventListener('change', () => { mockChanged(x); if (['rn','rs','dp','mt'].includes(id)) renderEditor(); });
    const bd = div('body flush'); right.append(bd);
    const xe = xmlEditor(bd, resp.body, v => { resp.body = v; mockChanged(x); });
    $('#fmt', head).onclick = () => { resp.body = prettyXml(resp.body); xe.set(resp.body); mockChanged(x); };
    $('#rst', head).onclick = () => { resp.body = cur.op.response; xe.set(resp.body); mockChanged(x); };
    $('#del', head).onclick = () => { os.responses.splice(st.sel.i, 1); if (!os.responses.length) os.responses.push({ name: 'Response 1', body: cur.op.response, status: 200, delayMs: 0, matchType: '', matchValue: '' }); st.sel.i = 0; mockChanged(x); renderEditor(); };
  }
  const lg = div('mocklog'); lg.id = 'mlog'; lg.style.cssText = 'height:210px;border-top:1px solid var(--line);display:flex;flex-direction:column;min-height:0';
  ed.append(lg); renderMockLog(x);
}

function renderMockLog(x, polled) {
  const lg = $('#mlog'); if (!lg) return;
  const st = mockSt[x.id], sel = getSelection(), text = JSON.stringify(st.log);
  // the text someone is selecting, to copy it, stays as it is
  if (polled && (lg.shown === text || (!sel.isCollapsed && lg.contains(sel.anchorNode)))) return;
  lg.shown = text;
  const keep = lg.querySelector('.body')?.scrollTop || 0;
  lg.innerHTML = '';
  lg.append(subTabs([['x', `Request log (${st.log.length})`]], 'x', () => { }, '<button class="ghost small" id="lclr">Clear</button>'));
  $('#lclr', lg).onclick = async () => { await api('mock/status?id=' + encodeURIComponent(x.id), { method: 'DELETE' }); st.log = []; renderMockLog(x); };
  const b = div('body'); lg.append(b);
  if (!st.log.length) b.innerHTML = '<div class="muted">No requests received yet.</div>';
  for (const e of st.log) {
    const k = e.time + e.remote;
    const row = div('node'); row.style.cssText = 'font-family:var(--mono);font-size:12px;gap:12px';
    row.innerHTML = `<span class="muted">${esc(e.time)}</span><span class="${e.status < 300 ? 'ok' : 'err'}">${e.status}</span><span>${esc(e.operation || '(unmatched)')}</span><span class="muted">→ ${esc(e.response || '—')}</span><span class="muted">${e.durationMs}ms</span>${e.parts && e.parts.length ? `<span title="${e.parts.map(p => esc(p.contentId) + ' ' + p.size + 'B').join(', ')}">📎 ${e.parts.length}</span>` : ''}${e.clientCn ? `<span class="ok" title="client certificate">🔒 ${esc(e.clientCn)}</span>` : ''}`;
    row.onclick = () => { st.openEntry = st.openEntry === k ? null : k; renderMockLog(x); };
    b.append(row);
    if (st.openEntry === k) {
      const d = div(''); d.style.cssText = 'display:grid;grid-template-columns:1fr 1fr;gap:10px;margin:4px 0 10px';
      d.innerHTML = `<div><div class="section">Request</div><pre class="xml">${hl(prettyXml(e.request))}</pre></div><div><div class="section">Reply</div><pre class="xml">${hl(prettyXml(e.reply))}</pre></div>`;
      b.append(d);
    }
  }
  b.scrollTop = keep;
}

// ---------- test suites ----------
const suiteSt = {};  // suiteId -> {selCase, selStep, run: {running, cases, summary, error, ctl}, open}
function findSuite(id) { for (const p of ws.projects) { const s = (p.suites || []).find(x => x.id === id); if (s) return { p, su: s }; } return null; }
function newSuite(p) {
  p.suites = p.suites || [];
  const su = { id: uid(), name: 'Test suite ' + (p.suites.length + 1), vars: [], cases: [{ id: uid(), name: 'Case 1', disabled: false, continueOnFail: false, data: '', steps: [] }] };
  p.suites.push(su); save(); openSuite(su.id);
}
function openSuite(id) { const t = 'suite:' + id; if (!openTabs.includes(t)) openTabs.push(t); activeReq = t; renderTree(); renderTabs(); renderEditor(); }
function deleteSuite(p, su) { closeTab('suite:' + su.id, true); removeItem(() => projectById(p.id) && (projectById(p.id).suites ??= []), su, quoted(su.name), () => { renderTree(); renderTabs(); renderEditor(); }); }

function flushPending() { // best effort: keepalive requests survive page unload (limited to ~64 KB)
  if (!unsaved()) return;
  clearTimeout(saveTimer); saveTimer = 0;
  const snap = snapshot(ws, wsBase), save = saveBody(snap), rev = uid() + uid(), from = ifMatch();
  if (tooLong(save.body)) return; // see keepOpen
  wsKnown.push({ rev, snap });
  fetch('/api/workspace', { ...save, keepalive: true, headers: { 'X-SoapDeck-Token': TOKEN, 'Content-Type': 'application/json', 'If-Match': from, 'X-SoapDeck-Rev': rev } }).catch(() => { });
}
const unsaved = () => loaded && (saveTimer || storesWaiting);
const tooLong = body => new Blob([body]).size > 60000;
// keepOpen asks the user to stay while a change is saved that is too long to send from a page that closes.
function keepOpen(e) {
  if (!unsaved() || !tooLong(saveBody(snapshot(ws, wsBase)).body)) return;
  flushSave().catch(() => { });
  e.preventDefault(); e.returnValue = '';
}
function flushSave() { if (!loaded) return Promise.reject(new Error('The workspace is not loaded.')); clearTimeout(saveTimer); saveTimer = 0; return storeWs(); }

// One-line label of an assertion result; a script shows its first meaningful line instead of all its code.
function asrtLabel(a) {
  if (a.type !== 'script') return `${esc(a.type)} ${esc(a.value)}`;
  const line = String(a.value || '').split('\n').map(l => l.trim()).find(l => l && !l.startsWith('//') && !l.startsWith('/*') && !l.startsWith('*')) || '';
  return line ? `script <code class="muted">${esc(line.length > 70 ? line.slice(0, 70) + '…' : line)}</code>` : 'script';
}
const ASRT_NOVALUE = new Set(['noFault', 'fault', 'soap', 'schema', 'sigValid']);
function assertionEditor(body, list, onchange) {
  const types = [['status', 'HTTP status is (200 or 200,202)'], ['notStatus', 'HTTP status is not'], ['noFault', 'No SOAP Fault'], ['fault', 'Is SOAP Fault'], ['soap', 'Valid SOAP response'], ['schema', 'Schema compliance (WSDL)'], ['contains', 'Contains text'], ['notContains', 'Does not contain'], ['regex', 'Matches regex'], ['element', 'Element present'], ['xpath', 'XPath: path, path = value or condition'], ['sigValid', 'Response signature valid'], ['maxTime', 'Max time (ms)']];
  types.push(['wsa', 'WS-Addressing response'], ['xquery', 'XQuery match'], ['script', 'JavaScript']);
  const draw = () => {
    body.innerHTML = '';
    list.forEach((a, i) => {
      const d = div('asrt');
      const noValue = ASRT_NOVALUE.has(a.type);
      d.innerHTML = `<select>${types.map(([k, l]) => `<option value="${k}" ${k === a.type ? 'selected' : ''}>${l}</option>`).join('')}</select><input value="${esc(a.value)}" placeholder="${noValue ? '(no value needed)' : 'value'}" ${noValue ? 'disabled' : ''}><button class="ghost small">✕</button>`;
      d.querySelector('select').onchange = e => { a.type = e.target.value; if (a.type === 'wsa' || a.type === 'xquery') a.value = ''; if (a.type === 'script') a.value = SCRIPT_TEMPLATES.assertion; onchange(); draw(); };
      d.querySelector('input').oninput = e => { a.value = e.target.value; onchange(); };
      if (a.type === 'wsa') $('input', d).placeholder = 'Expected Action (optional)';
      if (a.type === 'xpath') $('input', d).placeholder = "//status = ready   |   count(//item) > 2";
      if (a.type === 'xquery') {
        const expr = document.createElement('textarea'), expected = document.createElement('textarea');
        expr.value = a.value; expr.placeholder = 'count(//*:item)'; expected.value = a.expected || ''; expected.placeholder = 'Expected result';
        expr.oninput = e => { a.value = e.target.value; onchange(); };
        expected.oninput = e => { a.expected = e.target.value; onchange(); };
        $('input', d).replaceWith(expr, expected);
      }
      if (a.type === 'script') {
        d.classList.add('asrt-script');
        const box = div('asrt-code'); $('input', d).replaceWith(box);
        scriptEditor(box, a.value, v => { a.value = v; onchange(); }, 'assertion', { short: true });
      }
      d.querySelector('button').onclick = () => { list.splice(i, 1); onchange(); draw(); };
      body.append(d);
    });
    const b = document.createElement('button'); b.className = 'ghost small'; b.textContent = '+ Add assertion';
    b.onclick = () => { list.push({ type: 'contains', value: '' }); onchange(); draw(); }; body.append(b);
  }; draw();
}

const SICON = { pass: '✔', fail: '✘', error: '⚠', skipped: '–', running: '…' };
const SCLS = { pass: 'ok', fail: 'err', error: 'err', skipped: 'muted', running: 'muted' };

function renderSuite(p, su, ed) {
  su.vars ??= []; // Older SoapUI imports stored null when the suite had no properties.
  const st = suiteSt[su.id] = suiteSt[su.id] || { run: null };
  if (!su.cases.find(c => c.id === st.selCase)) st.selCase = su.cases[0] && su.cases[0].id;
  const cs = su.cases.find(c => c.id === st.selCase);
  const running = !!(st.run && st.run.running);
  ed.innerHTML = '';
  const bar = div('urlbar');
  bar.innerHTML = `<span class="m ic-chip">${icon('checks')}</span><input id="sname" value="${esc(su.name)}"><span class="muted" style="align-self:center">env: ${esc((ws.envs.find(e => e.id === ws.activeEnv) || {}).name || '-')}</span>
    ${running ? `<button id="sstop" class="danger">${icon('stop')} Stop</button>` : `<button id="srun" class="primary">${icon('play')} Run suite</button>`}<button id="sjun" class="ghost" ${st.run && st.run.junit ? '' : 'disabled'} title="Download the JUnit XML of the last run">JUnit XML</button><button id="scli" class="ghost" title="Command to run this suite in CI">CLI</button>`;
  ed.append(bar);
  $('#sname', bar).oninput = e => { su.name = e.target.value; save(); renderTabs(); };
  if (cs) {
    const load=document.createElement('button');load.innerHTML=icon('zap')+' Load test case';
    load.onclick=()=>openLoad(cs); bar.append(load);
  }
  if (running) $('#sstop', bar).onclick = () => stopRun(st.run); else $('#srun', bar).onclick = () => runSuite(p, su);
  $('#sjun', bar).onclick = () => { const l = document.createElement('a'); l.href = URL.createObjectURL(new Blob([st.run.junit], { type: 'application/xml' })); l.download = su.name.replace(/\W+/g, '_') + '-junit.xml'; l.click(); };
  $('#scli', bar).onclick = () => copyCommand(() => `soapdeck test -project ${cliArg(p, cliProject(p))} -suite ${cliArg(su)}${cliEnv()} -junit report.xml`);

  const split = div('split'); ed.append(split);
  const left = div('pane'); left.style.cssText = 'flex:none;width:270px';
  const right = div('pane'); split.append(left, right);
  // --- cases
  left.append(subTabs([['x', 'Test cases']], 'x', () => { }));
  const lb = div('body'); left.append(lb);
  lb.append(descriptionFold(su, 'What this suite tests', su.id));
  su.cases.forEach((c, i) => {
    const n = node(`<input type="checkbox" ${c.disabled ? '' : 'checked'} style="width:auto" title="Enabled">`, esc(c.name) + (c.data ? ' <span class="badge">data</span>' : ''), [['▶', 'Run this case', () => runSuite(p, su, c.id)], ['↑', 'Move up', () => { if (i) { [su.cases[i - 1], su.cases[i]] = [su.cases[i], su.cases[i - 1]]; save(); renderEditor(); } }], ['⧉', 'Duplicate case', () => { const d = cloneCase(c); d.name = copyName(c.name, su.cases.map(x => x.name)); su.cases.splice(i + 1, 0, d); st.selCase = d.id; save(); renderEditor(); }], ['✕', 'Delete case', () => removeItem(() => findSuite(su.id)?.su.cases, c, quoted(c.name), renderEditor)]], () => { st.selCase = c.id; st.selStep = null; renderEditor(); }, tipOf(c));
    if (c.id === st.selCase) n.classList.add('sel');
    n.querySelector('input').onclick = e => { e.stopPropagation(); c.disabled = !e.target.checked; save(); };
    lb.append(n);
  });
  const addc = document.createElement('button'); addc.className = 'ghost small'; addc.textContent = '+ Add case';
  addc.onclick = () => { const c = { id: uid(), name: 'Case ' + (su.cases.length + 1), disabled: false, continueOnFail: false, data: '', steps: [] }; su.cases.push(c); st.selCase = c.id; save(); renderEditor(); };
  lb.append(addc);
  lb.append(div('section', 'Suite variables')); lb.lastChild.style.marginTop = '14px';
  const vh = div(''); lb.append(vh); kvTable(vh, su.vars, save, 'variable', 'value');
  // --- case editor
  right.append(subTabs([['x', cs ? 'Steps' : 'No case']], 'x', () => { }, cs ? `<input id="cname" value="${esc(cs.name)}" style="width:200px" title="Case name">` : ''));
  const rb = div('body'); right.append(rb);
  if (cs) {
    $('#cname', right).oninput = e => { cs.name = e.target.value; save(); };
    rb.innerHTML = `<div class="check" style="margin-bottom:8px"><input type="checkbox" id="cof"> continue after a failed step</div>
      <details ${cs.data ? 'open' : ''} style="margin-bottom:10px"><summary class="muted">Data-driven: CSV rows (header row = variable names; the case runs once per row)</summary><textarea id="cdata" style="height:80px;margin-top:6px" placeholder="user,amount&#10;alice,10&#10;bob,25"></textarea></details><div id="steps"></div>`;
    rb.prepend(descriptionFold(cs, 'What this case checks, and what counts as success', cs.id));
    $('#steps',rb).insertAdjacentHTML('beforebegin', `<div class="cg-tools"><label class="check"><input type="checkbox" id="session">Keep HTTP session</label><label class="inline">Case timeout (ms)<input id="deadline" type="number" min="0" placeholder="Off" style="width:100px"></label><label class="check"><input id="discard" type="checkbox">Hide successful step details</label></div>`);
    bind(rb, cs, { cof: 'continueOnFail', cdata: 'data', session:'keepSession',deadline:'timeoutMs',discard:'discardOk' });
    const scripts = document.createElement('details'); scripts.className = 'case-scripts'; scripts.open = !!(cs.setupScript || cs.teardownScript);
    const n = (cs.setupScript ? 1 : 0) + (cs.teardownScript ? 1 : 0);
    scripts.innerHTML = `<summary class="muted">Setup and teardown scripts${n ? ` <span class="badge">${n}</span>` : ''}</summary><div class="case-script"><div class="section">Setup <span class="muted">runs before the first step</span></div><div data-k="setupScript"></div></div><div class="case-script"><div class="section">Teardown <span class="muted">runs after the last step, also after a failure</span></div><div data-k="teardownScript"></div></div>`;
    $('#steps', rb).before(scripts);
    for (const [key, kind] of [['setupScript', 'setup'], ['teardownScript', 'teardown']]) {
      const h = scripts.querySelector(`[data-k=${key}]`);
      if (!cs[key]) { // an empty script shows a button, so nothing runs until someone writes one
        h.innerHTML = `<button class="ghost small">+ Add ${kind} script</button>`;
        h.firstChild.onclick = () => { cs[key] = SCRIPT_TEMPLATES[kind]; save(); renderEditor(); };
      } else scriptEditor(h, cs[key], v => { cs[key] = v; save(); }, kind, { short: true });
    }
    renderSteps(p, su, cs, st, $('#steps', rb));
  }
  // --- results
  const rs = div(''); rs.id = 'sres'; rs.style.cssText = 'height:300px;border-top:1px solid var(--line);display:flex;flex-direction:column;min-height:0';
  ed.append(rs); renderSuiteResults(su);
}

function renderSteps(p, su, cs, st, host) {
  host.innerHTML = '';
  const reqName = id => (p.requests.find(r => r.id === id) || {}).name || '(missing request)';
  cs.steps.forEach((s, i) => {
    const label = s.type === 'callback' ? 'Wait for callback' : s.type === 'goto' ? '↪ Conditional goto' : s.type === 'call' ? `Run case: ${esc(su.cases.find(x => x.id === s.caseId)?.name || 'choose a case')}` : s.type === 'delay' ? `⏱ Delay ${esc(s.delayMs || 0)} ms` : s.type === 'set' ? '≔ Set variables' : s.type === 'script' ? `<span class="badge acc">JS</span> ${esc(s.name || 'Script')}` : `✉ ${esc(s.name || reqName(s.requestId))}`;
    const n = node(`<input type="checkbox" ${s.disabled ? '' : 'checked'} style="width:auto">`, label + (s.extract && s.extract.length ? ` <span class="badge">${esc(s.extract.length)} extract</span>` : ''),
      [['↑', 'Up', () => { if (i) { [cs.steps[i - 1], cs.steps[i]] = [cs.steps[i], cs.steps[i - 1]]; save(); renderEditor(); } }], ['↓', 'Down', () => { if (i < cs.steps.length - 1) { [cs.steps[i + 1], cs.steps[i]] = [cs.steps[i], cs.steps[i + 1]]; save(); renderEditor(); } }], ['✕', 'Remove', () => removeItem(() => findSuite(su.id)?.su.cases.find(x => x.id === cs.id)?.steps, s, 'the step', renderEditor)]],
      () => { st.selStep = st.selStep === s.id ? null : s.id; renderEditor(); }, tipOf(s));
    n.querySelector('input').onclick = e => { e.stopPropagation(); s.disabled = !e.target.checked; save(); };
    if (s.id === st.selStep) n.classList.add('sel');
    host.append(n);
    if (s.id !== st.selStep) return;
    const ed = div(''); ed.style.cssText = 'margin:4px 0 12px 24px;padding:10px;background:var(--bg3);border-radius:8px';
    if (s.type === 'request' || s.type==='callback') {
      ed.innerHTML = `<div class="grid2" style="grid-template-columns:110px 1fr"><label>Request</label><select id="rq">${p.requests.map(r => `<option value="${esc(r.id)}" ${r.id === s.requestId ? 'selected' : ''}>${esc(r.name)}</option>`).join('')}</select><label>Step name</label><input id="sn" placeholder="(request name)"></div>
        <div class="section" style="margin:12px 0 6px">Extract into variables (available to later steps as \${name})</div><div id="ex"></div>
        <div class="section" style="margin:12px 0 6px">Extra assertions (the request's own assertions also apply)</div><div id="as"></div>`;
      if(s.type==='callback') {
        $('.grid2',ed).outerHTML='<p>Use <code>${callbackUrl}</code> in an earlier request. A local listener accepts POSTs from this computer and replies 202.</p><label>Wait timeout (ms)<input type="number" id="wait" min="1" placeholder="30000"></label>';
        $('#as',ed).previousElementSibling.textContent='Checks on the incoming callback';
      } else insertionEditor(ed,s);
      bind(ed, s, { rq: 'requestId', sn: 'name',wait:'timeoutMs' });
      s.extract = s.extract || []; s.assertions = s.assertions || [];
      const exh = $('#ex', ed);
      const drawEx = () => {
        exh.innerHTML = '';
        s.extract.forEach((x, j) => {
          const d = div('asrt'); d.innerHTML = `<input style="width:110px" placeholder="variable" value="${esc(x.var)}"><select style="width:110px"><option value="xpath">XPath</option><option value="regex">Regex</option><option value="header">Header</option><option value="status">HTTP status</option></select><input placeholder="//Token   |   //item/@id   |   (regex)" value="${esc(x.expr)}"><button class="ghost small">✕</button>`;
          const [v, e] = d.querySelectorAll('input'); const sel = d.querySelector('select'); sel.add(new Option('XML subtree','xml'));sel.value = x.from || 'xpath';
          v.oninput = () => { x.var = v.value; save(); }; e.oninput = () => { x.expr = e.value; save(); }; sel.onchange = () => { x.from = sel.value; save(); };
          d.querySelector('button').onclick = () => { s.extract.splice(j, 1); save(); drawEx(); }; exh.append(d);
        });
        const b = document.createElement('button'); b.className = 'ghost small'; b.textContent = '+ Add extraction'; b.onclick = () => { s.extract.push({ var: '', from: 'xpath', expr: '' }); save(); drawEx(); }; exh.append(b);
      }; drawEx();
      assertionEditor($('#as', ed), s.assertions, save);
      $('#rq', ed)?.addEventListener('change', renderTree);
    } else if (s.type === 'call') {
      ed.innerHTML = `<label>Test case<select id="callee"><option value="">Choose a case</option>${su.cases.filter(c => c !== cs).map(c => `<option value="${esc(c.id)}">${esc(c.name)}</option>`).join('')}</select></label><p class="muted">The case receives a copy of current variables. Override inputs below.</p><div id="args"></div>`;
      bind(ed, s, {callee:'caseId'}); $('#callee',ed).addEventListener('change', renderEditor);
      kvTable($('#args',ed), s.set ||= [], save, 'variable', 'value');
    } else if (s.type === 'goto') {
      const options = filter => cs.steps.map((x,j)=> x !== s && filter(x) ? `<option value="${esc(x.id)}">${j+1}. ${esc(x.name || (x.type === 'request' ? reqName(x.requestId) : x.type))}</option>` : '').join('');
      ed.innerHTML = '<p class="muted">First true condition wins. Otherwise continue with the next step.</p>';
      (s.branches ||= []).forEach((b,j) => {
        const row = div('grid2'); row.style.marginBottom = '12px';
        row.innerHTML = `<label>Condition ${j+1}</label><select id="mode"><option value="equals">Strings equal</option><option value="xpath">XPath is true</option></select>` +
          (b.mode === 'xpath' || b.xpath ? `<label>Response</label><select id="source"><option value="">Last request</option>${options(x=>x.type==='request')}</select><label>XPath</label><input id="path" placeholder="//*:status = 'ready'">` : '<label>Value</label><input id="left" placeholder="${status}"><label>Equals</label><input id="right" placeholder="ready">') +
          `<label>Jump to</label><select id="target"><option value="">Choose step</option>${options(()=>true)}</select><span></span><button>Remove condition</button>`;
        b.mode ||= b.xpath ? 'xpath' : 'equals'; bind(row,b,{mode:'mode',source:'source',path:'xpath',left:'left',right:'right',target:'target'});
        $('#mode',row).addEventListener('change',()=>{ b.xpath='';save();renderEditor(); });
        $('button',row).onclick=()=>{s.branches.splice(j,1);save();renderEditor();}; ed.append(row);
      });
      const plus=document.createElement('button');plus.textContent='+ Condition';plus.onclick=()=>{s.branches.push({});save();renderEditor();};ed.append(plus);
    } else if (s.type === 'script') {
      ed.innerHTML = `<div class="grid2" style="grid-template-columns:110px 1fr 110px 120px;margin-bottom:8px"><label>Step name</label><input id="sn" placeholder="Script"><label>Time limit (ms)</label><input id="to" type="number" min="1" placeholder="5000"></div><div id="code"></div>`;
      bind(ed, s, { sn: 'name', to: 'timeoutMs' });
      $('#sn', ed).addEventListener('change', renderEditor);
      scriptEditor($('#code', ed), s.script || '', v => { s.script = v; save(); }, 'step');
    } else if (s.type === 'delay') {
      ed.innerHTML = '<div class="grid2" style="grid-template-columns:110px 1fr"><label>Delay (ms)</label><input id="dl" type="number"></div>'; bind(ed, s, { dl: 'delayMs' });
      $('#dl', ed).addEventListener('change', () => renderEditor());
    } else { s.set = s.set || []; ed.innerHTML = '<div class="muted" style="margin-bottom:6px">Variables (values may use ${...} and built-ins like ${=uuid})</div><div id="kv"></div>'; kvTable($('#kv', ed), s.set, save, 'variable', 'value'); }
    ed.append(descriptionFold(s, 'What this step does', s.id));
    host.append(ed);
  });
  const add = div(''); add.style.marginTop = '8px';
  add.innerHTML = `<select id="addreq" style="width:auto"><option value="">+ Request step…</option>${p.requests.map(r => `<option value="${esc(r.id)}">${esc(r.name)}</option>`).join('')}</select> <button class="ghost small" id="adddel">+ Delay</button> <button class="ghost small" id="addset">+ Set variables</button> <button class="ghost small" id="addjs">+ Script</button>`;
  host.append(add);
  for (const [type,label] of [['goto','Conditional goto'],['call','Run test case'],['callback','Wait for callback']]) {
    const button=document.createElement('button');button.className='ghost small';button.textContent='+ '+label;
    button.onclick=()=>{const s={id:uid(),type,...(type==='goto'?{branches:[{}]}:{set:[]})};cs.steps.push(s);st.selStep=s.id;save();renderEditor();};add.append(button);
  }
  $('#addjs', add).onclick = () => { const s = { id: uid(), type: 'script', name: '', script: SCRIPT_TEMPLATES.step, disabled: false }; cs.steps.push(s); st.selStep = s.id; save(); renderEditor(); };
  if (!p.requests.length) $('#addreq', add).title = 'Create requests first by clicking an operation in the tree';
  $('#addreq', add).onchange = e => { if (!e.target.value) return; const s = { id: uid(), type: 'request', requestId: e.target.value, name: '', extract: [], assertions: [], disabled: false }; cs.steps.push(s); st.selStep = s.id; save(); renderEditor(); };
  $('#adddel', add).onclick = () => { const s = { id: uid(), type: 'delay', delayMs: 500 }; cs.steps.push(s); st.selStep = s.id; save(); renderEditor(); };
  $('#addset', add).onclick = () => { const s = { id: uid(), type: 'set', set: [{ k: '', v: '' }] }; cs.steps.push(s); st.selStep = s.id; save(); renderEditor(); };
}

// Ends a suite or load test. The server then sends the results so far; without an answer, or when asked again, the
// connection is closed.
async function stopRun(run) {
  if (run.stopping) return run.ctl.abort();
  run.stopping = true;
  const giveUp = setTimeout(() => run.ctl.abort(), 10000);
  while (run.running) {
    if (!run.sent) { run.ctl.abort(); break; } // the workspace is still being saved
    try { if ((await api('run/stop', { body: { runId: run.id } })).stopped) break; } catch { run.ctl.abort(); break; }
    await new Promise(ok => setTimeout(ok, 100)); // not started yet, or just done
  }
  while (run.running) await new Promise(ok => setTimeout(ok, 100));
  clearTimeout(giveUp);
}
async function runSuite(p, su, caseId) {
  const st = suiteSt[su.id] = suiteSt[su.id] || {};
  const run = st.run = { running: true, cases: [], summary: null, error: null, junit: null, ctl: new AbortController(), id: uid(), open: st.run ? st.run.open : null };
  if (activeReq === 'suite:' + su.id) renderEditor(); else openSuite(su.id);
  try {
    await flushSave(); run.sent = true;
    const r = await fetch('/api/suite/run', { method: 'POST', headers: { 'X-SoapDeck-Token': TOKEN, 'Content-Type': 'application/json' }, body: JSON.stringify({ projectId: p.id, suiteId: su.id, caseId: caseId || '', runId: run.id, envId: ws.activeEnv }), signal: run.ctl.signal });
    if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || r.statusText);
    const reader = r.body.getReader(), dec = new TextDecoder(); let buf = '';
    for (;;) {
      const { value, done } = await reader.read(); if (done) break;
      buf += dec.decode(value, { stream: true });
      let i; while ((i = buf.indexOf('\n')) >= 0) { const line = buf.slice(0, i); buf = buf.slice(i + 1); if (line.trim()) suiteEvent(run, JSON.parse(line)); }
      if (activeReq === 'suite:' + su.id) renderSuiteResults(su);
    }
  } catch (e) { if (e.name !== 'AbortError') run.error = e.message; else run.error = 'Stopped.'; }
  run.running = false;
  if (activeReq === 'suite:' + su.id) renderEditor();
}
function suiteEvent(run, ev) {
  if (ev.type === 'caseStart') run.cases.push({ caseId: ev.caseId, name: ev.case, iteration: ev.iteration, steps: [], status: 'running' });
  else if (ev.type === 'step') { const c = run.cases[run.cases.length - 1]; if (c) c.steps.push(ev.step); }
  else if (ev.type === 'caseEnd') { const c = run.cases[run.cases.length - 1]; if (c) { c.status = ev.caseResult.status; c.durationMs = ev.caseResult.durationMs; } }
  else if (ev.type === 'done') { run.summary = ev.result; run.junit = ev.junit; }
  else if (ev.type === 'error') run.error = ev.error;
}

function renderSuiteResults(su) {
  const host = $('#sres'); if (!host) return;
  const st = suiteSt[su.id], run = st && st.run;
  const keep = host.querySelector('.body') ? host.querySelector('.body').scrollTop : 0;
  host.innerHTML = '';
  const sm = run && run.summary;
  host.append(subTabs([['x', 'Results']], 'x', () => { }, run ? (sm ? `<span class="pill ${sm.failed + sm.errors ? 'r' : 'g'}">${sm.passed}/${sm.steps} passed${sm.failed ? ` · ${sm.failed} failed` : ''}${sm.errors ? ` · ${sm.errors} errors` : ''}${sm.skipped ? ` · ${sm.skipped} skipped` : ''}</span> <span class="muted">${(sm.durationMs / 1000).toFixed(2)} s</span>` : (run.running ? '<span class="muted">running…</span>' : '')) : ''));
  const b = div('body'); host.append(b);
  if (!run) { b.innerHTML = '<div class="muted">Run the suite to see results here. The same suite runs headlessly in CI with <code>soapdeck test</code> (button “CLI”).</div>'; return; }
  if (run.error) b.append(div('err', esc(run.error)));
  if (sm && sm.stopped) b.append(div('muted', 'Stopped early; results cover what ran.'));
  run.cases.forEach((c, ci) => {
    const title = esc(c.name) + (c.iteration ? ` <span class="badge">row ${c.iteration}</span>` : '');
    const h = div('node'); h.innerHTML = `<span class="tw ${SCLS[c.status] || ''}">${SICON[c.status] || '…'}</span><span class="t"><b>${title}</b></span><span class="muted">${c.durationMs != null ? c.durationMs + ' ms' : ''}</span>`;
    b.append(h);
    c.steps.forEach((s, si) => {
      const key = ci + ':' + si;
      const r = div('node'); r.style.marginLeft = '18px';
      r.innerHTML = `<span class="tw ${SCLS[s.status]}">${SICON[s.status]}</span><span class="t">${esc(s.name)}${s.httpStatus ? ` <span class="badge">HTTP ${s.httpStatus}</span>` : ''}${s.fault ? ' <span class="badge" style="color:var(--bad)">fault</span>' : ''}</span><span class="muted">${s.durationMs} ms</span>`;
      r.onclick = () => { run.open = run.open === key ? null : key; renderSuiteResults(su); };
      b.append(r);
      if (run.open === key) {
        const d = div(''); d.style.cssText = 'margin:2px 0 10px 40px;font-size:13px';
        let html = '';
        if (s.error) html += `<div class="err">${esc(s.error)}</div>`;
        if (s.fault) html += `<div class="err">Fault: ${esc(s.fault)}</div>`;
        html += (s.assertions || []).map(a => `<div class="${a.pass ? 'ok' : 'err'}">${a.pass ? '✔' : '✘'} ${asrtLabel(a)} <span class="muted">— ${esc(a.message)}</span></div>`).join('');
        if (s.log && s.log.length) html += `<pre class="run-log">${s.log.map(esc).join('\n')}</pre>`;
        if (s.extracted && Object.keys(s.extracted).length) html += `<div class="muted" style="margin-top:4px">variables: ${Object.entries(s.extracted).map(([k, v]) => `<code>${esc(k)}</code>=${esc(String(v).slice(0, 80))}`).join(' · ')}</div>`;
        if (s.request) html += `<details style="margin-top:6px"><summary class="muted">Request → ${esc(s.endpoint)}</summary><div class="cvh" data-x="req"></div></details>`;
        if (s.response) html += `<details><summary class="muted">Response</summary><div class="cvh" data-x="res"></div></details>`;
        d.innerHTML = html; b.append(d);
        for (const [k, v] of [['req', s.request], ['res', s.response]]) { const h = d.querySelector(`[data-x=${k}]`); if (h && v) h.append(codeView(v, { compact: true })); }
      }
    });
  });
  if (run.running) b.append(div('muted', 'running…'));
  b.scrollTop = keep;
}

// ---------- load tests ----------
const loadSt = {};  // requestId -> {run}
function openLoad(r) { const t = 'load:' + r.id; if (!openTabs.includes(t)) openTabs.push(t); activeReq = t; renderTree(); renderTabs(); renderEditor(); }

function svgChart(series, lines, bars, fmt) {
  const W = 1100, H = 170, L = 44, B = 18, T = 8, R = 8;
  if (!series.length) return '<div class="muted" style="padding:20px 0">waiting for the first second…</div>';
  const n = series.length, x = i => L + (i + 0.5) * (W - L - R) / n, bw = Math.max(2, (W - L - R) / Math.max(n, 1) * 0.7);
  const vals = [...lines.flatMap(l => series.map(s => s[l.k])), ...bars.flatMap(b => series.map(s => s[b.k]))];
  const max = Math.max(1, ...vals) * 1.1, y = v => T + (H - T - B) * (1 - v / max);
  let o = `<svg viewBox="0 0 ${W} ${H}" style="width:100%;height:auto;max-height:220px;display:block">`;
  for (let k = 0; k <= 3; k++) { const v = max * k / 3; o += `<line x1="${L}" x2="${W - R}" y1="${y(v)}" y2="${y(v)}" stroke="var(--line)"/><text x="${L - 6}" y="${y(v) + 4}" text-anchor="end" font-size="10" fill="var(--mute)">${fmt(v)}</text>`; }
  for (const b of bars) series.forEach((s, i) => { if (s[b.k] > 0) o += `<rect x="${x(i) - bw / 2}" y="${y(s[b.k])}" width="${bw}" height="${y(0) - y(s[b.k])}" fill="${b.c}" opacity="${b.o || 1}"><title>${b.n} ${s[b.k]}  (t=${s.sec}s)</title></rect>`; });
  for (const l of lines) o += `<polyline fill="none" stroke="${l.c}" stroke-width="2" points="${series.map((s, i) => x(i) + ',' + y(s[l.k])).join(' ')}"/>`;
  const step = Math.ceil(n / 10);
  series.forEach((s, i) => { if (i % step === 0) o += `<text x="${x(i)}" y="${H - 4}" text-anchor="middle" font-size="10" fill="var(--mute)">${s.sec}s</text>`; });
  return o + '</svg>';
}

function loadTarget(id) {
  const found=findReq(id);if(found)return found;
  for(const p of ws.projects) for(const su of p.suites||[]) { const r=su.cases.find(c=>c.id===id);if(r)return {p,su,r}; }
}
function renderLoad(p, r, ed, su) {
  const st = loadSt[r.id] = loadSt[r.id] || { run: null };
  r.load = Object.assign({ users: 10, durationSec: 30, maxRequests: 0, rampSec: 0, rateLimit: 0, thinkMs: 0, timeoutSec: 0, assertions: false }, r.load || {});
  const c = r.load, run = st.run, running = !!(run && run.running);
  if(su){c.suiteId=su.id;c.caseId=r.id;c.assertions=true;}else{delete c.suiteId;delete c.caseId;}
  ed.innerHTML = '';
  const bar = div('urlbar');
  bar.innerHTML = `<span class="m ic-chip">${icon('zap')}</span><input value="Load test: ${esc(r.name)}" disabled><span class="muted" style="align-self:center">env: ${esc((ws.envs.find(e => e.id === ws.activeEnv) || {}).name || '-')}</span>
    ${running ? `<button id="lstop" class="danger">${icon('stop')} Stop</button>` : `<button id="lrun" class="primary">${icon('play')} Start</button>`}<button id="lcli" class="ghost" title="Copy the command for CI">CLI</button>`;
  ed.append(bar);
  if (running) $('#lstop', bar).onclick = () => stopRun(run); else $('#lrun', bar).onclick = () => runLoad(p, r);
  $('#lcli', bar).onclick = () => copyCommand(() => {
    const target = su ? `-suite ${cliArg(su)} -case ${cliArg(r)}` : `-request ${cliArg(r)}`;
    const num = (flag, v) => { v = parseFloat(v); return v > 0 ? ` -${flag} ${v}` : ''; }; // a project file can hold anything here
    return `soapdeck load -project ${cliArg(p, cliProject(p))} ${target}${cliEnv()}${num('users', c.users)}${num('duration', c.durationSec)}${num('requests', c.maxRequests)}${num('ramp', c.rampSec)}${num('rate', c.rateLimit)}${num('think', c.thinkMs)}${num('timeout', c.timeoutSec)}${c.assertions && !su ? ' -assertions' : ''} -max-error-pct 1`;
  });

  const body = div('body'); body.style.cssText = 'overflow:auto;flex:1;padding:14px'; ed.append(body);
  const cfg = div('grid2'); cfg.style.cssText = 'grid-template-columns:repeat(4,auto 1fr);gap:8px 10px;align-items:center;margin-bottom:12px';
  cfg.innerHTML = `<label>Virtual users</label><input id="lu" type="number" min="1" max="1000"><label>Duration (s)</label><input id="ld" type="number" min="0" title="0 = run until the request count is reached">
    <label>Max requests</label><input id="lm" type="number" min="0" title="0 = unlimited (use duration)"><label>Ramp-up (s)</label><input id="lr" type="number" min="0">
    <label>Rate limit (req/s)</label><input id="lq" type="number" min="0" step="any" title="Total across all users; 0 = as fast as possible"><label>Think time (ms)</label><input id="lt" type="number" min="0">
    <label>Timeout (s)</label><input id="lo" type="number" min="0" title="0 = connection profile default"><label>Assertions</label><div class="check"><input type="checkbox" id="la"> failed = error</div>`;
  const lp = div('panel'); lp.style.margin = '0 0 12px'; lp.innerHTML = '<h4>Load profile</h4>'; cfg.style.margin = '0'; cfg.style.padding = '12px'; cfg.style.borderTop = '1px solid var(--line)'; lp.append(cfg); body.append(lp);
  bind(cfg, c, { lu: 'users', ld: 'durationSec', lm: 'maxRequests', lr: 'rampSec', lq: 'rateLimit', lt: 'thinkMs', lo: 'timeoutSec', la: 'assertions' });
  if(su){$('#la',cfg).disabled=true;$('#lm',cfg).previousElementSibling.textContent='Max runs';$('#lq',cfg).previousElementSibling.textContent='Rate (runs/s)';}
  if (running) cfg.querySelectorAll('input').forEach(i => i.disabled = true);
  const out = div(''); out.id = 'lout'; body.append(out); renderLoadOut(r);
}

function card(label, val, cls) { return `<div class="mcard"><div class="muted" style="font-size:11px">${label}</div><div class="${cls || ''}" style="font-size:20px;font-weight:600">${val}</div></div>`; }

function renderLoadOut(r) {
  const host = $('#lout'); if (!host) return;
  const run = (loadSt[r.id] || {}).run;
  if(!run && r.load.caseId){host.textContent='Each sample runs the selected case, including all CSV rows. Users have separate variables and cookies. Assertions always apply.';return;}
  if (!run) { host.innerHTML = '<div class="muted">Sends this request repeatedly from many virtual users over shared keep-alive connections. Each request is built fresh, so <code>${=uuid}</code>, <code>${_user}</code> and <code>${_iteration}</code> differ per call; signing and encryption are applied each time. Only load-test systems you are allowed to stress.</div>'; return; }
  const res = run.result, ser = res ? res.series : run.series, last = ser[ser.length - 1] || {};
  const total = res ? res.requests : run.total, errs = res ? res.errors : run.errors;
  let h = run.error ? `<div class="err" style="margin-bottom:8px">${esc(run.error)}</div>` : '';
  h += '<div style="display:flex;gap:10px;flex-wrap:wrap;margin-bottom:12px">' +
    card('Requests', total) + card('Errors', `${errs}${total ? ' (' + (100 * errs / total).toFixed(2) + '%)' : ''}`, errs ? 'err' : 'ok') +
    (res ? card('Throughput', res.throughput + ' req/s') + card('Avg', res.avgMs + ' ms') + card('p95', res.p95Ms + ' ms') + card('p99', res.p99Ms + ' ms') + card('Max', res.maxMs + ' ms')
      : card('Now', (last.requests || 0) + ' req/s') + card('Users', last.users ?? 0) + card('Avg', (last.avgMs || 0) + ' ms') + card('p95', (last.p95Ms || 0) + ' ms')) + '</div>';
  h += (res && res.stopped ? '<div class="muted">Stopped early; results cover what completed.</div>' : '') + (res && res.sampledOnly ? '<div class="muted">Percentiles are computed from a 1M-sample reservoir.</div>' : '');
  h += `<div class="section">Latency per second (ms) <span style="color:var(--acc)">● avg</span> <span style="color:var(--warn)">● p95</span> <span style="color:var(--bad)">● max</span></div>${svgChart(ser, [{ k: 'avgMs', c: 'var(--acc)' }, { k: 'p95Ms', c: 'var(--warn)' }, { k: 'maxMs', c: 'var(--bad)', }], [], v => v < 10 ? +v.toFixed(1) : Math.round(v))}`;
  h += `<div class="section" style="margin-top:10px">Requests per second <span style="color:var(--ok)">● ok</span> <span style="color:var(--bad)">● errors</span></div>${svgChart(ser.map(s => ({ ...s, ok: s.requests - s.errors })), [], [{ k: 'requests', c: 'var(--ok)', n: 'requests' }, { k: 'errors', c: 'var(--bad)', n: 'errors' }], v => Math.round(v))}`;
  if (res) {
    h += `<div class="section" style="margin-top:10px">Latency distribution</div><table class="kv"><tr><td>min</td><td>${res.minMs} ms</td><td>p50</td><td>${res.p50Ms} ms</td><td>p90</td><td>${res.p90Ms} ms</td><td>p95</td><td>${res.p95Ms} ms</td><td>p99</td><td>${res.p99Ms} ms</td></tr></table>`;
    h += `<div class="section" style="margin-top:10px">Status codes</div><div>${Object.entries(res.statuses).map(([k, v]) => `<span class="badge">${esc(k)} × ${v}</span> `).join('')}  <span class="muted">${(res.bytesIn / 1024).toFixed(1)} KB received</span></div>`;
    if (res.errorKinds && res.errorKinds.length) h += `<div class="section" style="margin-top:10px">Errors</div>` + res.errorKinds.map(k => `<div class="err">${k.count} × ${esc(k.message)}</div>`).join('');
  }
  host.innerHTML = r.load.caseId ? h.replaceAll('Requests','Case runs').replaceAll('req/s','runs/s').replace('Status codes','Last HTTP status per case run') : h;
}

async function runLoad(p, r) {
  const st = loadSt[r.id] = loadSt[r.id] || {};
  const run = st.run = { running: true, series: [], total: 0, errors: 0, result: null, error: null, ctl: new AbortController(), id: uid() };
  renderEditor();
  try {
    await flushSave(); run.sent = true;
    const resp = await fetch('/api/load/run', { method: 'POST', headers: { 'X-SoapDeck-Token': TOKEN, 'Content-Type': 'application/json' }, body: JSON.stringify({ projectId: p.id, requestId: r.load.caseId?'':r.id, runId: run.id, envId: ws.activeEnv, config: r.load }), signal: run.ctl.signal });
    if (!resp.ok) throw new Error((await resp.json().catch(() => ({}))).error || resp.statusText);
    const reader = resp.body.getReader(), dec = new TextDecoder(); let buf = '';
    for (;;) {
      const { value, done } = await reader.read(); if (done) break;
      buf += dec.decode(value, { stream: true });
      let i; while ((i = buf.indexOf('\n')) >= 0) {
        const line = buf.slice(0, i); buf = buf.slice(i + 1); if (!line.trim()) continue;
        const ev = JSON.parse(line);
        if (ev.type === 'tick') { run.series.push(ev.tick); run.total = ev.total || 0; run.errors = ev.errors || 0; }
        else if (ev.type === 'done') run.result = ev.result;
        else if (ev.type === 'error') run.error = ev.error;
      }
      if (activeReq === 'load:' + r.id) renderLoadOut(r);
    }
  } catch (e) { if (e.name !== 'AbortError') run.error = e.message; }
  run.running = false;
  if (activeReq === 'load:' + r.id) renderEditor();
}

// ---------- raw (WSDL-less) requests ----------
const ENV11 = 'http://schemas.xmlsoap.org/soap/envelope/', ENV12 = 'http://www.w3.org/2003/05/soap-envelope';
const rawTemplate = ver => `<soapenv:Envelope xmlns:soapenv="${ver === '1.2' ? ENV12 : ENV11}">\n  <soapenv:Header/>\n  <soapenv:Body>\n    \n  </soapenv:Body>\n</soapenv:Envelope>`;

// Splits a command into words the way its shell does: sh by default, or cmd.exe and PowerShell when it was copied for them.
// $NAME becomes ${NAME}, a variable here too; vars collects those names.
function shellWords(s, vars = []) {
  if (/\^"|\^[ \t]*\r?\n/.test(s) && !/\\\r?\n|\$'/.test(s)) return cmdWords(s);
  const ps = /`[ \t]*\r?\n/.test(s) && !/\\\r?\n|\$'/.test(s);
  if (ps) s = s.replace(/`[ \t]*\r?\n/g, ' ');
  const out = []; let cur = null, i = 0, m;
  const push = () => { if (cur !== null) { out.push(cur); cur = null; } };
  const joins = () => { const nl = !ps && /^\\\r?\n/.exec(s.slice(i, i + 3)); if (nl) i += nl[0].length; return !!nl; }; // the line goes on
  const variable = () => {
    if (ps || !(m = /^\$(?:([A-Za-z_]\w*)|\{([A-Za-z_]\w*)\})/.exec(s.slice(i, i + 200)))) return false;
    cur += '${' + (m[1] || m[2]) + '}'; vars.push(m[1] || m[2]); i += m[0].length; return true;
  };
  while (i < s.length) {
    const c = s[i];
    if (joins()) continue;
    if (c === '\n') { push(); if (out.length) break; i++; continue; } // the next line is another command
    if (/\s/.test(c)) { push(); i++; continue; }
    if (cur === null && (m = /^(?:\||\|\||&&?|;|\d?>>?(?:&\d)?|<)(?=\s|$)/.exec(s.slice(i, i + 10)))) break; // the rest is not for curl
    cur = cur ?? '';
    if (c === "'") {
      for (i++; i < s.length && (s[i] !== "'" || (ps && s[i + 1] === "'" && ++i)); i++) cur += s[i];
      i++;
    } else if (!ps && c === '$' && s[i + 1] === "'") {
      let raw = '';
      for (i += 2; i < s.length && s[i] !== "'"; i++) { raw += s[i]; if (s[i] === '\\' && i + 1 < s.length) raw += s[++i]; }
      i++; cur += ansiText(raw);
    } else if (c === '"') {
      i++;
      while (i < s.length && s[i] !== '"') { if (joins()) continue; if (ps ? s[i] === '`' : s[i] === '\\' && /["\\$`]/.test(s[i + 1] || '')) i++; else if (variable()) continue; cur += s[i++] ?? ''; }
      i++;
    } else if (!ps && c === '\\' && i + 1 < s.length) { cur += s[i + 1]; i += 2; } else if (!variable()) { cur += c; i++; }
  }
  push();
  return out;
}

// The text in $'…'. \x and octal numbers are bytes, which together make UTF-8.
function ansiText(raw) {
  const plain = { n: '\n', t: '\t', r: '\r', a: '\x07', b: '\b', e: '\x1b', E: '\x1b', f: '\f', v: '\v' };
  return raw.replace(/(?:\\x[0-9a-f]{1,2}|\\[0-7]{1,3})+/gi, run => new TextDecoder().decode(new Uint8Array([...run.matchAll(/\\x([0-9a-f]{1,2})|\\([0-7]{1,3})/gi)].map(x => x[1] ? parseInt(x[1], 16) : parseInt(x[2], 8)))).replace(/\\/g, '\\\\'))
    .replace(/\\(?:u([0-9a-f]{1,4})|U([0-9a-f]{1,8})|([\s\S]))/gi, (all, u, U, c) => {
      const code = u !== undefined && all[1] === 'u' ? parseInt(u, 16) : U !== undefined ? parseInt(U, 16) : -1;
      return code < 0 ? plain[c] ?? c ?? all : code < 0x10000 ? String.fromCharCode(code) : code <= 0x10ffff ? String.fromCodePoint(code) : '\ufffd';
    });
}

// cmd.exe takes off the carets, then the program splits the line: \" and "" in quotes are a quote.
function cmdWords(s) {
  let line = '', quoted = false;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === '^' && !quoted) {
      const nl = /^[ \t]*\r?\n/.exec(s.slice(i + 1, i + 50));
      i += nl ? nl[0].length + 1 : 1;
      if (s[i] === '\r' && s[i + 1] === '\n') i++;
      line += s[i] ?? '';
      continue;
    }
    if (c === '\n' && !quoted) { if (line.trim()) break; continue; }
    if (c === '"') quoted = !quoted;
    line += c;
  }
  const out = []; let cur = null; quoted = false;
  for (let i = 0; i < line.length; i++) {
    const c = line[i];
    if (!quoted && (c === ' ' || c === '\t')) { if (cur !== null) out.push(cur); cur = null; continue; }
    cur = cur ?? '';
    const back = /^\\+(?=")/.exec(line.slice(i));
    if (back) { cur += '\\'.repeat(back[0].length >> 1); i += back[0].length; if (back[0].length % 2) { cur += '"'; continue; } }
    if (line[i] !== '"') cur += line[i];
    else if (quoted && line[i + 1] === '"') { cur += '"'; i++; } else quoted = !quoted;
  }
  if (cur !== null) out.push(cur);
  return out;
}

const CURL_VALUES = /^--(header|data|data-ascii|data-binary|data-raw|data-urlencode|json|user|request|url|cookie|cookie-jar|user-agent|referer|cert|key|pass|cacert|capath|cert-type|key-type|proxy|proxy-user|noproxy|connect-timeout|max-time|resolve|connect-to|output|output-dir|write-out|retry|retry-delay|retry-max-time|form|form-string|upload-file|oauth2-bearer|tls-max|ciphers|interface|range|dump-header|config|netrc-file|limit-rate|max-redirs|unix-socket|service-name|trace|trace-ascii|stderr)$/;
const CURL_SHORT = { H: 'header', d: 'data', u: 'user', X: 'request', b: 'cookie', c: 'cookie-jar', A: 'user-agent', e: 'referer', E: 'cert', x: 'proxy', U: 'proxy-user', m: 'max-time', o: 'output', w: 'write-out', F: 'form', T: 'upload-file', r: 'range', D: 'dump-header', K: 'config', k: 'insecure', C: 'continue-at', P: 'ftp-port', Q: 'quote', t: 'telnet-option', y: 'speed-time', Y: 'speed-limit', z: 'time-cond' };

// Reads a curl command line into a request description. Throws when there is no URL.
function parseCurl(text) {
  // <<'END' … END gives the body for "--data-binary @-"
  let stdin = null; const vars = [];
  text = text.trim().replace(/^[$>%#]\s+(?=\S)/, '').replace(/<<-?[ \t]*(["']?)([\w.-]+)\1([^\n]*)\n([\s\S]*?)(?:^|\n)\2[ \t]*\r?(?=\n|$)/, (_, q, end, rest, body) => { stdin = body.replace(/\r$/, ''); return rest; });
  const w = shellWords(text, vars);
  const named = /^(.*[\\/])?curl(\.exe)?$/i.test(w[0] || ''); if (named) w.shift();
  const r = { endpoint: '', headers: [], body: '', action: '', soapVersion: '', auth: null, notes: [], timeoutSec: 0 };
  const data = []; let scheme = 'basic', user = null;
  const use = (opt, v) => {
    if (opt === 'header') r.headers.push(v);
    else if (/^data(-ascii|-binary|-raw)?$|^json$/.test(opt)) data.push(opt === 'data-raw' ? { v } : v === '@-' && stdin !== null ? { v: stdin } : { v, file: v.startsWith('@') });
    else if (opt === 'user') user = v;
    else if (/^(basic|digest|ntlm)$/.test(opt)) scheme = opt;
    else if (opt === 'oauth2-bearer') r.auth = { type: 'bearer', token: v };
    else if (opt === 'url') r.endpoint = v;
    else if (opt === 'user-agent') r.headers.push('User-Agent: ' + v);
    else if (opt === 'referer') r.headers.push('Referer: ' + v);
    else if (opt === 'cookie') { if (v.includes('=')) r.headers.push('Cookie: ' + v); else r.notes.push('The cookies in the file ' + v + ' were not imported.'); }
    else if (opt === 'max-time') r.timeoutSec = Math.min(Math.ceil(parseFloat(v)) || 0, 86400);
    else if (opt === 'insecure') r.notes.push('-k (skip TLS verification) was ignored: set it on a connection profile.');
    else if (/^(cert|key|pass|cacert|capath|cert-type|key-type|proxy|proxy-user|connect-timeout|resolve|connect-to)$/.test(opt)) r.notes.push(`--${opt} was ignored: configure it on a connection profile.`);
    else if (/^(form|form-string|upload-file|data-urlencode|config)$/.test(opt)) r.notes.push(`--${opt} was not imported.`);
    // others (-s, -v, -i, --compressed, …) do not change the request
  };
  for (let i = 0; i < w.length; i++) {
    const a = w[i], long = /^--([\w-]+)(?:=([\s\S]*))?$/.exec(a);
    if (long) { const takes = CURL_VALUES.test('--' + long[1]); use(long[1], long[2] ?? (takes ? w[++i] ?? '' : '')); }
    else if (/^-[^-]/.test(a)) { // -sSd 'body', -H'a: b'
      for (let k = 1; k < a.length; k++) {
        const opt = CURL_SHORT[a[k]]; if (!opt) continue;
        if (opt === 'insecure') { use(opt); continue; }
        use(opt, k + 1 < a.length ? a.slice(k + 1) : w[++i] ?? ''); break;
      }
    } else if (/^https?:\/\//i.test(a)) r.endpoint = a;
    else if (named && !r.endpoint && /^[^\s\\"'<^-]\S*$/.test(a)) r.endpoint = a;
  }
  if (!r.endpoint) throw new Error('No URL found in the curl command');
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(r.endpoint) && !r.endpoint.startsWith('${')) r.endpoint = 'http://' + r.endpoint;
  if (user !== null) { const k = user.indexOf(':'); r.auth = { type: scheme, username: k < 0 ? user : user.slice(0, k), password: k < 0 ? '' : user.slice(k + 1) }; }
  const fileRef = data.find(d => d.file);
  if (fileRef) r.notes.push(`The body in ${fileRef.v.slice(1) === '-' ? 'the standard input' : 'the file ' + fileRef.v.slice(1)} was not imported: paste its content into the Body tab.`);
  r.body = data.filter(d => !d.file).map(d => d.v).join('&');
  if (vars.length) r.notes.push('It uses shell variables, so give these a value in an environment: ' + [...new Set(vars)].join(', ') + '.');
  const hs = [];
  for (const h of r.headers) {
    const k = h.indexOf(':'); if (k < 1) continue;
    const name = h.slice(0, k).trim(), v = h.slice(k + 1).trim(), ln = name.toLowerCase();
    if (ln === 'content-type') {
      if (/soap\+xml/i.test(v)) r.soapVersion = '1.2';
      const am = v.match(/action="?([^";]*)"?/i); if (am) r.action = am[1];
    } else if (ln === 'soapaction') r.action = v.replace(/^"(.*)"$/, '$1');
    else if (!v || /^(content-length|accept-encoding|connection|transfer-encoding)$/.test(ln)) { /* SoapDeck sets these itself */ }
    else if (ln === 'accept' && /soap|xml|\*\/\*/.test(v)) { /* default */ }
    else if (ln === 'authorization' && /^basic /i.test(v) && !r.auth) { try { const d = atob(v.slice(6).trim()), k2 = d.indexOf(':'); r.auth = { type: 'basic', username: d.slice(0, k2), password: d.slice(k2 + 1) }; } catch { hs.push({ k: name, v }); } }
    else if (ln === 'authorization' && /^bearer /i.test(v) && !r.auth) r.auth = { type: 'bearer', token: v.slice(7).trim() };
    else hs.push({ k: name, v });
  }
  r.headers = hs;
  if (!r.soapVersion) r.soapVersion = r.body.includes(ENV12) ? '1.2' : '1.1';
  return r;
}

function newRawRequest(target) {
  const raws = visProjects().filter(p => p.raw);
  const cur = target || raws[0] || null;
  modal(`<h3>New raw request <span class="muted" style="font-weight:400">(no WSDL needed)</span></h3><div class="grid2">
    ${field('Import', '<textarea id="imp" style="height:90px" placeholder="Paste a curl command or a SOAP envelope to fill in the fields below (optional)"></textarea>')}
    ${field('Name', '<input id="rn" placeholder="GetUser">')}
    ${field('Endpoint URL', '<input id="re" placeholder="https://host/service   (supports ${vars})">')}
    ${field('SOAP version', '<select id="rv"><option value="1.1">SOAP 1.1</option><option value="1.2">SOAP 1.2</option></select>')}
    ${field('SOAP action', '<input id="ra" placeholder="(optional)">')}
    ${field('Project', '<select id="rp"></select>')}
    </div><p class="muted" id="rnote"></p>
    <div class="row"><button id="cancel">Cancel</button><button id="ok" class="primary">Create</button></div>`, c => {
    $('#rp', c).innerHTML = visProjects().map(p => `<option value="${esc(p.id)}" ${cur && cur.id === p.id ? 'selected' : ''}>${esc(p.name)}${p.raw ? '' : ' (WSDL project)'}</option>`).join('') + `<option value="" ${cur ? '' : 'selected'}>➕ New raw project “Raw requests”</option>`;
    let parsed = null;
    const imp = $('#imp', c);
    imp.oninput = () => {
      const t = imp.value.trim(); parsed = null; $('#rnote', c).textContent = '';
      if (!t) return;
      try {
        if (t.startsWith('<')) {
          parsed = { body: t, headers: [], soapVersion: t.includes(ENV12) ? '1.2' : '1.1', notes: [] };
        } else {
          parsed = parseCurl(t);
          $('#re', c).value = parsed.endpoint;
          $('#ra', c).value = parsed.action;
          if (!$('#rn', c).value) { try { $('#rn', c).value = (parsed.action.split(/[\/#:]/).filter(Boolean).pop()) || new URL(parsed.endpoint).pathname.split('/').filter(Boolean).pop() || ''; } catch { } }
          $('#rnote', c).textContent = [`Imported ${parsed.headers.length} extra header(s)${parsed.auth ? ', auth' : ''}${parsed.body ? ', body' : ''}.`, ...parsed.notes].join(' ');
        }
        $('#rv', c).value = parsed.soapVersion;
      } catch (e) { $('#rnote', c).textContent = e.message; }
    };
    $('#cancel', c).onclick = closeModal;
    $('#ok', c).onclick = () => {
      const endpoint = $('#re', c).value.trim();
      if (!endpoint) return toast('Enter the endpoint URL', true);
      let p = ws.projects.find(x => x.id === $('#rp', c).value);
      if (!p) { p = { id: uid(), name: 'Raw requests', raw: true, source: '', profileId: '', requests: [], suites: [], workspace: curWs() }; ws.projects.push(p); models[p.id] = { services: [], warnings: [] }; }
      const ver = $('#rv', c).value;
      const body = parsed && parsed.body ? parsed.body : rawTemplate(ver);
      const name = $('#rn', c).value.trim() || 'Raw request ' + (p.requests.length + 1);
      const r = {
        id: uid(), name, opKey: 'raw/' + uid(), endpoint, action: $('#ra', c).value.trim(), soapVersion: ver, body,
        headers: parsed ? parsed.headers : [], auth: parsed && parsed.auth ? Object.assign({ type: 'none' }, parsed.auth) : { type: 'none' },
        security: { usernameToken: false, passwordType: 'text', nonce: false, created: false, timestamp: false, mustUnderstand: false, addressing: false },
        assertions: [{ type: 'status', value: '200' }, { type: 'noFault', value: '' }],
        ...(parsed && parsed.timeoutSec && parsed.timeoutSec !== 60 ? { transport: { timeoutSec: parsed.timeoutSec } } : {}),
      };
      p.requests.push(r); collapsed[p.id] = false; save(); closeModal(); openReq(r.id);
    };
    $('#re', c).focus();
  });
}

// ---------- modals ----------
function modal(html, build) {
  const m = $('#modal'); const c = $('#modalCard'); c.className = 'card'; c.innerHTML = html; m.classList.remove('hidden');
  m.onmousedown = e => { if (e.target === m) closeModal(); };
  m.canClose = null;
  build && build(c);
}
function closeModal() {
  const m = $('#modal');
  if (m.canClose && !m.canClose()) return;
  m.canClose = null;
  m.classList.add('hidden');
  if ($('#modalCard').classList.contains('cg')) $('#modalCard').replaceChildren();
}

function profileOptions(sel) { return '<option value="">(none — system trust, no client cert)</option>' + ws.profiles.map(x => `<option value="${esc(x.id)}" ${x.id === sel ? 'selected' : ''}>${esc(x.name)}</option>`).join(''); }

// ---- WSDL upload: files are stored in the app's data folder so relative imports keep working ----
const WSDL_EXT = /\.(wsdl|xsd|xml|dtd|xsl|xslt)$/i;
function readB64(file) { return new Promise((res, rej) => { const r = new FileReader(); r.onload = () => res(String(r.result).split(',')[1] || ''); r.onerror = () => rej(r.error); r.readAsDataURL(file); }); }
// The name of a file's first element, without its prefix. Comments of any length can stand before it.
async function rootName(file) {
  for (let n = 12000; ; n *= 8) {
    const start = new Uint8Array(await file.slice(0, n).arrayBuffer());
    let t = new TextDecoder(start[0] === 0xff || start[1] === 0 ? 'utf-16le' : start[0] === 0xfe || start[0] === 0 ? 'utf-16be' : 'utf-8').decode(start); // the names searched for are ASCII
    for (let end; (end = /^\s*<(\?|!--|!)/.exec(t));) { // <?xml …?>, comments and a DOCTYPE
      const close = { '?': '?>', '!--': '-->', '!': '>' }[end[1]], at = t.indexOf(close, end[0].length);
      if (at < 0) { t = ''; break; }
      t = t.slice(at + close.length);
    }
    const m = /^\s*<(?:[^\s:<>\/]+:)?([^\s:<>\/]+)[\s\/>]/.exec(t);
    if (m || n >= file.size) return m ? m[1] : '';
  }
}
async function uploadWsdlFiles(files, c) {
  const list = [...files].filter(f => WSDL_EXT.test(f.name));
  const note = $('#upnote', c), sel = $('#mainsel', c);
  if (!list.length) { note.textContent = 'No .wsdl / .xsd / .xml files in that selection'; return; }
  const total = list.reduce((a, f) => a + f.size, 0);
  if (total > 40 << 20) { note.textContent = 'Selection is larger than 40 MB'; return; }
  note.textContent = `Uploading ${list.length} file(s)…`;
  try {
    const payload = [];
    for (const f of list) payload.push({ name: f.webkitRelativePath || f.name, base64: await readB64(f), head: '' });
    // which file is the WSDL? look at the start of each document for a definitions/description root
    const mains = [];
    for (let i = 0; i < list.length; i++) if (/^(definitions|description)$/.test(await rootName(list[i]))) mains.push(i);
    const r = await api('upload', { body: { files: payload.map(({ name, base64 }) => ({ name, base64 })) } });
    const paths = mains.map(i => ({ name: payload[i].name, path: r.paths[payload[i].name] }));
    if (!paths.length) { note.textContent = `Uploaded ${list.length} file(s), but none is a WSDL document (no <definitions>/<description> root)`; return; }
    $('#s', c).value = paths[0].path;
    if ($('#n', c) && !$('#n', c).value) $('#n', c).value = paths[0].name.split('/').pop().replace(/\.[^.]*$/, '');
    note.textContent = `Uploaded ${list.length} file(s). Using ${paths[0].name}.`;
    sel.style.display = paths.length > 1 ? '' : 'none';
    if (paths.length > 1) { sel.innerHTML = paths.map(x => `<option value="${esc(x.path)}">${esc(x.name)}</option>`).join(''); sel.onchange = () => { $('#s', c).value = sel.value; }; }
  } catch (e) { note.textContent = 'Upload failed: ' + e.message; }
}
async function droppedFiles(dt) { // files, or the contents of dropped folders (preserving relative paths)
  const out = [];
  const walk = async (entry, prefix) => {
    if (entry.isFile) { const f = await new Promise(r => entry.file(r)); Object.defineProperty(f, 'webkitRelativePath', { value: prefix + entry.name }); out.push(f); }
    else if (entry.isDirectory) {
      const rd = entry.createReader();
      for (;;) { const batch = await new Promise(r => rd.readEntries(r)); if (!batch.length) break; for (const e of batch) await walk(e, prefix + entry.name + '/'); }
    }
  };
  const entries = [...dt.items].map(i => i.webkitGetAsEntry && i.webkitGetAsEntry()).filter(Boolean);
  if (entries.length) for (const e of entries) await walk(e, ''); else out.push(...dt.files);
  return out;
}
function wireUpload(c) {
  const pick = dir => { const i = document.createElement('input'); i.type = 'file'; i.multiple = true; if (dir) i.webkitdirectory = true; else i.accept = '.wsdl,.xsd,.xml'; i.onchange = () => uploadWsdlFiles(i.files, c); i.click(); };
  $('#bf', c).onclick = () => pick(false);
  $('#bd', c).onclick = () => pick(true);
  const z = $('#drop', c);
  z.ondragover = e => { e.preventDefault(); z.classList.add('over'); };
  z.ondragleave = () => z.classList.remove('over');
  z.ondrop = async e => { e.preventDefault(); z.classList.remove('over'); uploadWsdlFiles(await droppedFiles(e.dataTransfer), c); };
}

// typed holds what is in the fields when the dialog comes back from the connection profiles. The project itself only
// changes with Save.
const setDescription = (o, text) => { if (text.trim()) o.description = text; else delete o.description; };
function editProject(p, forceNew, typed) {
  const isNew = !p || !!forceNew;
  p = p || { id: uid(), name: '', source: '', profileId: '', requests: [] };
  if (p.raw) return modal(`<h3>Edit raw project</h3><div class="grid2">${field('Name', '<input id="n">')}${field('Connection profile', '<select id="pr"></select>')}${field('Description', '<textarea id="pd" class="desc" placeholder="What this project is for"></textarea>')}</div><p class="muted">Applies TLS / mTLS / proxy settings to every request in this project, including suites and load tests.</p><div class="row"><button id="cancel">Cancel</button><button id="ok" class="primary">Save</button></div>`, c => {
    $('#n', c).value = p.name; $('#pd', c).value = p.description ?? ''; $('#pr', c).innerHTML = profileOptions(p.profileId); $('#cancel', c).onclick = closeModal;
    $('#ok', c).onclick = () => { p.name = $('#n', c).value.trim() || p.name; p.profileId = $('#pr', c).value; setDescription(p, $('#pd', c).value); save(); closeModal(); renderTree(); };
  });
  modal(`<h3>${isNew ? 'Add WSDL' : 'Edit project'}</h3>${isNew ? '<p class="muted" style="margin-top:-6px">Have a project already? <a href="#" id="impLink">Import a SoapDeck project folder or file, or a SoapUI project…</a></p>' : ''}<div class="grid2">
    ${field('Name', '<input id="n" placeholder="My service">')}
    ${field('WSDL URL / file path', '<input id="s" placeholder="https://host/svc?wsdl  or  C:/wsdl/service.wsdl">')}
    ${field('…or upload', '<div id="drop" class="dropzone"><button id="bf" type="button">Choose file(s)…</button> <button id="bd" type="button">Choose folder…</button> <span class="muted" id="upnote">or drop WSDL / XSD files here</span><select id="mainsel" style="display:none;margin-top:6px"></select></div>')}
    ${field('Connection profile', '<div style="display:flex;gap:8px"><select id="pr" style="flex:1"></select><button id="mp" type="button">Manage…</button></div>')}
    ${field('…or paste WSDL XML', '<textarea id="x" placeholder="&lt;wsdl:definitions …"></textarea>')}
    ${isNew ? '' : field('Description', '<textarea id="pd" class="desc" placeholder="What this project is for"></textarea>')}
    </div><p class="muted">The connection profile holds the client certificate (mTLS), trusted CAs and proxy. It is used to load the WSDL and for every request in this project; a single request can pick a different one from the selector next to its URL.</p>
    <div class="row"><button id="cancel">Cancel</button><button id="ok" class="primary">${isNew ? 'Load' : 'Save'}</button></div>`, c => {
    const now = { name: p.name, source: p.source || '', profileId: p.profileId, description: p.description ?? '', ...typed }, pasted = now.source.trim().startsWith('<');
    $('#n', c).value = now.name; $('#s', c).value = pasted ? '' : now.source; $('#x', c).value = pasted ? now.source : ''; $('#pr', c).innerHTML = profileOptions(now.profileId);
    if (!isNew) $('#pd', c).value = now.description;
    $('#cancel', c).onclick = closeModal;
    if ($('#impLink', c)) $('#impLink', c).onclick = e => { e.preventDefault(); importProject(); };
    wireUpload(c);
    $('#mp', c).onclick = () => { // keep what was typed, manage profiles, then come back to this dialog
      const x = $('#x', c).value.trim(), s = $('#s', c).value.trim();
      const typed = { name: $('#n', c).value.trim(), source: x || s, profileId: $('#pr', c).value, description: $('#pd', c)?.value ?? '' };
      editProfiles({ id: typed.profileId, url: /^https?:/i.test(s) ? s : '', onDone: id => editProject(p, isNew, { ...typed, profileId: id || (ws.profiles.some(x => x.id === typed.profileId) ? typed.profileId : '') }) });
    };
    $('#ok', c).onclick = () => {
      const x = $('#x', c).value.trim(), s = $('#s', c).value.trim();
      if (!x && !s) return toast('Enter a WSDL location or paste XML', true);
      const was = { name: p.name, source: p.source, profileId: p.profileId };
      p.source = x || s; p.name = $('#n', c).value.trim() || (x ? 'Pasted WSDL' : s.split(/[\\/]/).pop().replace(/\?.*$/, '')) || 'Project'; p.profileId = $('#pr', c).value;
      if (!reviewSource(p)) { Object.assign(p, was); return; }
      if (!isNew) setDescription(p, $('#pd', c).value);
      if (isNew) { p.workspace = curWs(); ws.projects.push(p); } save(); closeModal(); loadModel(p, true);
    };
  });
}

// ---- project files (folders for git, bundles, SoapUI import) ----
let linkStatus = {};
async function refreshLinkStatus() {
  if (!ws.projects.some(p => p.file)) { linkStatus = {}; return; }
  try { const st = await api('project/status'); const was = JSON.stringify(linkStatus); linkStatus = st; if (JSON.stringify(st) !== was) renderTree(); } catch { }
}
addEventListener('focus', () => refreshLinkStatus());
const plural = (n, w) => `${n} ${w}${n === 1 ? '' : 's'}`;
function download(name, text, type) {
  const a = document.createElement('a'); a.href = URL.createObjectURL(new Blob([text], { type: type || 'application/json' })); a.download = name;
  document.body.append(a); a.click(); a.remove(); setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}
function secretsNote(list) {
  return list && list.length ? `<div class="tip">${icon('lock')}<div>Left out: ${plural(list.length, 'secret')} (passwords, tokens, private keys). They stay in this SoapDeck; whoever opens the file fills in their own, or uses <code>\${variables}</code>.<details><summary class="muted">Which</summary><div class="muted mono">${list.map(esc).join('<br>')}</div></details></div></div>` : '';
}

// reloadProject takes the project from its folder. If requests in it go to other servers than before, the server sends
// the list of them instead (review, moved), and the reload waits until the user agrees to that list.
async function reloadProject(p, agreed) {
  try {
    await flushSave();
    const r = await api('project/reload', { body: { project: p, agreed: agreed || '' } });
    if (r.review) return movedDialog(p, r);
    const i = ws.projects.indexOf(p); if (i < 0) return closeModal();
    const np = { requests: [], suites: [], ...r.project };
    (r.profiles || []).forEach(pr => { if (!ws.profiles.find(x => x.id === pr.id)) ws.profiles.push(pr); });
    checkMocks(np); ws.projects[i] = np; save(); delete models[p.id]; await refreshLinkStatus(); closeModal(); renderTree(); renderTabs(); renderEditor(); loadModel(np, true);
    toast('Reloaded from the folder');
  } catch (e) { toast(e.message, true); }
}
function movedDialog(p, { review, moved }) {
  const by = new Map(); // one entry per change, so that many requests cannot hide a server
  for (const m of moved) { const k = JSON.stringify([m.to, m.from, m.why || '']); by.set(k, [...(by.get(k) || []), m.request]); }
  const cut = s => { s = String(s || 'Unnamed').replace(/[\p{C}\s]+/gu, ' ').trim(); return s.length > 60 ? s.slice(0, 60) + '…' : s; };
  const names = l => l.slice(0, 3).map(cut).join(', ') + (l.length > 3 ? ` and ${l.length - 3} more` : '');
  modal(`<h3>Check where requests go · ${esc(cut(p.name))}</h3>
    <p>The changed project folder sends ${plural(moved.length, 'request')} somewhere new. When you send ${moved.length === 1 ? 'it' : 'them'}, your saved passwords and variables go there too.</p>
    <ul class="moved">${[...by].map(([k, l]) => { const [to, from, why] = JSON.parse(k); return `<li><b class="mono">${esc(to)}</b>${why.split('\n').filter(Boolean).map(w => `<div class="warn">${esc(w)}</div>`).join('')}<div class="muted">${from && from !== to ? `Before: <span class="mono">${esc(from)}</span> · ` : ''}${from ? '' : 'New: '}${esc(names(l))}</div></li>`; }).join('')}</ul>
    <p class="muted">If you did not expect this, cancel and look at who changed the folder. Until you reload, SoapDeck keeps your version and does not write to the folder.</p>
    <div class="row"><button id="mvCancel">Cancel</button><button id="mvOk" class="primary">Reload and use these servers</button></div>`, c => {
    $('#mvCancel', c).onclick = closeModal;
    $('#mvOk', c).onclick = () => reloadProject(p, review);
    $('#mvCancel', c).focus();
  });
}

function projectFileDialog(p) {
  const st = linkStatus[p.id];
  const stateText = !p.file ? '' : !st ? 'Checking…' : st.state === 'ok' ? 'Up to date' : st.state === 'changed' ? 'Changed outside SoapDeck (for example a git pull). Reload to take those changes; until then SoapDeck does not write to the folder.' : st.state === 'missing' ? 'The folder is gone, so nothing is saved to it. Create it again, or unlink the project.' : 'Writing failed: ' + esc(st.message || '');
  modal(`<h3>Project file · ${esc(p.name)}</h3>
    <div class="section">Folder (for git)</div>
    ${p.file ? `<p>Saved to <code>${esc(p.file)}</code> on every change.</p><p class="${st && st.state !== 'ok' ? 'warn' : 'muted'}">${stateText}</p>
      <div class="inline-btns">${st && st.state === 'missing' ? `<button id="pfAgain" class="primary">${icon('folder')} Create the folder again</button>` : ''}<button id="pfReload" ${st && st.state === 'missing' ? 'disabled' : st && st.state === 'changed' ? 'class="primary"' : ''}>${icon('refresh')} Reload from folder</button><button id="pfUnlink">Unlink</button></div>`
    : `<p class="muted">SoapDeck writes the project to the folder (<code>soapdeck.json</code>, one <code>.xml</code> file per request body, and copies of local WSDL files) and keeps it up to date on every change. Commit the folder to git; teammates import it the same way. Passwords and private keys are never written.</p>
      ${field('Folder', '<div style="display:flex;gap:8px"><input id="pfPath" placeholder="C:/work/my-service-soapdeck" style="flex:1"><button id="pfSave" class="primary">Save to folder</button></div>')}`}
    <div class="section">Single file</div>
    <p class="muted">One <code>.soapdeck.json</code> file with everything inline, to send to someone or attach to a ticket.</p>
    <div class="inline-btns"><button id="pfDown">${icon('downArrow')} Download project file</button></div>
    <div id="pfOut"></div>
    <div class="row"><button id="pfClose" class="primary">Done</button></div>`, async c => {
    $('#pfClose', c).onclick = closeModal;
    const out = $('#pfOut', c);
    const body = fmt => ({ project: p, profiles: ws.profiles, format: fmt });
    $('#pfDown', c).onclick = async () => {
      try { const r = await api('project/export', { body: body('bundle') }); download(r.name, r.content); out.innerHTML = secretsNote(r.secretsRemoved) + (r.warnings || []).map(w => `<div class="warn">${esc(w)}</div>`).join(''); }
      catch (e) { toast(e.message, true); }
    };
    const saveTo = async path => {
      try {
        const r = await api('project/export', { body: { ...body('folder'), path } });
        p.file = r.path; await flushSave(); await refreshLinkStatus(); renderTree();
        projectFileDialog(p); $('#pfOut').innerHTML = `<div class="ok">Saved to ${esc(r.path)}</div>` + secretsNote(r.secretsRemoved) + (r.warnings || []).map(w => `<div class="warn">${esc(w)}</div>`).join('');
      } catch (e) { toast(e.message, true); }
    };
    if (p.file) {
      $('#pfUnlink', c).onclick = () => { delete p.file; delete linkStatus[p.id]; save(); renderTree(); closeModal(); toast('Unlinked. The folder was left as it is.'); };
      $('#pfReload', c).onclick = () => reloadProject(p);
      if ($('#pfAgain', c)) $('#pfAgain', c).onclick = () => saveTo(p.file);
      const shown = $('#pfReload', c); // once the state is known, unless this dialog is closed or replaced by then
      if (!st) refreshLinkStatus().then(() => { if (linkStatus[p.id] && shown.isConnected && !$('#modal').classList.contains('hidden')) projectFileDialog(p); });
    } else {
      $('#pfSave', c).onclick = () => {
        const path = $('#pfPath', c).value.trim().replace(/^"|"$/g, '');
        if (!path) return toast('Enter a folder path', true);
        saveTo(path);
      };
    }
  });
}

function importProject() {
  modal(`<h3>Import project</h3>
    <p class="muted">A SoapDeck project folder (or its <code>soapdeck.json</code>), a <code>.soapdeck.json</code> file, or a SoapUI project (<code>*-soapui-project.xml</code>). An imported folder stays linked: SoapDeck saves your changes back to it.</p>
    ${field('Path', '<div style="display:flex;gap:8px"><input id="ipPath" placeholder="C:/work/my-service-soapdeck  or  C:/soapui/Billing-soapui-project.xml" style="flex:1"><button id="ipGo" class="primary">Import</button></div>')}
    ${field('…or a file', '<div id="ipDrop" class="dropzone"><button id="ipPick" type="button">Choose file…</button> <span class="muted">or drop a .soapdeck.json or SoapUI .xml here</span></div>')}
    <div class="row"><button id="ipCancel">Cancel</button></div>`, c => {
    $('#ipCancel', c).onclick = closeModal;
    const run = async body => { try { const r = await api('project/import', { body }); closeModal(); mergeImported(r); } catch (e) { toast(e.message, true); } };
    $('#ipGo', c).onclick = () => { const v = $('#ipPath', c).value.trim(); if (!v) return toast('Enter a path', true); run({ path: v }); };
    $('#ipPath', c).onkeydown = e => { if (e.key === 'Enter') $('#ipGo', c).click(); };
    const useFile = async f => run({ content: await readText(f) });
    $('#ipPick', c).onclick = () => pickFile('.json,.xml', useFile);
    const z = $('#ipDrop', c);
    z.ondragover = e => { e.preventDefault(); z.classList.add('over'); };
    z.ondragleave = () => z.classList.remove('over');
    z.ondrop = e => { e.preventDefault(); z.classList.remove('over'); const f = e.dataTransfer.files[0]; if (f) useFile(f); };
    const path = $('#ipPath', c); setTimeout(() => path.focus(), 0); // another dialog may have replaced this one by then
  });
}

// Give a copy fresh ids, keeping suite steps pointing at their requests.
function reId(p) {
  const map = {}; p.id = uid(); delete p.file;
  for (const r of p.requests || []) { map[r.id] = uid(); r.id = map[r.id]; }
  p.suites = (p.suites || []).map(cloneSuite);
  for (const su of p.suites) for (const cs of su.cases) for (const st of cs.steps) if (map[st.requestId]) st.requestId = map[st.requestId];
}

function mergeImported(res) {
  const added = [];
  for (const { project, profiles } of res.projects) {
    const p = { requests: [], suites: [], profileId: '', ...project }; checkMocks(p);
    (profiles || []).forEach(pr => { if (!ws.profiles.find(x => x.id === pr.id)) ws.profiles.push(pr); });
    p.workspace = curWs();
    const ex = ws.projects.findIndex(x => x.id === p.id);
    if (ex >= 0) {
      if (confirm(`"${ws.projects[ex].name}" is already here. OK replaces it with the imported version; Cancel imports a separate copy.`)) {
        const old = ws.projects[ex]; old.requests.forEach(r => closeTab(r.id, true)); ws.projects[ex] = p;
      } else { reId(p); p.name += ' (imported)'; ws.projects.push(p); }
    } else ws.projects.push(p);
    added.push(p);
  }
  for (const e of res.envs || []) {
    let name = e.name, n = 2; while (ws.envs.find(x => x.name === name)) name = `${e.name} ${n++}`;
    ws.envs.push({ ...e, id: uid(), name, workspace: curWs() });
  }
  save(); renderEnvSel(); renderTree(); renderEditor(); refreshLinkStatus();
  added.forEach(p => { delete models[p.id]; loadModel(p, true); });
  const reqs = added.reduce((n, p) => n + p.requests.length, 0), suites = added.reduce((n, p) => n + (p.suites || []).length, 0);
  const notes = res.warnings || [], miss = res.secretsMissing || [];
  if (!notes.length && !miss.length && !(res.envs || []).length) return toast(`Imported ${added.map(p => p.name).join(', ')}: ${plural(reqs, 'request')}, ${plural(suites, 'suite')}`);
  modal(`<h3>Imported ${esc(added.map(p => p.name).join(', '))}</h3>
    <p>${esc(plural(reqs, 'request'))}, ${esc(plural(suites, 'test suite'))}${(res.envs || []).length ? `, and environment <b>${esc(ws.envs[ws.envs.length - 1].name)}</b> with the project's properties (pick it in the Environment menu to use them)` : ''}.</p>
    ${miss.length ? secretsNote(miss).replace('Left out', 'Not in the file') : ''}
    ${notes.length ? `<div class="section">Not imported or changed</div><ul class="muted" style="margin:0;padding-left:18px">${notes.map(w => `<li>${esc(w)}</li>`).join('')}</ul>` : ''}
    <div class="row"><button id="imOk" class="primary">Done</button></div>`, c => { $('#imOk', c).onclick = closeModal; });
}

// ---- connection profiles ----
const readText = f => new Promise((res, rej) => { const r = new FileReader(); r.onload = () => res(r.result); r.onerror = rej; r.readAsText(f); });
const derToPem = buf => { let s = ''; new Uint8Array(buf).forEach(b => s += String.fromCharCode(b)); return '-----BEGIN CERTIFICATE-----\n' + btoa(s).replace(/(.{64})/g, '$1\n').replace(/\n$/, '') + '\n-----END CERTIFICATE-----\n'; };
function pickFile(accept, cb) {
  const i = document.createElement('input'); i.type = 'file'; i.accept = accept || '';
  i.onchange = () => { if (i.files[0]) cb(i.files[0]); }; i.click();
}

// Probe a URL with a profile's TLS settings and draw the diagnosis. Resolves with the result.
async function probeTls(host, prof, url, onChange) {
  host.innerHTML = '<div class="muted">Connecting…</div>';
  let r;
  try { r = await api('tls/probe', { body: { endpoint: url, tls: prof.tls || {}, proxy: prof.proxy || '', vars: envVars() } }); }
  catch (e) { host.innerHTML = `<div class="err">${esc(e.message)}</div>`; return null; }
  const row = (ok, text, extra) => `<div class="${ok === true ? 'ok' : ok === false ? 'err' : 'muted'}">${ok === true ? '✔' : ok === false ? '✘' : '•'} ${text}${extra ? ` <span class="muted">${extra}</span>` : ''}</div>`;
  let h = row(r.reached, r.reached ? `TLS handshake (${esc(r.tlsVersion)}, ${esc(r.cipher)})` : 'TLS handshake failed', r.reached ? '' : esc(r.error));
  if (r.reached) {
    h += row(r.verified, r.verified ? 'Server certificate is trusted' : 'Server certificate is NOT trusted', esc(r.verifyError));
    h += r.clientCertRequested ? row(r.clientCertConfigured, r.clientCertConfigured ? 'Server asks for a client certificate — sent yours' : 'Server asks for a client certificate — none configured') : row(null, 'Server does not ask for a client certificate');
    h += r.httpStatus ? row(true, `HTTP response received (${r.httpStatus})`) : row(false, 'No HTTP response', esc(r.error));
  }
  if (r.hints.length) h += '<div style="margin:8px 0">' + r.hints.map(x => `<div>→ ${esc(x)}</div>`).join('') + '</div>';
  if (r.chain && r.chain.length) {
    h += '<div class="section" style="margin-top:10px">Certificate chain sent by the server</div>' + r.chain.map((c, i) => `<div style="margin-bottom:6px"><b>${i}</b> ${esc(c.subject)}${c.selfSigned ? ' <span class="badge">self-signed</span>' : c.isCa ? ' <span class="badge">CA</span>' : ''}<br><span class="muted">issued by ${esc(c.issuer)} · expires ${esc(c.notAfter.slice(0, 10))}<br>SHA-256 <code style="word-break:break-all">${esc(c.sha256.replace(/(..)(?!$)/g, '$1:'))}</code></span></div>`).join('');
  }
  if (r.acceptableCAs && r.acceptableCAs.length) h += `<div class="muted">Client certificates accepted from: ${esc(r.acceptableCAs.join('; '))}</div>`;
  host.innerHTML = h;
  if (r.reached && !r.verified && r.chain && r.chain.length) {
    const top = r.chain[r.chain.length - 1];
    const T = (prof.tls = prof.tls || {});
    const needTrust = !r.chainTrusted, needName = r.nameMismatch && !T.skipHostnameCheck;
    if (needTrust || needName) {
      const parts = [];
      if (needTrust) parts.push(`trust “${top.subject.replace(/^CN=/, '').split(',')[0].slice(0, 40)}”`);
      if (needName) parts.push('ignore host name mismatch');
      const b = document.createElement('button'); b.className = 'primary'; b.style.marginTop = '8px';
      b.textContent = 'Fix: ' + parts.join(' and ');
      b.title = (needTrust ? 'Adds this certificate to the profile’s extra CAs — compare the SHA-256 fingerprint above with one from the service owner if you can. ' : '') + (needName ? 'The CA chain is still validated; only the host-name comparison is skipped.' : '');
      b.onclick = () => {
        if (needTrust) T.caPem = ((T.caPem || '').trim() + '\n' + top.pem).trim() + '\n';
        if (needName) T.skipHostnameCheck = true;
        save(); onChange && onChange(); probeTls(host, prof, url, onChange);
      };
      host.append(b);
    }
  }
  return r;
}

function editProfiles(opts = {}) {
  let cur = ws.profiles.find(x => x.id === opts.id) || ws.profiles[0] || null;
  let chosen = !!cur && cur.id === opts.id; // whoever only looks at the first profile has not chosen it
  const draw = () => modal(`<h3>Connections and certificates</h3>
   <p class="muted" style="margin-top:-6px">A connection profile holds the client certificate, trusted CAs, proxy and timeout. Pick one per project, or per request next to its URL.</p>
   <div class="row-inline" style="margin-bottom:var(--s4)"><select id="sel" style="flex:1" aria-label="Profile"></select><button id="new">${icon('plus')} New profile</button><button id="del" class="danger ghost">Delete</button></div>
   <div id="form"></div><div class="row"><button id="close" class="primary">Done</button></div>`, c => {
    const sel = $('#sel', c); sel.innerHTML = ws.profiles.map(x => `<option value="${esc(x.id)}" ${cur && x.id === cur.id ? 'selected' : ''}>${esc(x.name)}</option>`).join('') || '<option>(no profiles)</option>';
    sel.onchange = () => { cur = ws.profiles.find(x => x.id === sel.value); chosen = true; draw(); };
    $('#new', c).onclick = () => { cur = { id: uid(), name: 'Profile ' + (ws.profiles.length + 1), tls: { minVersion: '1.2' }, proxy: '', timeoutSec: 60 }; ws.profiles.push(cur); chosen = true; save(); draw(); };
    $('#del', c).onclick = () => { if (!cur || !confirm('Delete this profile?')) return; ws.profiles = ws.profiles.filter(x => x !== cur); ws.projects.forEach(p => { if (p.profileId === cur.id) p.profileId = ''; }); cur = ws.profiles[0] || null; chosen = false; save(); draw(); };
    $('#close', c).onclick = () => { closeModal(); renderTree(); opts.onDone && opts.onDone(chosen && cur ? cur.id : ''); };
    const f = $('#form', c);
    if (!cur) { f.innerHTML = '<div class="muted">Create a profile to configure client certificates, custom CAs and proxies.</div>'; return; }
    const T0 = cur.tls || {};
    const sub = (t, html) => `<details class="alt full"><summary>${t}</summary><div class="grid2">${html}</div></details>`;
    f.innerHTML = `<div class="grid2">
     ${field('Name', '<input id="nm">')}
     ${field('Test against', '<div class="row-inline"><input id="tu" placeholder="https://host/service"><button id="tt">Test connection</button></div>')}
     <div class="full" id="tres"></div></div>
     <div class="fold-list" style="margin-top:var(--s4)">
     ${foldHTML('prof.id', 'Client certificate (mTLS)', `<p class="muted" style="margin:0 0 var(--s3)">Use a .p12 / .pfx file, or a PEM certificate with its private key.</p><div class="grid2">
       ${field('PKCS#12 file', '<div class="filepick"><button id="bp12">Choose file…</button><span id="p12note" class="muted"></span><button id="xp12" class="ghost small hidden">Remove</button></div>')}
       ${field('PKCS#12 password', '<input id="p12p" type="password" autocomplete="off">')}
       ${field('PEM certificate', '<div class="filepick"><button id="bcert">Choose file…</button><span id="certnote" class="muted"></span><button id="xcert" class="ghost small hidden">Remove</button></div>')}
       ${field('PEM private key', '<div class="filepick"><button id="bkey">Choose file…</button><span id="keynote" class="muted"></span><button id="xkey" class="ghost small hidden">Remove</button></div>')}
       ${field('Key password', '<input id="kpw" type="password" autocomplete="off" placeholder="only for an encrypted key">')}
       ${sub('Paste PEM text or use file paths', `${field('Certificate PEM', '<textarea id="cp" placeholder="-----BEGIN CERTIFICATE-----"></textarea>')}${field('Private key PEM', '<textarea id="kp" placeholder="-----BEGIN PRIVATE KEY-----"></textarea>')}
        ${field('PKCS#12 path', '<input id="p12" placeholder="path on this computer">')}${field('PEM paths', '<div class="row-inline"><input id="cf" placeholder="client.crt"><input id="kf" placeholder="client.key"></div>')}`)}</div>`, null, !!(T0.pkcs12File || T0.clientCertPem || T0.clientCertFile))}
     ${foldHTML('prof.trust', 'Server trust', `<p class="muted" style="margin:0 0 var(--s3)">Add the CA when the service’s certificate comes from a private or government CA (“unknown authority”).</p><div class="grid2">
       ${field('Extra CA certificate', '<div class="filepick"><button id="bca">Add CA file…</button><span id="canote" class="muted"></span><button id="xca" class="ghost small hidden">Clear</button></div>')}
       ${field('Host name check', '<label class="check"><input type="checkbox" id="shn"> Ignore a host name mismatch</label><div class="help">The chain is still checked. For legacy certificates with only a CN.</div>')}
       ${field('Verification', '<label class="check"><input type="checkbox" id="ins"> Skip all certificate checks</label><div class="help err">Insecure: for testing only.</div>')}
       ${sub('Paste CA PEM or use a file path', `${field('CA PEM', '<textarea id="cap" placeholder="-----BEGIN CERTIFICATE-----"></textarea>')}${field('CA file path', '<input id="ca" placeholder="ca-bundle.pem">')}`)}</div>`)}
     ${foldHTML('prof.net', 'Proxy and timeout', `<div class="grid2">
       ${field('Proxy', '<input id="px" placeholder="empty: system proxy · none: direct · host:3128">')}
       ${field('Timeout', '<div class="row-inline"><input id="to" type="number" style="max-width:110px"><span class="muted">seconds</span></div>')}</div>`)}
     ${foldHTML('prof.tls', 'TLS options', `<div class="grid2">
       ${field('Minimum version', '<select id="mv" style="max-width:120px"><option>1.0</option><option>1.1</option><option>1.2</option><option>1.3</option></select>')}
       ${field('Server name (SNI)', '<input id="sn" placeholder="the endpoint host">')}
       ${field('HTTP/2', '<label class="check"><input type="checkbox" id="h2"> Allow HTTP/2</label><div class="help">Off sends HTTP/1.1, which SOAP servers expect.</div>')}</div>`)}
     </div>`;
    cur.tls = cur.tls || {};
    bind(f, cur, { nm: 'name', px: 'proxy', to: 'timeoutSec' });
    bind(f, cur.tls, { p12: 'pkcs12File', p12p: 'pkcs12Password', cf: 'clientCertFile', kf: 'clientKeyFile', kpw: 'clientKeyPassword', cp: 'clientCertPem', kp: 'clientKeyPem', ca: 'caFile', cap: 'caPem', sn: 'serverName', mv: 'minVersion', ins: 'insecureSkipVerify', shn: 'skipHostnameCheck', h2: 'allowHttp2' });
    $('#nm', f).addEventListener('change', () => { sel.selectedOptions[0].textContent = cur.name; });
    const setVal = (id, v) => { const e = $('#' + id, f); e.value = v; e.dispatchEvent(new Event('input')); e.dispatchEvent(new Event('change')); };
    // file pickers: PEM is read in the browser, .p12 is stored in the app's data folder
    const T = cur.tls, cnt = t => (t.match(/-----BEGIN CERTIFICATE-----/g) || []).length;
    let refresh = () => {
      const show = (id, txt, on) => { $('#' + id + 'note', f).textContent = txt; $('#x' + id, f).classList.toggle('hidden', !on); };
      const p12 = T.pkcs12File;
      show('p12', p12 ? '✔ ' + p12.split(/[\\/]/).pop() : 'none', !!p12);
      const cp = T.clientCertPem || '', kp = T.clientKeyPem || '';
      show('cert', cp ? `✔ ${cnt(cp)} certificate${cnt(cp) === 1 ? '' : 's'}${/PRIVATE KEY/.test(cp) ? ' + key in same file' : ''}` : T.clientCertFile ? '✔ ' + T.clientCertFile.split(/[\\/]/).pop() : 'none', !!(cp || T.clientCertFile));
      show('key', kp ? '✔ key loaded' : /PRIVATE KEY/.test(cp) ? 'included in the certificate file' : T.clientKeyFile ? '✔ ' + T.clientKeyFile.split(/[\\/]/).pop() : 'none', !!(kp || T.clientKeyFile));
      show('ca', T.caPem ? `✔ ${cnt(T.caPem)} certificate${cnt(T.caPem) === 1 ? '' : 's'} added` : T.caFile ? '✔ ' + T.caFile.split(/[\\/]/).pop() : 'none', !!(T.caPem || T.caFile));
      $('#shn', f).checked = !!T.skipHostnameCheck;
      for (const [id, k] of [['cp', 'clientCertPem'], ['kp', 'clientKeyPem'], ['cap', 'caPem'], ['p12', 'pkcs12File'], ['cf', 'clientCertFile'], ['kf', 'clientKeyFile'], ['ca', 'caFile']]) $('#' + id, f).value = T[k] || '';
    };
    const upd = (k, v) => { if (v) T[k] = v; else delete T[k]; save(); refresh(); };
    const warn = m => { toast(m, true); };
    $('#bp12', f).onclick = () => pickFile('.p12,.pfx', async file => {
      try { const r = await api('upload', { body: { files: [{ name: file.name, base64: await readB64(file) }] } }); upd('pkcs12File', r.paths[file.name] || Object.values(r.paths)[0]); $('#p12p', f).focus(); } catch (e) { warn('Upload failed: ' + e.message); }
    });
    $('#bcert', f).onclick = () => pickFile('.pem,.crt,.cer,.cert', async file => {
      const t = await readText(file);
      if (!/-----BEGIN CERTIFICATE-----/.test(t)) return warn('No PEM certificate in that file. For DER/binary files, convert to PEM, or use a .p12.');
      delete T.clientCertFile; T.clientCertPem = t;
      if (/PRIVATE KEY-----/.test(t)) { delete T.clientKeyPem; delete T.clientKeyFile; }
      upd('clientCertPem', t);
    });
    $('#bkey', f).onclick = () => pickFile('.pem,.key', async file => {
      const t = await readText(file);
      if (!/-----BEGIN [A-Z ]*PRIVATE KEY-----/.test(t)) return warn('No PEM private key in that file.');
      delete T.clientKeyFile; upd('clientKeyPem', t);
    });
    $('#bca', f).onclick = () => pickFile('.pem,.crt,.cer,.ca-bundle', async file => {
      const buf = await file.arrayBuffer(); let t = new TextDecoder().decode(buf);
      if (!/-----BEGIN CERTIFICATE-----/.test(t)) t = derToPem(buf); // DER .cer
      upd('caPem', ((T.caPem || '').trim() + '\n' + t).trim() + '\n');
    });
    $('#xp12', f).onclick = () => { delete T.pkcs12Password; upd('pkcs12File', ''); $('#p12p', f).value = ''; };
    $('#xcert', f).onclick = () => { delete T.clientCertFile; upd('clientCertPem', ''); };
    $('#xkey', f).onclick = () => { delete T.clientKeyFile; delete T.clientKeyPassword; upd('clientKeyPem', ''); $('#kpw', f).value = ''; };
    $('#xca', f).onclick = () => { delete T.caFile; upd('caPem', ''); };
    f.querySelectorAll('details input, details textarea').forEach(e => e.addEventListener('change', refresh));
    refresh();
    const base = x => x.split(/[\\/]/).pop();
    wireFolds(f, {
      'prof.id': () => T.pkcs12File ? base(T.pkcs12File) : T.clientCertPem ? 'PEM certificate' : T.clientCertFile ? base(T.clientCertFile) : 'None',
      'prof.trust': () => joinOn(T.caPem || T.caFile ? 'system CAs + extra CA' : 'system CAs', T.skipHostnameCheck && 'host name not checked', T.insecureSkipVerify && 'verification off'),
      'prof.net': () => joinOn(!cur.proxy ? 'system proxy' : cur.proxy === 'none' ? 'direct' : cur.proxy, `${cur.timeoutSec || 60} s`),
      'prof.tls': () => joinOn('TLS ' + (T.minVersion || '1.2') + '+', T.serverName && 'SNI ' + T.serverName, T.allowHttp2 && 'HTTP/2'),
    });
    const repaint = () => f.querySelectorAll('.fold').forEach(x => x.dispatchEvent(new Event('change')));
    const r0 = refresh; refresh = () => { r0(); repaint(); };
    // connection test
    const tu = $('#tu', f);
    const f0 = opts.url || ws.lastProbeUrl || ((activeReq && findReq(activeReq)) ? findReq(activeReq).r.endpoint : '') || ((ws.projects.find(p => p.profileId === cur.id) || { requests: [] }).requests[0] || {}).endpoint || '';
    tu.value = f0;
    const run = () => { const u = tu.value.trim(); if (!u) { $('#tres', f).innerHTML = '<div class="muted">Enter the service URL (https://…) and press Test.</div>'; return; } ws.lastProbeUrl = u; probeTls($('#tres', f), cur, u, refresh); };
    $('#tt', f).onclick = run; tu.onkeydown = e => { if (e.key === 'Enter') run(); };
    if (opts.auto && f0) run();
  });
  draw();
}

// Open the connection tester for a request's endpoint, creating/assigning a profile if the project has none.
function diagnoseTls(r) {
  const f = findReq(r.id); if (!f) return;
  const p = f.p; let prof = profileFor(p, f.r);
  if (!prof) {
    prof = { id: uid(), name: (p.name || 'Project') + ' connection', tls: { minVersion: '1.2' }, proxy: '', timeoutSec: 60 };
    ws.profiles.push(prof); if (f.r.profileId === '-') f.r.profileId = prof.id; else p.profileId = prof.id; save(); renderTree(); toast('Created a connection profile and assigned it to ' + (f.r.profileId === prof.id ? 'this request' : 'this project'));
  }
  editProfiles({ id: prof.id, url: r.endpoint, auto: true, onDone: () => renderEditor() });
}

function editEnvs() {
  const draw = () => {
    const envs = visEnvs(), env = envs.find(e => e.id === ws.activeEnv) || envs[0];
    modal(`<h3>Environments &amp; variables</h3><div style="display:flex;gap:8px;margin-bottom:10px"><select id="sel" style="flex:1"></select><input id="nm" style="flex:1" placeholder="name"><button id="new">+ New</button><button id="del" class="danger">Delete</button></div>
      ${ws.workspaces.length > 1 ? '<label class="check" style="margin-bottom:10px"><input type="checkbox" id="shr"> Shared by all workspaces</label>' : ''}<div id="kv"></div><p class="muted">Use <code>\${name}</code> in endpoints, bodies, headers, credentials and file paths. Built-ins: <code>\${=uuid}</code> <code>\${=now}</code> <code>\${=date}</code> <code>\${=epoch}</code></p>
      <div class="row"><button id="close" class="primary">Done</button></div>`, c => {
      c.classList.add('envs');
      const sel = $('#sel', c); sel.innerHTML = envs.map(e => `<option value="${esc(e.id)}" ${e.id === env.id ? 'selected' : ''}>${esc(e.name)}</option>`).join('');
      const shr = $('#shr', c); if (shr) { shr.checked = !env.workspace; shr.onchange = () => { if (shr.checked) delete env.workspace; else env.workspace = curWs(); save(); }; }
      sel.onchange = () => { ws.activeEnv = sel.value; save(); renderEnvSel(); draw(); };
      $('#nm', c).value = env.name; $('#nm', c).oninput = e => { env.name = e.target.value; sel.selectedOptions[0].textContent = env.name; save(); renderEnvSel(); };
      $('#new', c).onclick = () => { const e = { id: uid(), name: 'Env ' + (envs.length + 1), vars: {}, workspace: curWs() }; ws.envs.push(e); ws.activeEnv = e.id; save(); renderEnvSel(); draw(); };
      $('#del', c).disabled = envs.length < 2;
      $('#del', c).onclick = () => {
        ws.activeEnv = envs.find(e => e !== env).id;
        removeItem(() => ws.envs, env, quoted(env.name), () => { renderEnvSel(); if ($('#modalCard').classList.contains('envs') && !$('#modal').classList.contains('hidden')) draw(); }, () => { ws.activeEnv = env.id; });
      };
      $('#close', c).onclick = closeModal;
      const list = Object.entries(env.vars).map(([k, v]) => ({ k, v }));
      const sync = () => { env.vars = {}; list.forEach(r => { if (r.k) env.vars[r.k] = r.v; }); save(); };
      kvTable($('#kv', c), list, sync, 'variable', 'value');
    });
  };
  draw();
}
function renderEnvSel() {
  const envs = visEnvs();
  if (!envs.find(e => e.id === ws.activeEnv) && envs[0]) ws.activeEnv = envs[0].id;
  $('#envSel').innerHTML = envs.map(e => `<option value="${esc(e.id)}" ${e.id === ws.activeEnv ? 'selected' : ''}>${esc(e.name)}</option>`).join('');
  const cur = envs.find(e => e.id === ws.activeEnv) || envs[0];
  $('#cfgEnv').textContent = cur ? cur.name : '';
}

// ---------- workspaces ----------
const wsTabs = {}; // open tabs of the workspaces you switched away from (this page only)
// the project's name for the command line, with its workspace when another workspace has a project of the same name
function cliProject(p) {
  if (ws.projects.filter(x => x.name === p.name).length < 2) return p.name;
  const w = ws.workspaces.find(x => x.id === (p.workspace || 'default'));
  return w ? w.name + '/' + p.name : p.name;
}
// cliArg quotes a name for a command that people paste into a shell. Names come from project files other people made, so
// a shell must not find anything to run in them. In Windows the command may end up in cmd or in PowerShell, which have no
// quoting in common for some characters; the id takes the name's place then.
function cliArg(x, text = x.name, win = /Win/i.test(navigator.platform)) {
  text = String(text);
  const control = /[\p{Cc}\u2028\u2029]/u.test(text);
  if (!control && /^[\p{L}\p{N} _.,:/@+=()-]+$/u.test(text)) return `"${text}"`;
  if (!control && !win) return `'${text.replace(/'/g, `'\\''`)}'`;
  if (!control && !/["\u201c-\u201f$`%]|\\$/.test(text)) return `"${text}"`;
  if (/^\w[\w-]*$/.test(x.id)) return x.id;
  throw new Error(`Rename “${text}” to copy this command: a shell could read parts of the name as code`);
}
function cliEnv() { const e = ws.envs.find(e => e.id === ws.activeEnv); return e && e.name ? ' -env ' + cliArg(e) : ''; }
function copyCommand(make) {
  let cmd; try { cmd = make(); } catch (e) { return toast(e.message, true); }
  navigator.clipboard.writeText(cmd).then(() => toast('Copied: ' + cmd));
}
function tabExists(id) {
  if (id.startsWith('mock:')) { const x = findMock(id); return !!x && inWs(x.p); }
  if (id.startsWith('suite:')) { const f = findSuite(id.slice(6)); return !!f && inWs(f.p); }
  const f = id.startsWith('load:') ? loadTarget(id.slice(5)) : findReq(id); return !!f && inWs(f.p);
}
function renderWsSel() {
  const bar = $('#wsBar'); if (!bar) return;
  const sel = $('#wsSel');
  sel.innerHTML = ws.workspaces.map(w => `<option value="${esc(w.id)}" ${w.id === curWs() ? 'selected' : ''}>${esc(w.name)} (${ws.projects.filter(p => (p.workspace || 'default') === w.id).length})</option>`).join('') + '<option value="+">＋ New workspace…</option>';
}
function switchWs(id) {
  if (id === curWs()) return;
  const cur = ws.workspaces.find(w => w.id === curWs()); if (cur) cur.env = ws.activeEnv;
  wsTabs[curWs()] = { tabs: [...openTabs], active: activeReq };
  ws.activeWorkspace = id;
  const t = wsTabs[id] || { tabs: [], active: null };
  openTabs.splice(0, openTabs.length, ...t.tabs.filter(tabExists));
  activeReq = openTabs.includes(t.active) ? t.active : openTabs[0] || null;
  const next = ws.workspaces.find(w => w.id === id);
  if (next && next.env && visEnvs().find(e => e.id === next.env)) ws.activeEnv = next.env;
  save(); renderEnvSel(); renderTree(); renderTabs(); renderEditor();
}
function newWorkspace() {
  const name = (prompt('Name of the new workspace (a separate set of projects and environments):', '') || '').trim();
  if (!name) { renderWsSel(); return; }
  const w = { id: uid(), name }; ws.workspaces.push(w);
  ws.envs.push({ id: uid(), name: 'Default', vars: {}, workspace: w.id });
  switchWs(w.id);
}
function manageWorkspaces() {
  const draw = () => modal(`<h3>Workspaces</h3><p class="muted" style="margin-top:-6px">Each workspace has its own projects and environments. Connection profiles, settings and history are shared.</p>
    <div id="wsl" class="ws-list"></div>
    <div class="row"><button id="wsn">${icon('plus')} New workspace</button><span style="flex:1"></span><button id="close" class="primary">Done</button></div>`, c => {
    const list = $('#wsl', c);
    for (const w of ws.workspaces) {
      const n = ws.projects.filter(p => (p.workspace || 'default') === w.id).length;
      const row = div('ws-row', `<input value="${esc(w.name)}" aria-label="Workspace name"><span class="muted">${plural(n, 'project')}</span>${w.id === curWs() ? '<span class="badge acc">open</span>' : '<button class="small" data-open>Open</button>'}<button class="small danger" data-del ${ws.workspaces.length < 2 ? 'disabled' : ''}>Delete</button>`);
      $('input', row).oninput = e => { w.name = e.target.value.trim() || w.name; save(); renderWsSel(); };
      const o = $('[data-open]', row); if (o) o.onclick = () => { switchWs(w.id); draw(); };
      $('[data-del]', row).onclick = () => {
        const rest = ws.workspaces.filter(x => x !== w), to = rest.find(x => x.id === 'default') || rest[0];
        if (n && !confirm(`Delete workspace "${w.name}"? Its ${plural(n, 'project')} and environments move to "${to.name}".`)) return;
        if (w.id === curWs()) switchWs(to.id);
        ws.projects.forEach(p => { if ((p.workspace || 'default') === w.id) p.workspace = to.id; });
        ws.envs.forEach(e => { if (e.workspace === w.id) e.workspace = to.id; });
        ws.workspaces = rest; save(); renderEnvSel(); renderTree(); draw();
      };
      list.append(row);
    }
    $('#wsn', c).onclick = () => { closeModal(); newWorkspace(); };
    $('#close', c).onclick = closeModal;
  });
  draw();
}
function moveProject(p) {
  modal(`<h3>Move “${esc(p.name)}”</h3><div class="grid2">${field('To workspace', '<select id="to"></select>')}</div>
    <p class="muted">Its requests, test suites and mock go with it. Environments stay where they are.</p>
    <div class="row"><button id="cancel">Cancel</button><button id="ok" class="primary">Move</button></div>`, c => {
    $('#to', c).innerHTML = ws.workspaces.filter(w => w.id !== (p.workspace || 'default')).map(w => `<option value="${esc(w.id)}">${esc(w.name)}</option>`).join('');
    $('#cancel', c).onclick = closeModal;
    $('#ok', c).onclick = () => {
      p.workspace = $('#to', c).value;
      for (const id of [...openTabs]) if (!tabExists(id)) closeTab(id, true);
      save(); closeModal(); renderTree(); renderTabs(); renderEditor();
      toast(`Moved to ${ws.workspaces.find(w => w.id === p.workspace).name}`);
    };
  });
}
$('#wsSel').onchange = e => { const v = e.target.value; if (v === '+') newWorkspace(); else switchWs(v); };
$('#wsManage').onclick = manageWorkspaces;

// ---------- settings ----------
function editSettings() {
  const s = ws.settings, uaDefault = (document.querySelector('meta[name=soapdeck-ua]') || {}).content || 'SoapDeck';
  s.headers = s.headers || [];
  const pane = (id, title, desc, html) => `<section class="set-pane" data-pane="${id}" hidden><h4>${title}</h4><p class="muted">${desc}</p>${html}</section>`;
  modal(`<h3>Settings</h3><div class="set-wrap">
    <nav class="set-nav" aria-label="Settings sections">
      <button data-go="req">${icon('send')} Requests</button><button data-go="hdr">${icon('braces')} Default headers</button>
      <button data-go="ed">${icon('file')} Editor</button><button data-go="hist">${icon('history')} History</button><button data-go="sec">${icon('lock')} Stored secrets</button>
    </nav>
    <div>
    ${pane('req', 'Requests', 'Used for every send, including test suites and load tests. A connection profile’s timeout wins.', `<div class="grid2">
      ${field('User-Agent', `<div class="row-inline"><input id="sua" placeholder="${esc(uaDefault)}"><button id="suar" class="small" title="Use the default">Use default</button></div>`)}
      ${field('Timeout', '<div class="row-inline"><input id="sto" type="number" min="1" max="3600" style="max-width:110px"><span class="muted">seconds</span></div>')}
      ${field('Redirects', '<label class="check"><input type="checkbox" id="sfr"> Follow HTTP redirects on the same host (3xx)</label>')}</div>`)}
    ${pane('hdr', 'Default headers', 'Sent with every request. A request’s own header with the same name wins, and <code>${vars}</code> work here.', '<div id="shd"></div>')}
    ${pane('ed', 'Editor and response viewer', 'How request bodies and responses are shown.', `<div class="grid2">
      ${field('Code font size', '<select id="sfs" style="max-width:140px">' + [11, 12, 13, 14, 15, 16, 18].map(n => `<option value="${n}">${n} px</option>`).join('') + '</select>')}
      ${field('Indentation', '<select id="sin" style="max-width:140px"><option value="2">2 spaces</option><option value="4">4 spaces</option><option value="tab">Tab</option></select><div class="help">Used by Format XML and the response viewer.</div>')}
      ${field('Responses', '<div class="checks" style="flex-direction:column;gap:6px"><label><input type="checkbox" id="spr"> Pretty-print by default</label><label><input type="checkbox" id="swr"> Wrap long lines</label></div>')}</div>`)}
    ${pane('hist', 'History', 'Sent requests and their responses, kept in the local database.', `<div class="grid2">
      ${field('Record', '<label class="check"><input type="checkbox" id="shi"> Save every sent request and response</label>')}
      ${field('Keep', '<div class="row-inline"><input id="shk" type="number" min="10" max="100000" style="max-width:120px"><span class="muted">newest entries</span></div>')}
      ${field('', '<button id="shc" class="small danger">Clear all history…</button>')}</div>`)}
    ${pane('sec', 'Stored secrets', 'How SoapDeck protects what you type into password fields.', '<p id="ssec" style="margin:0;line-height:1.55">Checking…</p>')}
    </div></div>
    <div class="row"><button id="sreset" style="margin-right:auto">Restore defaults</button><button id="sok" class="primary">Done</button></div>`, c => {
    c.classList.add('settings');
    const go = id => { c.querySelectorAll('.set-pane').forEach(x => x.hidden = x.dataset.pane !== id); c.querySelectorAll('[data-go]').forEach(x => x.classList.toggle('on', x.dataset.go === id)); editSettings.last = id; };
    c.querySelectorAll('[data-go]').forEach(x => x.onclick = () => go(x.dataset.go));
    go(editSettings.last || 'req');
    bind(c, s, { sua: 'userAgent', sto: 'timeoutSec', sfr: 'followRedirects', spr: 'prettyResponse', swr: 'wrapResponse', shi: 'history', shk: 'historyKeep' });
    $('#sfs', c).value = String(s.fontSize || 13); $('#sfs', c).onchange = e => { s.fontSize = +e.target.value; applyUiSettings(); save(); };
    $('#sin', c).value = String(s.indent || 2); $('#sin', c).onchange = e => { s.indent = e.target.value === 'tab' ? 'tab' : +e.target.value; save(); };
    $('#suar', c).onclick = () => { s.userAgent = ''; $('#sua', c).value = ''; save(); };
    kvTable($('#shd', c), s.headers, save, 'Header', 'Value');
    $('#shc', c).onclick = async () => { if (!confirm('Delete ALL stored history?')) return; await api('history', { method: 'DELETE' }); toast('History cleared'); };
    $('#sreset', c).onclick = () => { if (!confirm('Restore all settings to their defaults?')) return; ws.settings = { ...DEF_SETTINGS, headers: [] }; applyUiSettings(); save(); editSettings(); };
    $('#sok', c).onclick = () => { closeModal(); renderEditor(); };
    const showSecrets = r => {
      const el = $('#ssec', c); if (!el) return;
      el.innerHTML = secretsText(r);
      if (r.lost) $('#sforget', el).onclick = async () => {
        if (!confirm(`Forget ${plural(r.lost, 'saved secret')}? This cannot be undone, not even when the key can be read again.`)) return;
        try { showSecrets(await api('secrets', { method: 'DELETE' })); toast('Forgotten'); } catch (e) { toast(e.message, true); }
      };
    };
    api('secrets').then(showSecrets).catch(() => { });
  });
}
const SECRET_STORES = {
  dpapi: 'Windows protects the key for your user account (DPAPI): the database is unreadable to other accounts and on other machines.',
  keychain: 'The key is in your macOS login Keychain.',
  'secret-service': 'The key is in your desktop keyring (Secret Service).',
  file: 'The key is in <code>secret.key</code> next to the database. That protects copies of the database, not against someone who can read your files. Install a keyring (secret-tool) for stronger protection.',
};
function secretsText(r) {
  return `Passwords, tokens, private keys, environment variable values and Authorization headers are stored encrypted. ${SECRET_STORES[r.backend] || esc(r.backend)}` +
    (r.lost ? `<br><br><span class="err">${plural(r.lost, 'saved secret')} cannot be decrypted right now, because the key cannot be read.</span> SoapDeck keeps them. If your keyring is locked, unlock it and restart SoapDeck. If the database came from another computer or account, enter them again. <button id="sforget" class="small">Forget them…</button>` : '');
}

// ---------- history (stored in the local database) ----------
const hFmt = x => { const d = new Date(x.time); return isNaN(d) ? x.time : d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) + ' ' + d.toLocaleTimeString(); };
const hPill = x => x.error ? '<span class="pill r">ERR</span>' : `<span class="pill ${x.status < 300 ? 'g' : x.status < 500 ? 'y' : 'r'}">${x.status}</span>`;
async function showHistory(requestId) {
  const st = { scope: requestId ? 'request' : 'all', q: '', limit: 100 };
  const cur = requestId && findReq(requestId);
  const list = async c => {
    const qs = new URLSearchParams({ limit: st.limit });
    if (st.scope === 'request' && requestId) qs.set('request', requestId);
    if (st.q) qs.set('q', st.q);
    const h = await api('history?' + qs);
    $('#hl', c).innerHTML = h.map(x => `<div class="hrow" data-id="${esc(x.id)}" tabindex="0">
      <span class="muted">${esc(hFmt(x))}</span>${hPill(x)}<span class="muted">${x.error ? '' : x.durationMs + ' ms'}</span>
      <span class="hname">${esc(x.requestName || '(unsaved)')}${x.fault ? ' <span class="badge" style="color:var(--bad)">fault</span>' : ''}</span>
      <span class="muted hep" title="${esc(x.error || x.endpoint)}">${esc(x.error || x.endpoint)}</span></div>`).join('') ||
      `<div class="placeholder" style="min-height:120px">${icon('history')}<div>${st.q ? 'Nothing matches.' : 'No requests sent yet.'}</div></div>`;
    $('#hmore', c).classList.toggle('hidden', h.length < st.limit);
    c.querySelectorAll('.hrow').forEach(r => { r.onclick = () => detail(c, +r.dataset.id); r.onkeydown = e => { if (e.key === 'Enter') r.click(); }; });
  };
  const home = c => {
    c.innerHTML = `<h3>Request history</h3>
      <div class="hbar">${requestId ? `<div class="seg"><button data-s="request" class="${st.scope === 'request' ? 'on' : ''}">This request</button><button data-s="all" class="${st.scope === 'all' ? 'on' : ''}">All requests</button></div>` : ''}
      <input id="hq" type="search" placeholder="Search name, URL, action, error, response text…" value="${esc(st.q)}"></div>
      <div id="hl" class="hlist"></div><div style="text-align:center;margin-top:8px"><button id="hmore" class="small hidden">Show more</button></div>
      <p class="muted" style="font-size:var(--fs-xs)">Stored on this computer in the SoapDeck database. Authorization and cookie headers are never saved.</p>
      <div class="row"><button id="clr" class="danger">Clear ${requestId && st.scope === 'request' ? 'this request’s history' : 'all history'}</button><button id="cl" class="primary">Close</button></div>`;
    $('#cl', c).onclick = closeModal;
    $('#clr', c).onclick = async () => {
      const one = requestId && st.scope === 'request';
      if (!confirm(one ? 'Delete the stored history of this request?' : 'Delete ALL stored history?')) return;
      await api('history' + (one ? '?request=' + encodeURIComponent(requestId) : ''), { method: 'DELETE' }); list(c);
    };
    c.querySelectorAll('.seg button').forEach(b => b.onclick = () => { st.scope = b.dataset.s; st.limit = 100; home(c); });
    let tm = 0; $('#hq', c).oninput = e => { st.q = e.target.value.trim(); clearTimeout(tm); tm = setTimeout(() => { st.limit = 100; list(c); }, 200); };
    $('#hmore', c).onclick = () => { st.limit += 100; list(c); };
    list(c).catch(e => toast(e.message, true));
  };
  const detail = async (c, id) => {
    let e; try { e = await api('history?id=' + id); } catch (er) { toast(er.message, true); return; }
    const f = ws.projects.flatMap(p => p.requests.map(r => ({ p, r }))).find(x => x.r.id === e.requestId);
    const proj = f ? f.p : ws.projects.find(p => p.id === e.projectId);
    c.innerHTML = `<h3>${esc(e.requestName || 'Request')} <span class="muted" style="font-weight:400">· ${esc(hFmt(e))}</span></h3>
      <div class="hsum">${hPill(e)} <span>${e.error ? '' : e.durationMs + ' ms'}</span> ${e.fault ? '<span class="pill r">SOAP Fault</span>' : ''}<code>${esc(e.endpoint)}</code>${e.action ? `<span class="muted">action: ${esc(e.action)}</span>` : ''}</div>
      ${e.error ? `<pre class="xml err">${esc(e.error)}</pre>` : ''}
      <div class="hcols"><div><div class="section">Request</div><div id="hq1"></div></div><div><div class="section">Response${e.truncated ? ' (truncated)' : ''}</div><div id="hr1"></div></div></div>
      <div class="row"><button id="hb" style="margin-right:auto">${icon('chevron')} Back</button>
        <button id="hdel" class="danger">${icon('trash')} Delete</button>
        ${f ? `<button id="hresp">View response</button>${e.locked ? '' : `<button id="hrest">Restore into “${esc(f.r.name)}”</button>`}` : ''}
        ${proj && !e.locked ? '<button id="hnew" class="primary">Save as new request</button>' : ''}</div>`;
    $('#hb', c).firstElementChild.style.transform = 'rotate(180deg)';
    $('#hq1', c).append(e.locked ? div('muted', 'This request cannot be decrypted right now. See Settings, Stored secrets.') : codeView(e.reqBody || '', { compact: true }));
    $('#hr1', c).append(e.respBody ? codeView(e.respBody, { compact: true }) : div('muted', e.error ? 'No response.' : 'No body.'));
    $('#hb', c).onclick = () => home(c);
    $('#hdel', c).onclick = async () => { await api('history?id=' + id, { method: 'DELETE' }); home(c); };
    if (f) {
      $('#hresp', c).onclick = () => {
        results[f.r.id] = { response: { status: e.status, statusText: e.error ? 'Error' : String(e.status), headers: e.respHeaders || {}, body: e.respBody || '', durationMs: e.durationMs, size: (e.respBody || '').length, fault: e.fault ? e.faultInfo || { code: 'SOAP Fault', reason: 'its details are not in the stored response' } : undefined, sentUrl: e.endpoint, sentHeaders: e.reqHeaders || {}, sentBody: e.reqBody || '' }, assertions: [] };
        if (e.error) results[f.r.id] = { error: e.error };
        ui[f.r.id] = Object.assign(ui[f.r.id] || { req: 'body' }, { res: 'body' });
        closeModal(); openReq(f.r.id); toast('Showing the stored response from ' + hFmt(e));
      };
      if (!e.locked) $('#hrest', c).onclick = () => {
        Object.assign(f.r, { body: e.restoreBody, endpoint: e.restoreEndpoint, action: e.action || '', soapVersion: e.soapVersion || f.r.soapVersion });
        save(); closeModal(); openReq(f.r.id); renderEditor(); toast('Request restored from ' + hFmt(e));
      };
    }
    if (proj && !e.locked) $('#hnew', c).onclick = () => {
      const base = f ? JSON.parse(JSON.stringify(f.r)) : { headers: [], auth: { type: 'none' }, security: { usernameToken: false, passwordType: 'text', nonce: false, created: false, timestamp: false, mustUnderstand: false, addressing: false }, assertions: [{ type: 'status', value: '200' }, { type: 'noFault', value: '' }] };
      const r = Object.assign(base, { id: uid(), name: (e.requestName || 'Request') + ' (history)', body: e.restoreBody, endpoint: e.restoreEndpoint, action: e.action || '', soapVersion: e.soapVersion || base.soapVersion || '1.1' });
      proj.requests.push(r); collapsed[proj.id] = false; save(); closeModal(); openReq(r.id); toast('Saved as a new request');
    };
  };
  modal('', c => { c.classList.add('wide'); home(c); });
}

// ---------- boot ----------
$('#btnAdd').onclick = () => editProject();
$('#btnRaw').onclick = () => newRawRequest();
$('#btnProfiles').onclick = () => { closeCfg(); editProfiles(); };
$('#btnEnv').onclick = () => { closeCfg(); editEnvs(); };
$('#btnSettings').onclick = () => { closeCfg(); editSettings(); };
// ---- configuration menu ----
const cfgMenu = $('#cfgMenu'), cfgBtn = $('#btnCfg');
function closeCfg() { cfgMenu.classList.add('hidden'); cfgBtn.setAttribute('aria-expanded', 'false'); }
cfgBtn.onclick = e => { e.stopPropagation(); const open = cfgMenu.classList.contains('hidden'); cfgMenu.classList.toggle('hidden', !open); cfgBtn.setAttribute('aria-expanded', String(open)); };
document.addEventListener('mousedown', e => { if (!cfgMenu.classList.contains('hidden') && !e.target.closest('.menu')) closeCfg(); });
document.addEventListener('keydown', e => { if (e.key === 'Escape') closeCfg(); });
$('#btnHistory').onclick = () => showHistory();
$('#envSel').onchange = e => { ws.activeEnv = e.target.value; save(); renderEnvSel(); };
document.addEventListener('keydown', e => {
  if (e.key === 'Escape' && activeReq && inflight[activeReq] && $('#modal').classList.contains('hidden')) { inflight[activeReq].ctl.abort(); return; }
  if (e.key === 'Escape') closeModal();
  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && activeReq && $('#modal').classList.contains('hidden')) { const f = findReq(activeReq); if (f) send(f.p, f.r); }
});

// unlock gets the token for the API with the key in the page's address, which only the browser that SoapDeck opened and the
// link that it printed have. The browser keeps the token, so that a reload or a second tab works too.
async function unlock() {
  const key = new URLSearchParams(location.hash.slice(1)).get('key');
  if (key) {
    history.replaceState(null, '', location.pathname);
    const r = await fetch('/api/open', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ key }) });
    if (r.ok) { TOKEN = (await r.json()).token; localStorage.setItem('soapdeck-token', TOKEN); return true; }
  }
  TOKEN = localStorage.getItem('soapdeck-token') || '';
  if (!TOKEN) showLocked();
  return !!TOKEN;
}
addEventListener('hashchange', () => { if (/[#&]key=/.test(location.hash)) location.reload(); }); // the link, opened in a tab that is locked
let locked = false;
function showLocked() {
  if (locked) return;
  locked = true; localStorage.removeItem('soapdeck-token');
  $('header').inert = $('main').inert = true;
  modal(`<h3>SoapDeck is locked here</h3><p>Other people who use this computer can open this address too, so SoapDeck shows your projects only in the window it opened itself, or with the link it printed when it started.</p>
    <p class="muted">For a link you can open in any browser, start SoapDeck with <code>soapdeck -ui browser</code> and copy the address that ends in <code>#key=…</code>.</p>`);
  $('#modal').canClose = () => false;
}

async function boot() {
  $('header').inert = $('main').inert = true;
  try {
    if (!TOKEN && !await unlock()) return;
    ws = Object.assign(ws, await fetchWs());
    pickActive();
  } catch (e) { return locked ? undefined : loadFailed(e); }
  loaded = true; $('header').inert = $('main').inert = false;
  applyUiSettings(); renderEnvSel(); renderTree(); renderTabs(); renderEditor();
  for (const p of ws.projects) loadModel(p);
  refreshLinkStatus();
  api('secrets').then(r => { if (r.lost) toast(`${plural(r.lost, 'saved secret')} cannot be decrypted right now and will be sent empty. SoapDeck keeps them; see Settings, Stored secrets.`, true); }).catch(() => { });
}
function loadFailed(e) {
  modal(`<h3>Your workspace could not be loaded</h3><p>${esc(e.message)}</p>
    <p class="muted">Your projects are still stored as they were. Nothing can be changed or saved until they are loaded.</p>
    <div class="row"><button id="again" class="primary">Try again</button></div>`, c => {
    const again = $('#again', c); again.focus();
    again.onclick = () => { $('#modal').canClose = null; closeModal(); c.replaceChildren(); boot(); };
  });
  $('#modal').canClose = () => false;
}
const opened = boot();

// Tell the server this page is open; the desktop shell exits when its last page goes away.
{
  const page = uid() + uid();
  const hello = () => TOKEN && !locked && api('hello?id=' + page, { onResponse: r => { if (r.ok) followWs(r.headers.get('X-SoapDeck-Rev')); } }).catch(() => { });
  opened.then(hello); setInterval(hello, 15000);
  addEventListener('focus', hello); document.addEventListener('visibilitychange', () => { if (!document.hidden) hello(); });
  const bye = () => TOKEN && navigator.sendBeacon('/api/bye?id=' + page + '&token=' + encodeURIComponent(TOKEN));
  addEventListener('beforeunload', keepOpen); addEventListener('pagehide', e => { flushPending(); bye(); });
}
