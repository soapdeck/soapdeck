'use strict';
// The steps of TestE2EWorkspaceThatDoesNotLoad, see ui.js. The first two answers to GET /api/workspace are broken.
(() => {
  const { sleep, q, until, assert, click, treeNode, button, step, run } = UI;
  const saves = async () => (await (await fetch('/e2e/hits')).json()).filter(m => m !== 'GET').length;

  step('a workspace that does not load is not saved over', async () => {
    for (const problem of ['database is locked', '']) {
      const again = await until(() => button('Try again'), 'a way to try again');
      assert(q('#modal').textContent.includes(problem), 'the error is not shown: ' + q('#modal').textContent);
      closeModal();
      assert(button('Try again') && q('main').inert, 'the empty workspace can be edited');
      save(); flushPending(); await flushSave().catch(() => { });
      await sleep(600); // save() waits 400 ms
      assert(await saves() === 0, 'an empty workspace was saved over the stored one');
      click(again);
      await until(() => button('Try again') !== again, 'the next attempt');
    }
    await until(() => treeNode('Stored project'), 'the stored project');
    assert(!q('main').inert && q('#modal').classList.contains('hidden'), 'the page is still blocked');
    save();
    for (let i = 0; i < 40 && !await saves(); i++) await sleep(50);
    assert(await saves() === 1, 'nothing is saved after the workspace loaded');
  });

  step('secrets that cannot be decrypted are kept until the user forgets them', async () => {
    await until(() => /1 saved secret cannot be decrypted/.test(q('#toast').textContent), 'the message about the secret');
    const real = window.confirm; let asked = 0;
    editSettings();
    const pane = () => q('#ssec');
    const forget = await until(() => q('#sforget'), 'the button to forget them');
    assert(/SoapDeck keeps them/.test(pane().textContent), pane().textContent);
    try {
      window.confirm = () => { asked++; return false; };
      click(forget); await sleep(100);
      assert(asked === 1 && q('#sforget'), 'forgotten although the user said no');
      window.confirm = () => true;
      click(forget);
      await until(() => pane() && !q('#sforget'), 'the message to go away');
    } finally { window.confirm = real; }
    assert(!/cannot be decrypted/.test(pane().textContent), pane().textContent);
    closeModal();
  });

  run();
})();
