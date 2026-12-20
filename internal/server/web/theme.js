'use strict';
// Theme engine. Loaded in <head> so the saved theme is applied before first paint.
(() => {
  const KEY = 'soapdeck-theme';
  const THEMES = [['auto', 'Auto (system)'], ['dark', 'Dark'], ['light', 'Light'], ['midnight', 'Midnight'], ['nord', 'Nord'], ['solarized', 'Solarized Light']];
  const mq = matchMedia('(prefers-color-scheme: light)');
  const saved = () => { try { return localStorage.getItem(KEY) || 'auto'; } catch { return 'auto'; } };
  const resolve = t => t === 'auto' ? (mq.matches ? 'light' : 'dark') : t;
  function apply(t) {
    const th = resolve(t);
    document.documentElement.dataset.theme = th;
    // the app window's title bar follows <meta name="theme-color">
    requestAnimationFrame(() => {
      const m = document.querySelector('meta[name=theme-color]');
      if (m) m.content = getComputedStyle(document.documentElement).getPropertyValue('--bg2').trim();
    });
  }
  apply(saved());
  mq.addEventListener('change', () => { if (saved() === 'auto') apply('auto'); });
  addEventListener('storage', e => { if (e.key === KEY) apply(saved()); });
  addEventListener('DOMContentLoaded', () => {
    apply(saved());
    const sel = document.getElementById('themeSel');
    if (!sel) return;
    sel.innerHTML = THEMES.map(([k, l]) => `<option value="${k}">${l}</option>`).join('');
    sel.value = saved();
    sel.onchange = () => { try { localStorage.setItem(KEY, sel.value); } catch { } apply(sel.value); };
  });
  window.SoapTheme = { apply, themes: THEMES };
})();
