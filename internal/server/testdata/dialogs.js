'use strict';
// The steps of TestE2EDialogs, see ui.js.
(() => {
  const { sleep, q, qa, until, assert, click, type, treeNode, step, run } = UI;
  const stored = () => fetch('/api/workspace', { headers: { 'X-SoapDeck-Token': TOKEN } }).then(r => r.json());
  const p = () => ws.projects.find(x => x.id === 'p');
  const text = () => JSON.stringify(p());
  const btn = (t, root = q('#modalCard')) => qa('button', root).find(b => b.textContent.trim() === t);
  const undo = () => click(q('#toast button'));
  const action = (node, title) => click(qa('button', node).find(b => (b.title || b.getAttribute('aria-label') || '').startsWith(title)));

  step('Cancel in Edit project changes nothing', async () => {
    await until(() => treeNode('Calc') && models.p, 'the project');
    const before = text();
    editProject(p()); type(q('#s'), ''); type(q('#n'), 'Other name'); click(q('#ok'));
    assert(!q('#modal').classList.contains('hidden') && /Enter a WSDL/.test(q('#toast').textContent), 'an empty address was taken');
    click(q('#cancel')); assert(text() === before, 'changed: ' + text());
    // over the connection profiles and back
    editProject(p()); type(q('#n'), 'Typed'); type(q('#s'), 'http://typed/'); click(q('#mp')); await until(() => q('#close'), 'the profiles'); click(q('#close'));
    assert(q('#n').value === 'Typed' && q('#s').value === 'http://typed/' && q('#pr').value === '', 'what was typed is gone, or a profile was chosen: ' + q('#pr').value);
    click(q('#cancel')); assert(text() === before, 'changed: ' + text());
    editProject(p()); type(q('#n'), 'Calc 2'); click(q('#ok')); assert(p().name === 'Calc 2' && p().source === JSON.parse(before).source, text());
    await until(() => models.p, 'the WSDL');
  });

  step('looking at the connection profiles assigns none', async () => {
    click(treeNode('First')); const cs = await until(() => q('#conn'), 'the editor');
    type(cs, '__new'); await until(() => btn('Done'), 'the dialog'); click(btn('Done'));
    assert(!p().profileId && !p().requests[0].profileId, 'assigned ' + p().profileId);
    type(q('#conn'), '__new'); type(q('#modalCard #sel'), 'c2'); click(btn('Done'));
    assert(p().profileId === 'c2', 'the chosen one is not assigned'); p().profileId = ''; save();
  });

  step('what is deleted can be put back', async () => {
    const before = text(), names = () => p().requests.map(r => r.name).join();
    deleteReq(p(), p().requests[0]);
    assert(names() === 'Second,Third' && !treeNode('First') && /Deleted “First”, which 1 test step used/.test(q('#toast').textContent), names() + q('#toast').textContent);
    undo(); assert(text() === before && treeNode('First'), text());
    deleteSuite(p(), p().suites[0]); assert(!p().suites.length, 'the suite is there'); undo(); assert(text() === before, text());
    openSuite('s'); await until(() => q('#srun'), 'the suite');
    const node = t => qa('#editor .node').find(n => n.textContent.includes(t));
    action(node('Case B'), 'Delete case'); assert(p().suites[0].cases.length === 1, 'the case is there'); undo(); assert(text() === before, text());
    // the project was reloaded from its folder in the meantime: other objects, same ids
    deleteReq(p(), p().requests[1]); ws.projects[ws.projects.indexOf(p())] = JSON.parse(text()); undo(); assert(names() === 'First,Second,Third', names());
    deleteReq(p(), p().requests[1]); const all = ws.projects; ws.projects = all.filter(x => x.id !== 'p'); undo();
    assert(/cannot be put back/.test(q('#toast').textContent), q('#toast').textContent); ws.projects = all; p().requests.splice(1, 0, JSON.parse(before).requests[1]);
    await flushSave(); renderTree();
    // an environment, with its values
    editEnvs(); const envs = JSON.stringify(ws.envs), active = ws.activeEnv;
    click(btn('Delete')); assert(ws.envs.length === 1 && ws.activeEnv !== active && q('#nm').value === 'Prod' && btn('Delete').disabled, JSON.stringify(ws.envs));
    undo(); assert(JSON.stringify(ws.envs) === envs && ws.activeEnv === active && q('#nm').value === 'Dev', 'not restored: ' + JSON.stringify(ws.envs));
    click(btn('Delete')); click(btn('Done')); undo(); assert(q('#modal').classList.contains('hidden') && ws.activeEnv === active, 'the dialog came back');
  });

  step('looking at the mock service does not change the project', async () => {
    const before = text();
    openMock(p()); await until(() => q('#mtog'), 'the mock tab'); save(); await flushSave();
    assert(text() === before && !(await stored()).projects.find(x => x.id === 'p').mock, 'changed: ' + text());
    click(q('#mtog')); await until(() => mockSt.p.status.running && q('#mcopy'), 'the mock');
    assert(text() === before, 'starting it changed ' + text());
    const url = mockSt.p.status.url, ask = async (u, m = 'POST') => { const r = await api('send', { body: { request: { endpoint: u, soapVersion: '1.1', action: 'urn:none', body: ws.projects.find(x => x.id === 'p').requests[1].body }, history: { enabled: false } } }); return r.response; };
    // the path applies at once, and the address shown is the one that works
    type(q('#mpath'), '/other'); await until(() => mockSt.p.status.url !== url, 'the new address');
    await until(() => q('.stat code').textContent === mockSt.p.status.url && /\/other$/.test(mockSt.p.status.url), 'the address on the page');
    assert((await ask(url)).status === 404 && (await ask(mockSt.p.status.url)).status !== 404, 'the address shown does not work');
    // only what was changed is part of the project
    const key = Object.keys(p().mock.ops); assert(p().mock.path === '/other' && !key.length && !p().mock.sign, JSON.stringify(p().mock));
    type(q('#rn'), 'Mine & yours'); assert(Object.keys(p().mock.ops).length === 1 && Object.values(p().mock.ops)[0].responses[0].name === 'Mine & yours', JSON.stringify(p().mock)); assert(qa('.sub a').some(a => a.textContent === 'Mine & yours'), 'the name is shown escaped twice');
    click(qa('.sub a').find(a => a.textContent.startsWith('Security'))); await until(() => q('#mde'), 'the security tab'); click(q('#mde'));
    assert(p().mock.decrypt.enabled && !p().mock.sign, JSON.stringify(p().mock)); click(q('#mde'));
  });

  step('a mock whose port was renamed gets the one it shows', async () => {
    const mk = p().mock, was = mk.portKey; mk.portKey = 'Old/Port'; openMock(p()); renderEditor();
    type(q('#mpath'), '/renamed'); assert(mk.portKey === q('#mport').value && mk.portKey !== 'Old/Port', mk.portKey);
    type(q('#mpath'), '/other'); if (!was) mk.portKey = was; await sleep(500);
  });

  step('text selected in the mock log stays selected', async () => {
    await until(() => qa('#mlog .node').length, 'the log');
    click(q('#mlog .node')); const pre = await until(() => q('#mlog pre'), 'the message');
    getSelection().selectAllChildren(pre); const chosen = String(getSelection());
    await api('send', { body: { request: { endpoint: mockSt.p.status.url, soapVersion: '1.1', body: '<a/>' }, history: { enabled: false } } });
    const n = mockSt.p.log.length; await until(() => mockSt.p.log.length > n, 'the next request');
    await sleep(100); assert(chosen && String(getSelection()) === chosen && pre.isConnected, 'the selection is gone');
    getSelection().removeAllRanges(); await until(() => qa('#mlog .node').length > n, 'the new entry');
    const same = q('#mlog pre'); await sleep(1500); assert(same.isConnected, 'drawn again without a change');
    await stopMock(p());
  });

  step('a folder that is gone can be created again', async () => {
    const r = await api('project/export', { body: { project: p(), profiles: ws.profiles, format: 'folder', path: E2E.folder } });
    p().file = r.path; await flushSave(); await fetch('/gone'); // the test deletes the folder
    await refreshLinkStatus(); assert(linkStatus.p.state === 'missing', JSON.stringify(linkStatus));
    projectFileDialog(p()); assert(btn('Reload from folder').disabled, 'nothing to reload'); click(btn('Create the folder again'));
    await until(() => /Saved to/.test(q('#pfOut')?.textContent), 'the folder'); assert(linkStatus.p.state === 'ok', JSON.stringify(linkStatus));
    p().name = 'Calc 3'; await flushSave(); await refreshLinkStatus(); assert(linkStatus.p.state === 'ok', 'not saved to it: ' + JSON.stringify(linkStatus));
    closeModal();
  });

  run();
})();
