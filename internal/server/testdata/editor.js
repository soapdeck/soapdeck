'use strict';
// The steps of TestE2EEditor, see ui.js.
(() => {
  const { sleep, q, qa, until, assert, click, treeNode, step, run } = UI;
  const eq = (got, want, what) => assert(got === want, `${what}:\n${JSON.stringify(got)}\nwant\n${JSON.stringify(want)}`);
  // what an XML document says: elements, attributes and the text of those that hold text
  const content = x => {
    const d = new DOMParser().parseFromString(x, 'application/xml'); assert(!d.querySelector('parsererror'), 'not XML: ' + x.slice(0, 200));
    const walk = e => [e.nodeName, [...e.attributes].map(a => a.name + '=' + a.value).join(), e.children.length && ![...e.childNodes].some(n => (n.nodeType === 3 || n.nodeType === 4) && n.data.trim()) ? [...e.children].map(walk) : e.innerHTML];
    return JSON.stringify(walk(d.documentElement));
  };

  step('Format XML changes the layout, not the data', async () => {
    eq(prettyXml('<a><b>1</b><c><d/></c></a>'), '<a>\n  <b>1</b>\n  <c>\n    <d/>\n  </c>\n</a>', 'a plain message');
    eq(prettyXml('<?xml version="1.0"?><!-- n --><a>\n\n <b>1</b> </a>\n'), '<?xml version="1.0"?>\n<!-- n -->\n<a>\n  <b>1</b>\n</a>', 'declaration and comment');
    eq(prettyXml('<a><!-- x --><b/></a>'), '<a>\n  <!-- x -->\n  <b/>\n</a>', 'a comment between elements');
    for (const x of [
      '<a><b>   </b></a>', '<a><b> x </b></a>', '<a><b>line 1\n   line 2\n\n line 3</b></a>', '<a><b><![CDATA[ <x>\n    y </x> ]]></b></a>',
      '<a cond="x > 5" b=\'"\'><b t="a  b"/></a>', '<a><b>text <i>in</i> <u>between</u> </b></a>', '<a><b xml:space="preserve"> <c/> </b></a>', '<a><b> <!-- c --> </b></a>',
      '<a><b>&#32;</b><c>&#10;</c></a>', '<a><b>\n</b></a>', '<s:a xmlns:s="urn:x"\n     y="1">\n<s:b> 1</s:b></s:a>', '<a><?pi  a > b ?><b>1</b></a>',
    ]) {
      const p = prettyXml(x);
      eq(content(p), content(x), 'the data of ' + x + ' became ' + p);
      eq(prettyXml(p), p, 'formatting twice');
    }
    assert(prettyXml('<a cond="x > 5"/>').includes('"x > 5"'), prettyXml('<a cond="x > 5"/>'));
    for (const x of ['<a><b></a>', '<a', '<a b="', '<a><!-- ', '<a></a></b>', '<', '<a><![CDATA[x', 'text', '']) eq(prettyXml(x), x, 'a message that is not XML');
    eq(prettyXml('<a><b>1</b><c><d>2</d>'), '<a>\n  <b>1</b>\n  <c>\n    <d>2</d>', 'a message that was cut off');
    // large and hostile replies
    for (const [what, x] of [['deep', '<a>'.repeat(50000) + '</a>'.repeat(50000)], ['quotes', '<a b=\'"'.repeat(200000)], ['open', '<a '.repeat(300000)], ['many', '<r>' + '<i a="1">x</i>'.repeat(100000) + '</r>']]) {
      const t = performance.now(); prettyXml(x); const ms = performance.now() - t;
      assert(ms < 4000, `${what}: ${Math.round(ms)} ms`);
    }
  });

  step('Keep existing values keeps all of them', async () => {
    const env = b => `<s:Envelope xmlns:s="urn:s"><s:Body>${b}</s:Body></s:Envelope>`;
    const m = (sample, current) => content(mergeValues(env(sample), env(current)).xml);
    const same = (sample, current, want, what) => eq(m(sample, current), content(env(want)), what);
    same('<o><i><n>?</n></i></o>', '<o><i><n>1</n></i><i><n>2</n></i><i><n>3</n></i></o>', '<o><i><n>1</n></i><i><n>2</n></i><i><n>3</n></i></o>', 'repeated elements');
    same('<o><t>?</t><u>?</u></o>', '<o><t>1</t><t>2</t><u>x</u></o>', '<o><t>1</t><t>2</t><u>x</u></o>', 'repeated values');
    same('<o><i><n>?</n><new>?</new></i></o>', '<o><i><n>1</n><old>x</old></i><i><n>2</n></i></o>', '<o><i><n>1</n><new>?</new></i><i><n>2</n><new>?</new></i></o>', 'a changed type');
    same('<o><i a="0"><n>?</n></i></o>', '<o><i a="1"><n> 1 </n></i><i a="2"><n>2</n></i></o>', '<o><i a="1"><n> 1 </n></i><i a="2"><n>2</n></i></o>', 'attributes and spaces');
    same('<o><n>?</n></o>', '<o><n xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:nil="true"/></o>', '<o><n xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:nil="true"/></o>', 'nil');
    same('<o><tree><tree>?</tree></tree></o>', '<o><tree><tree><tree><v>1</v></tree></tree></tree></o>', '<o><tree><tree><tree><v>1</v></tree></tree></tree></o>', 'deeper than the template');
    same('<o><n>?</n></o>', '<p><n>1</n></p>', '<o><n>?</n></o>', 'another operation');
    assert(mergeValues(env('<o/>'), '<broken') === null, 'broken XML');
  });

  step('typing in a large request is quick, and what is shown is right', async () => {
    await until(() => treeNode('Large'), 'the project'); click(treeNode('Large'));
    const ta = await until(() => q('.xed textarea'), 'the editor'), pre = q('.xed pre');
    const frame = () => new Promise(r => requestAnimationFrame(() => setTimeout(r)));
    // the line at the top of the text shown must be the one of the text area, and at the same height
    const check = async where => {
      await frame(); await frame();
      const box = q('.xed-win', pre); assert(box, 'the whole text is highlighted');
      assert(qa('span', pre).length < 6000, `${qa('span', pre).length} pieces are highlighted`);
      const all = ta.value.split('\n'), cs = getComputedStyle(ta), lh = (ta.scrollHeight - parseFloat(cs.paddingTop) - parseFloat(cs.paddingBottom)) / all.length;
      const shown = box.textContent.replace(/\n$/, '').split('\n'), first = Math.round((box.getBoundingClientRect().top - ta.getBoundingClientRect().top - parseFloat(cs.paddingTop) + ta.scrollTop) / lh);
      const off = box.getBoundingClientRect().top - (ta.getBoundingClientRect().top + parseFloat(cs.paddingTop) - ta.scrollTop + first * lh);
      assert(Math.abs(off) < 2, `${where}: ${off} pixels off`);
      const top = Math.floor(ta.scrollTop / lh), bottom = Math.min(all.length, Math.ceil((ta.scrollTop + ta.clientHeight) / lh) - 1);
      assert(first <= top && first + shown.length >= bottom, `${where}: shown ${first} to ${first + shown.length}, visible ${top} to ${bottom}`);
      for (let i = 0; i < shown.length; i++) assert(shown[i] === all[first + i], `${where}, line ${first + i}: ${shown[i]} instead of ${all[first + i]}`);
      assert(Math.abs((box.getBoundingClientRect().left - ta.getBoundingClientRect().left) - (parseFloat(cs.paddingLeft) - ta.scrollLeft)) < 2, where + ': shifted sideways');
      return box;
    };
    assert(ta.value.length > 400000, 'too small');
    await check('at the start');
    const key = async at => { ta.setRangeText('x', at, at, 'end'); const t = performance.now(); ta.dispatchEvent(new Event('input')); await frame(); return performance.now() - t; };
    const times = []; for (let i = 0; i < 5; i++) times.push(await key(ta.value.indexOf('</name>')));
    const ms = Math.round(times.sort((a, b) => a - b)[2]); res.pass.push(`${ms} ms for a key in ${Math.round(ta.value.length / 1000)} KB`);
    assert(ms < 1500, ms + ' ms for a key');
    assert((await check('after typing')).textContent.includes('xxxxx'), 'the letters are not shown');
    ta.scrollTop = ta.scrollHeight / 2; await check('in the middle');
    ta.scrollTop = ta.scrollHeight; await check('at the end');
    ta.scrollLeft = 200; await check('to the right'); ta.scrollLeft = 0;
    // inside a comment that starts far above
    const lines = ta.value.split('\n'); lines.splice(100, 0, '<!--'); lines.splice(3000, 0, '-->');
    ta.value = lines.join('\n'); ta.dispatchEvent(new Event('input')); await frame();
    ta.scrollTop = ta.scrollHeight * 1500 / lines.length; const c = await check('in a comment');
    assert(q('.t-com', c) && !q('.t-tag', c), 'a comment is shown as elements');
    ta.scrollTop = ta.scrollHeight * 3500 / lines.length;
    assert(q('.t-tag', await check('after the comment')), 'elements after the comment are not highlighted');
    assert(!hl('<!-- <b c="1"/> --><d/>').split('</span>')[0].includes('t-tag'), 'a tag in a comment');
    // back to a small text
    ta.value = '<a>1</a>'; ta.dispatchEvent(new Event('input')); await frame(); await frame();
    assert(!q('.xed-win', pre) && pre.textContent === '<a>1</a>\n' && q('.t-tag', pre) && pre.scrollTop === 0, 'small again: ' + pre.innerHTML);
    // one very long line
    ta.value = '<r>' + '<i a="1">x</i>'.repeat(30000) + '</r>'; ta.dispatchEvent(new Event('input')); const t = performance.now(); await frame();
    assert(performance.now() - t < 1500, 'one long line: ' + (performance.now() - t));
    await sleep(100);
  });

  const { res } = UI;
  run();
})();
