'use strict';

const rubyExample = `require 'net/http'

uri = URI({{ rubyQuote .Endpoint }})
request = Net::HTTP::Post.new(uri)
{{ range .Headers -}}
request[{{ rubyQuote .Name }}] = {{ rubyQuote .Value }}
{{ end -}}
request.body = {{ rubyQuote .Body }}

response = Net::HTTP.start(uri.hostname, uri.port,
  use_ssl: uri.scheme == 'https', read_timeout: {{ .Timeout }}) do |http|
  http.request(request)
end
puts response.body`;

function templateHighlight(text) {
  return esc(text).replace(/{{[\s\S]*?}}/g, m => `<span class="t-tag">${m}</span>`);
}

function openCode(p, r) {
  const [service, port, operation] = (r.opKey || '').split('/');
  const base = { request: buildRequest(p, r), vars: envVars(), service, port, operation, wsdl: p.source || '' };
  let selected = 'python-requests', variables = '', templates = [], languages = [];
  let inlineSecrets = false, withSecurity = false;
  const route = 'codegen/templates';
  const fail = e => toast(e.message, true);
  const variableField = `<details class="cg-vars"><summary>Template variables</summary>
    <p class="muted">One name=value per line. These values are available only in this dialog.</p>
    <textarea aria-label="Template variables" placeholder="package=example.client" spellcheck="false"></textarea></details>`;

  function view(html) {
    modal(html);
    const card = $('#modalCard');
    card.classList.add('cg');
    return s => $(s, card);
  }

  // Both screens preview the current request. Ignore stale responses after edits or navigation.
  function preview(q, draft) {
    const pre = q('.cg-output'), note = q('.cg-note'), vars = q('.cg-vars textarea');
    const copy = q('.cg-copy'), save = q('.cg-file');
    let timer, revision = 0;
    vars.value = variables;
    vars.oninput = () => { variables = vars.value; refresh(250); };
    function refresh(delay = 0) {
      clearTimeout(timer);
      const current = ++revision;
      if (copy) copy.disabled = save.disabled = true;
      note.textContent = '';
      pre.textContent = 'Generating…';
      timer = setTimeout(async () => {
        if (!pre.isConnected) return;
        try {
          const inputs = Object.create(null);
          for (const line of variables.split('\n')) {
            if (!line.trim()) continue;
            const i = line.indexOf('='), key = line.slice(0, i).trim();
            if (i < 1 || !key) throw new Error('Use name=value for each template variable.');
            inputs[key] = line.slice(i + 1);
          }
          const body = { ...base, variables: inputs, lang: selected, inlineSecrets, withSecurity };
          if (draft) body.draft = draft();
          const result = await api(draft ? 'codegen/preview' : 'codegen', { body });
          if (current !== revision || !pre.isConnected) return;
          pre.textContent = result.code;
          note.textContent = result.notes.join('\n');
          if (copy) copy.disabled = save.disabled = false;
        } catch (e) {
          if (current === revision) { pre.textContent = ''; note.textContent = e.message; }
        }
      }, delay);
    }
    refresh();
    return refresh;
  }

  async function show() {
    const q = view(`<h3>Generate code</h3>
      <div class="cg-tools"><label class="inline">Language <select id="cg-lang"></select></label>
      <label class="check"><input type="checkbox" id="cg-security">Include WS-Security</label>
      <label class="check"><input type="checkbox" id="cg-inline">Inline secrets</label></div>
      <p class="muted">Check the envelope and resolved variables for sensitive values before sharing.</p>
      ${variableField}<pre class="xml cg-output" tabindex="0"></pre><div class="warn cg-note" role="status"></div>
      <div class="row"><button id="cg-manage">Manage templates</button><button id="cg-close">Close</button>
      <button class="cg-file" disabled>Save as…</button><button class="primary cg-copy" disabled>${icon('copy')} Copy</button></div>`);
    const picker = q('#cg-lang');
    q('#cg-close').onclick = closeModal;
    try { [languages, templates] = await Promise.all([api('codegen/languages'), api(route)]); }
    catch (e) { return fail(e); }
    if (!picker.isConnected) return;
    for (const custom of [false, true]) {
      const group = document.createElement('optgroup');
      group.label = custom ? 'Custom' : 'Built-in';
      for (const l of languages) if (l.id.startsWith('custom-') === custom) group.append(new Option(l.label, l.id));
      if (group.children.length) picker.append(group);
    }
    if (!languages.some(l => l.id === selected)) selected = 'python-requests';
    picker.value = selected;
    q('#cg-inline').checked = inlineSecrets;
    q('#cg-security').checked = withSecurity;
    const refresh = preview(q);
    function choose() {
      selected = picker.value;
      const t = templates.find(x => x.id === selected);
      q('.cg-vars').hidden = !t;
      picker.title = t?.description || '';
    }
    choose();
    picker.onchange = () => { choose(); refresh(); };
    q('#cg-inline').onchange = e => { inlineSecrets = e.target.checked; refresh(); };
    q('#cg-security').onchange = e => { withSecurity = e.target.checked; refresh(); };
    q('.cg-copy').onclick = () => navigator.clipboard.writeText(q('.cg-output').textContent).then(() => toast('Code copied'), fail);
    q('.cg-file').onclick = () => {
      const ext = templates.find(x => x.id === selected)?.extension || ({curl:'sh', powershell:'ps1', 'python-requests':'py', 'python-zeep':'py', node:'js', csharp:'cs'})[selected] || selected;
      download('request.' + ext, q('.cg-output').textContent, 'text/plain');
    };
    q('#cg-manage').onclick = () => edit(templates.find(x => x.id === selected) || templates[0]);
  }

  function edit(t = { name:'Ruby · Net::HTTP', syntax:'ruby', extension:'rb', template:rubyExample, enabled:true }) {
    const q = view(`<h3>Code templates</h3>
      <div class="cg-tools"><select aria-label="Saved templates" id="cg-list"><option value="">New template</option></select>
        <button id="cg-new">New</button><button id="cg-duplicate">Duplicate</button><button id="cg-import">Import</button><button id="cg-export">Export</button></div>
      <p class="muted">Shared across workspaces. Only import templates you trust. Export includes template source, not the preview.</p>
      <div class="cg-tools"><label>Name<input id="cg-name"></label><label>Syntax<input id="cg-syntax"></label>
        <label>Extension<input id="cg-ext"></label><label class="check"><input type="checkbox" id="cg-enabled">Enabled</label></div>
      <input id="cg-desc" aria-label="Description" placeholder="Optional description">
      <div class="cg-panes"><div>Template<div class="body flush cg-source"></div></div>
      <div>Live preview<pre class="xml cg-output" tabindex="0"></pre></div></div>
      <div class="warn cg-note" role="status"></div>${variableField}
      <details><summary>Variables and functions</summary><p>Use Go text/template syntax. Example: <code>{{ .Operation | upper }}</code></p>
      <p>Endpoint, Method, Action, SOAPVersion, Body, Timeout, Proxy, Service, Port, Operation, WSDL, Variables</p>
      <p><code>{{ range .Headers }}{{ .Name }}: {{ .Value }}{{ end }}</code><br>
      <code>{{ if eq .Auth.Type "basic" }}{{ .Auth.Username }}{{ end }}</code></p>
      <p>Auth: Type, Username, Domain, Password, Token<br>TLS: CertFile, KeyFile, CAFile, P12File, Insecure, KeyPassword, P12Password</p>
      <p>Helpers: json, quote, rubyQuote, base64, urlencode, xmlEscape, upper, lower, indent 2, replace "old" "new"</p></details>
      <div class="row"><button class="danger" id="cg-delete">Delete</button><button id="cg-back">Back</button><button class="primary" id="cg-save">Save template</button></div>`);
    const list = q('#cg-list');
    templates.forEach(x => list.append(new Option(x.name + (x.enabled ? '' : ' (disabled)'), x.id)));
    list.value = t.id || '';
    q('#cg-name').value = t.name;
    q('#cg-syntax').value = t.syntax || '';
    q('#cg-ext').value = t.extension;
    q('#cg-desc').value = t.description || '';
    q('#cg-enabled').checked = t.enabled !== false;
    const editor = xmlEditor(q('.cg-source'), t.template, () => refresh(250), templateHighlight);
    editor.ta.setAttribute('aria-label', 'Template source');
    function draft() {
      return { id:t.id, name:q('#cg-name').value.trim(), description:q('#cg-desc').value, syntax:q('#cg-syntax').value.trim(),
        extension:q('#cg-ext').value.trim(), enabled:q('#cg-enabled').checked, template:editor.ta.value };
    }
    const refresh = preview(q, draft);
    const initial = JSON.stringify(draft());
    const discard = () => initial === JSON.stringify(draft()) || confirm('Discard unsaved template changes?');
    $('#modal').canClose = discard;
    list.onchange = () => { if (discard()) edit(templates.find(x => x.id === list.value)); else list.value = t.id || ''; };
    q('#cg-back').onclick = () => { if (discard()) show(); };
    q('#cg-new').onclick = () => { if (discard()) edit({name:'', template:'{{ .Body }}', extension:'txt', syntax:'text'}); };
    q('#cg-duplicate').onclick = () => edit({...draft(), id:undefined, name:draft().name + ' copy'});
    q('#cg-export').onclick = () => download('soapdeck-template.json', JSON.stringify({...draft(), id:undefined}, null, 2));
    q('#cg-import').onclick = () => {
      const f = document.createElement('input'); f.type = 'file'; f.accept = '.json';
      f.onchange = async () => {
        try {
          const data = JSON.parse(await f.files[0].text());
          if (typeof data?.template !== 'string' || typeof data.name !== 'string' || typeof data.extension !== 'string') throw new Error('Choose a SoapDeck template JSON file.');
          if (list.isConnected && discard()) edit({...data, id:undefined});
        } catch (e) { fail(e); }
      };
      f.click();
    };
    q('#cg-delete').disabled = !t.id;
    q('#cg-delete').onclick = async () => {
      if (!confirm(`Delete “${t.name}” from all workspaces?`)) return;
      try { await api(route + '?id=' + encodeURIComponent(t.id), {method:'DELETE'}); show(); } catch (e) { fail(e); }
    };
    q('#cg-save').onclick = async e => {
      e.target.disabled = true;
      try {
        const saved = await api(route, {body:draft()});
        if (saved.enabled) selected = saved.id;
        toast('Template saved'); show();
      } catch (err) { e.target.disabled = false; fail(err); }
    };
  }
  show();
}
