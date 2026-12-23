'use strict';

function transportOptions(body,r) {
  const t=r.transport ||= {};
  const section=div('grid2');
  section.innerHTML=field('Request encoding','<select id="encoding"><option value="">UTF-8</option><option value="utf-16">UTF-16</option><option value="iso-8859-1">ISO-8859-1</option><option value="windows-1252">Windows-1252</option></select>') +
    field('Timeout (seconds)','<input id="timeout" type="number" min="0" placeholder="Use profile default">') +
    field('Redirects','<select id="redirect"><option value="">Use settings</option><option value="true">Follow</option><option value="false">Stop</option></select>') +
    field('SOAP action','<label class="check"><input type="checkbox" id="omit">Omit HTTP SOAPAction / action parameter</label>') +
    field('Variables','<label class="check"><input type="checkbox" id="escape">Escape variable values as XML text in the body</label>') +
    field('Validation','<label class="check"><input type="checkbox" id="preflight">Validate before sending</label>');
  body.append(section);bind(section,t,{encoding:'encoding',timeout:'timeoutSec',omit:'skipAction',escape:'escapeXml'});
  bind(section,r,{preflight:'validateBeforeSend'});
  const redirect=$('#redirect',section);redirect.value=t.followRedirects??'';
  redirect.onchange=()=>{if(redirect.value==='')delete t.followRedirects;else t.followRedirects=redirect.value==='true';save();};
}

async function validateDraft(p,r){
  try{
    const result=await api('validate',{body:{request:buildRequest(p,r),vars:envVars(),source:p.source,sourceReview:!!p.sourceReview,opKey:r.opKey}});
    toast(result.schema?'Request matches the WSDL schema':'SOAP envelope valid · no WSDL operation attached');
  }catch(e){modal(`<h3>Request validation</h3><pre class="xml">${esc(e.message)}</pre><div class="row"><button class="primary">Back to request</button></div>`,c=>$('button',c).onclick=closeModal);}
}

function insertionEditor(ed,step){
  const box=div('');ed.prepend(box);
  function draw(){
    box.innerHTML='<div class="section">Replace XML elements before sending</div>';
    (step.insert||[]).forEach((ins,i)=>{
      const row=div('asrt');row.innerHTML='<input id="variable" placeholder="XML variable"><input id="path" placeholder="Target XPath, e.g. //*:Customer"><button class="ghost small" title="Remove replacement">✕</button>';
      bind(row,ins,{variable:'var',path:'path'});$('button',row).onclick=()=>{step.insert.splice(i,1);save();draw();};box.append(row);
    });
    const add=document.createElement('button');add.className='ghost small';add.textContent='+ XML replacement';
    add.onclick=()=>{(step.insert||=[]).push({var:'',path:''});save();draw();};box.append(add);
  }
  draw();
}

function wsdlTools(p){
  const model=models[p.id], remote=p.remoteSource || p.source;
  const items=[];
  for(const service of model?.services||[]) for(const port of service.ports||[]) for(const op of port.operations||[]) items.push({service,port,op});
  const canCache=!p.sourceReview && /^https?:\/\//i.test(String(remote).replace(/\$\{([^}]+)\}/g,(m,k)=>envVars()[k]??m));
  modal(`<h3>WSDL tools · ${esc(p.name)}</h3>
    <div class="cg-tools"><button id="html" ${model?'':'disabled'}>Save HTML reference</button>
    ${model?.profileChecks?.length?'<button id="profile">WS-I compliance report</button>':''}
    ${canCache?`<button id="snapshot">${p.remoteSource?'Refresh offline copy':'Use offline copy'}</button>`:''}
    ${p.remoteSource?'<button id="online">Use live WSDL</button>':''}</div>
    <p class="muted">${p.remoteSource?'Using a local copy of the definition and its imports. Requests still use the configured endpoints.':canCache?'An offline copy saves the WSDL and its imports in the data folder.':'Using a local or pasted definition.'}</p>
    <h4>Generate a test suite</h4><input id="suiteName" aria-label="Suite name" value="${esc(p.name)} smoke tests">
    <p>Each selected operation gets a new sample request and test case. Review sample values and endpoints before running.</p>
    <label class="check"><input type="checkbox" id="all" checked>All operations (${items.length})</label>
    <div class="wsdl-choices">${items.map(({service,port,op},i)=>`<label class="check"><input type="checkbox" value="${i}" checked>${esc(service.name)} / ${esc(port.name)} / <strong>${esc(op.name)}</strong></label>`).join('')}</div>
    <div class="row"><button id="close">Close</button><button id="generate" class="primary" ${items.length?'':'disabled'}>Generate suite</button></div>`,c=>{
    $('#close',c).onclick=closeModal;
    $('#html',c).onclick=()=>saveReference(p,model,items);
    if($('#profile',c))$('#profile',c).onclick=()=>profileReport(p,model.profileChecks);
    const useSource=async source=>{p.source=source;save();closeModal();await loadModel(p,true);renderEditor();};
    if($('#online',c))$('#online',c).onclick=()=>{delete p.remoteSource;useSource(remote);};
    const snapshot=$('#snapshot',c);
    if(snapshot)snapshot.onclick=async()=>{
      snapshot.disabled=true;snapshot.textContent='Saving definition…';
      try{
        const prof=profileOf(p);
        const result=await api('wsdl/cache',{body:{source:remote,vars:envVars(),tls:prof?.tls,proxy:prof?.proxy}});
        if(!snapshot.isConnected)return;
        p.remoteSource=remote;await useSource(result.source);toast('Offline copy saved');
      }catch(e){toast(e.message,true);snapshot.disabled=false;snapshot.textContent='Retry offline copy';}
    };
    const inputs=[...c.querySelectorAll('.wsdl-choices input')],all=$('#all',c),generate=$('#generate',c);
    const update=()=>{const n=inputs.filter(x=>x.checked).length;all.checked=n===inputs.length;all.indeterminate=n>0 && n<inputs.length;generate.disabled=!n;};
    all.onchange=()=>{inputs.forEach(x=>x.checked=all.checked);update();};inputs.forEach(x=>x.onchange=update);
    generate.onclick=()=>{
      const su={id:uid(),name:$('#suiteName',c).value.trim(),vars:[],cases:[]};
      if(!su.name)return toast('Enter a suite name',true);
      for(const check of inputs.filter(x=>x.checked)){
        const {service,port,op}=items[+check.value];
        const name=`${service.name}/${port.name}/${op.name}`;
        const r=mkRequest(p,service,port,op,name);
        if(op.oneWay)r.assertions[0].value='200,202,204';
        else if(model.wsdlVersion==='1.1' && op.use!=='encoded')r.assertions.push({type:'schema',value:''});
        p.requests.push(r);su.cases.push({id:uid(),name,steps:[{id:uid(),type:'request',requestId:r.id,extract:[],assertions:[]}]});
      }
      (p.suites||=[]).push(su);save();closeModal();openSuite(su.id);
    };
  });
}

function saveReference(p,model,items){
  const name=esc(p.name);
  const html=`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>${name} · SOAP reference</title>
  <style>body{max-width:60rem;margin:auto;padding:2rem;font:16px/1.6 system-ui;color:#17233a;overflow-wrap:anywhere}pre{padding:1rem;background:#f2f5f9;white-space:pre-wrap}a{color:#14599f}section{border-top:1px solid #ccd3de;margin-top:2rem}h2,h3{break-after:avoid}</style>
  <h1>${name}</h1><p>WSDL ${esc(model.wsdlVersion)} · ${esc(model.targetNamespace)}</p>
  <nav><ul>${items.map(({service,port,op},i)=>`<li><a href="#op${i}">${esc(service.name)} / ${esc(port.name)} / ${esc(op.name)}</a></li>`).join('')}</ul></nav>
  ${items.map(({service,port,op},i)=>`<section id="op${i}"><h2>${esc(op.name)}</h2><p>${esc(service.name)} / ${esc(port.name)} · SOAP ${esc(port.soapVersion)} · ${esc(op.style)} / ${esc(op.use)}</p>
  <p>${esc(op.documentation)}</p><p>Endpoint: <code>${esc(port.address)}</code><br>Action: <code>${esc(op.action)}</code></p>
  <h3>Example request</h3><pre>${esc(op.request)}</pre>${op.oneWay?'<p>One-way operation</p>':`<h3>Example response</h3><pre>${esc(op.response)}</pre>`}
  ${op.faults?.length?`<p>Faults: ${esc(op.faults.join(', '))}</p>`:''}</section>`).join('')}</html>`;
  download('service-reference.html',html,'text/html;charset=utf-8');
}

function profileReport(p, checks) {
  const failures = checks.filter(c => !c.pass);
  modal(`<h3>WS-I compliance report · ${esc(p.name)}</h3>
    <p>Basic Profile 1.1 · ${checks.length} static checks · ${failures.length} failed</p>
    <p class="muted">Selected WSDL 1.1 and SOAP 1.1 binding rules. This report does not inspect network traffic or certify compliance.</p>
    <label class="check"><input type="checkbox" id="failed">Show failures only</label><div id="rules"></div>
    <div class="row"><button id="close">Close</button><button id="report" class="primary">Save JSON</button></div>`, c => {
    const filter = $('#failed',c);filter.checked=!!failures.length;
    const draw=()=>{ $('#rules',c).innerHTML=(filter.checked ? failures : checks).map(x=>
      `<p><strong class="${x.pass?'ok':'err'}">${x.pass?'Pass':'Fail'} · ${esc(x.rule)}</strong> ${esc(x.detail)}<br><span class="muted">${esc(x.scope)}</span></p>`).join('') || '<p>No failures.</p>'; };
    filter.onchange=draw;draw();
    $('#close',c).onclick=closeModal;$('#report',c).onclick=()=>download('wsi-report.json',JSON.stringify({project:p.name,profile:'WS-I Basic Profile 1.1 (selected static rules)',checks},null,2));
  });
}

$('#btnMonitor').onclick = () => { closeCfg(); monitorDialog(); };
async function monitorDialog(opts) {
  try {
    const m = await api('monitor',opts);
    $('#monState').textContent = m.url ? `Recording ${m.target || ''}`.trim() : 'Record another client’s SOAP calls through a local port';
    modal(`<h3>HTTP monitor</h3>
      <p class="muted" style="margin-top:-6px">Point another SOAP client at a local address. SoapDeck forwards each POST to the service and records both sides in History, even when request history is off.</p>
      <div class="grid2">
        ${field('Service endpoint', `<input id="upstream" placeholder="https://example.com/catalog" value="${esc(m.target)}" ${m.url ? 'readonly' : ''}>`)}
        ${m.url ? field('Client endpoint', `<div class="row-inline"><input readonly aria-label="Recording URL" value="${esc(m.url)}"><button id="copyURL">${icon('copy')} Copy</button></div><div class="help">Use this as the endpoint in your client on this computer.</div>`) +
          field('Recorded', `<div class="row-inline"><b style="font-variant-numeric:tabular-nums">${m.count}</b><span class="muted">${m.count === 1 ? 'exchange' : 'exchanges'}</span><button id="refresh" class="small">${icon('refresh')} Refresh</button></div>`) : ''}
      </div>
      ${m.error ? `<p class="err">${esc(m.error)}</p>` : ''}
      <p class="muted">Recording keeps running when you close this dialog, until you stop it or quit SoapDeck.</p>
      <div class="row"><button id="history" style="margin-right:auto">${icon('history')} Open history</button><button id="close">Close</button><button class="${m.url?'danger':'primary'}" id="toggle">${m.url?'Stop recording':'Start recording'}</button></div>`, c => {
      $('#close',c).onclick=closeModal; $('#history',c).onclick=()=>showHistory();
      $('#toggle',c).onclick=()=>monitorDialog(m.url ? {method:'DELETE'} : {body:{target:$('#upstream',c).value.trim()}});
      if (m.url) {
        $('#copyURL',c).onclick=()=>navigator.clipboard.writeText(m.url).then(()=>toast('Recording URL copied'));
        $('#refresh',c).onclick=()=>monitorDialog();
      }
    });
  } catch(e) { toast(e.message,true); }
}
