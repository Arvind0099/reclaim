// Reclaim, page core: helpers, server calls, dialogs, background. No framework, no build step.
'use strict';

const TOKEN = document.querySelector('meta[name=reclaim-token]').content;
const $ = s => document.querySelector(s);
const $$ = s => [...document.querySelectorAll(s)];
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const KB = 1024, MB = KB * KB, GB = MB * KB, TB = GB * KB, DAY = 864e5;
const fmt = b => {
  b = +b || 0;
  if (b >= TB) return (b / TB).toFixed(2) + ' TB';
  if (b >= GB) return (b / GB).toFixed(b >= 10 * GB ? 1 : 2) + ' GB';
  if (b >= MB) return Math.round(b / MB) + ' MB';
  if (b >= KB) return Math.round(b / KB) + ' KB';
  return Math.round(b) + ' B';
};
const num = n => (+n || 0).toLocaleString();
const plural = (n, one, many) => `${num(n)} ${+n === 1 ? one : many || one + 's'}`;
const nfiles = n => plural(n, 'file');
const secs = ms => ms < 9950 ? (ms / 1000).toFixed(1) + 's' : ms < 6e4 ? Math.round(ms / 1000) + 's' : `${Math.floor(ms / 6e4)}m ${Math.round(ms % 6e4 / 1000)}s`;
const ago = iso => {
  if (!iso || iso.startsWith('0001')) return '–';
  const d = (Date.now() - new Date(iso)) / DAY;
  if (d < 1) return 'today';
  if (d < 2) return 'yesterday';
  if (d < 30) return Math.floor(d) + ' days ago';
  if (d < 365) { const m = Math.floor(d / 30); return m + (m === 1 ? ' month ago' : ' months ago'); }
  const y = d / 365; return (y < 2 ? '1 year' : Math.floor(y) + ' years') + ' ago';
};
const when = iso => new Date(iso).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' });
const lc = p => (p || '').toLowerCase();
const parentOf = p => { const t = p.replace(/\\$/, ''), i = t.lastIndexOf('\\'); return i < 0 ? '' : t.slice(0, i === 2 ? 3 : i); };
const baseOf = p => /^[A-Za-z]:\\?$/.test(p) ? p.slice(0, 2) : (p.split('\\').filter(Boolean).pop() || p);
const sameDir = (a, b) => lc(a).replace(/\\$/, '') === lc(b).replace(/\\$/, '');
const sum = (list, f) => list.reduce((a, x) => a + f(x), 0);
// Is p, or a folder above it, in the set of lower-case paths?
const coveredBy = (p, set, self = true) => { for (p = lc(p), p = self ? p : lc(parentOf(p)); p; p = parentOf(p)) if (set.has(p)) return p; return ''; };
const store = {
  get(k, d) { try { return JSON.parse(localStorage.getItem('rc.' + k)) ?? d; } catch { return d; } },
  set(k, v) { try { localStorage.setItem('rc.' + k, JSON.stringify(v)); } catch { /* storage is off: preferences are not kept */ } }
};

/* ---------- icons ---------- */
const ICON = {
  home: '<path d="M4 11l8-7 8 7v8a1.5 1.5 0 0 1-1.5 1.500H15V15H9v5.500H5.500A1.5 1.5 0 0 1 4 19z"/>',
  trash: '<path d="M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3"/>',
  map: '<rect x="3" y="3" width="8" height="10" rx="1.5"/><rect x="13" y="3" width="8" height="6" rx="1.5"/><rect x="13" y="11" width="8" height="10" rx="1.5"/><rect x="3" y="15" width="8" height="6" rx="1.5"/>',
  folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
  search: '<circle cx="11" cy="11" r="7"/><path d="M20 20l-3.5-3.5"/>',
  bolt: '<path d="M13 2L4 14h7l-1 8 9-12h-7z"/>',
  tool: '<path d="M14.7 6.300a4 4 0 0 0-5.4 5.400L3 18l3 3 6.3-6.300a4 4 0 0 0 5.4-5.400l-2.6 2.6-2.4-.6-.6-2.400z"/>',
  clock: '<path d="M12 8v4l3 2"/><path d="M3.5 12a8.5 8.5 0 1 0 2.5-6L3 9M3 4v5h5"/>',
  activity: '<path d="M3 12h4l3-8 4 16 3-8h4"/>',
  gear: '<circle cx="12" cy="12" r="3"/><path d="M12 2.500v3M12 18.500v3M2.5 12h3M18.5 12h3M5.3 5.300l2.1 2.100M16.6 16.600l2.1 2.100M18.7 5.300l-2.1 2.100M7.4 16.600l-2.1 2.1"/>',
  power: '<path d="M12 3v9M6.3 6.300a8 8 0 1 0 11.4 0"/>',
  shield: '<path d="M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6z"/>',
  refresh: '<path d="M20 12a8 8 0 1 1-2.3-5.700M20 4v5h-5"/>',
  download: '<path d="M12 4v11M7 11l5 5 5-5M4 20h16"/>',
  back: '<path d="M19 12H5M11 18l-6-6 6-6"/>', up: '<path d="M12 19V5M6 11l6-6 6 6"/>', down: '<path d="M6 9l6 6 6-6"/>',
  info: '<circle cx="12" cy="12" r="9"/><path d="M12 16v-4M12 8h.01"/>',
  warn: '<path d="M12 9v4M12 17h.01M10.3 3.900L1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.900a2 2 0 0 0-3.4 0z"/>',
  check: '<path d="M5 12l5 5L20 7"/>', x: '<path d="M6 6l12 12M18 6L6 18"/>', plus: '<path d="M12 5v14M5 12h14"/>',
  lock: '<rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>',
  ban: '<circle cx="12" cy="12" r="9"/><path d="M5.7 5.700l12.6 12.6"/>',
  drive: '<rect x="2" y="6" width="20" height="12" rx="2"/><path d="M6 14h.01M10 14h.01"/>',
  copy: '<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/>',
  code: '<path d="M8 6l-6 6 6 6M16 6l6 6-6 6"/>', disc: '<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="2.5"/>',
  big: '<path d="M4 20V10M10 20V4M16 20v-7M22 20H2"/>', grow: '<path d="M3 17l6-6 4 4 8-9M15 6h6v6"/>',
  film: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M10 9l5 3-5 3z"/>', box: '<path d="M21 8l-9-5-9 5v8l9 5 9-5zM3 8l9 5 9-5M12 13v8"/>',
  text: '<path d="M6 3h9l4 4v14H6zM9 12h7M9 16h7"/>', dashed: '<path d="M3 8V7a2 2 0 0 1 2-2h2M11 5h2M17 7h2a2 2 0 0 1 2 2M21 13v2M3 12v2M3 18a1.5 1.5 0 0 0 1.5 1.500H7M11 19.500h3M18 19.500h1.500A1.5 1.5 0 0 0 21 18"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.5 1.500M17.5 17.500L19 19M19 5l-1.5 1.500M6.5 17.500L5 19"/>',
  // cleanup groups
  'Windows': '<path d="M3 5l8-1v8H3zM13 3.700L21 3v9h-8zM3 13h8v7l-8-1zM13 13h8v8l-8-1.200z"/>',
  'Browsers': '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/>',
  'AI apps': '<path d="M12 3v4M12 17v4M3 12h4M17 12h4M5.6 5.600l2.8 2.800M15.6 15.600l2.8 2.800M18.4 5.600l-2.8 2.800M8.4 15.600l-2.8 2.8"/>',
  'Editors': '<path d="M8 6l-6 6 6 6M16 6l6 6-6 6M14 4l-4 16"/>',
  'Developer caches': '<ellipse cx="12" cy="6" rx="8" ry="3"/><path d="M4 6v6c0 1.7 3.6 3 8 3s8-1.3 8-3V6M4 12v6c0 1.7 3.6 3 8 3s8-1.3 8-3v-6"/>',
  'Android': '<rect x="6" y="2" width="12" height="20" rx="3"/><path d="M11 18h2"/>',
  'Apps': '<rect x="3" y="3" width="7" height="7" rx="2"/><rect x="14" y="3" width="7" height="7" rx="2"/><rect x="3" y="14" width="7" height="7" rx="2"/><rect x="14" y="14" width="7" height="7" rx="2"/>',
  'App caches': '<path d="M21 8l-9-5-9 5v8l9 5 9-5zM3 8l9 5 9-5M12 13v8"/>',
  'Old app versions': '<path d="M12 8v4l3 2"/><path d="M3.5 12a8.5 8.5 0 1 0 2.5-6L3 9M3 4v5h5"/>',
  'Custom': '<path d="M12 5v14M5 12h14"/>'
};
const ic = (name, size = 16) => `<span class="ic"><svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${ICON[name] || ICON.Apps}</svg></span>`;
$$('[data-ic]').forEach(e => { e.outerHTML = ic(e.dataset.ic); });

/* ---------- file types ---------- */
const TYPE_VAR = { 'Video': 'video', 'Archive': 'archive', 'App / installer': 'app', 'Image': 'image', 'Disk image': 'disk', 'Document': 'document', 'Code': 'code', 'Audio': 'audio' };
const TYPE_ABBR = { 'Video': 'VID', 'Archive': 'ZIP', 'App / installer': 'APP', 'Document': 'DOC', 'Disk image': 'ISO', 'Image': 'IMG', 'Audio': 'AUD', 'Code': '</>' };
const typeVar = cat => cat === 'Folder' ? 'var(--accent)' : `var(--t-${TYPE_VAR[cat] || 'other'})`;
const fileIcon = cat => cat === 'Folder' ? `<div class="ficon dir">${ic('folder')}</div>` : `<div class="ficon" style="--c:${typeVar(cat)}">${esc(TYPE_ABBR[cat] || '•••')}</div>`;

/* ---------- server ---------- */
async function api(path, body) {
  const r = await fetch(path, { method: body ? 'POST' : 'GET', headers: { 'X-Token': TOKEN, 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : undefined });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) { const e = new Error(j.error || 'HTTP ' + r.status); e.status = r.status; throw e; }
  return j;
}
// attempt runs a server call and shows a message if it fails.
async function attempt(title, f) {
  try { return await f(); } catch (e) { toast(title, e.message, true); return null; }
}

/* ---------- drawing ---------- */
// paint replaces the content of el only when it changed, and gives the keyboard
// focus back to the same control afterwards.
const painted = new WeakMap();
function paint(el, html) {
  if (painted.get(el) === html) return false;
  const a = document.activeElement, inside = a && a !== el && el.contains(a);
  let find = '', caret = null;
  if (inside) {
    find = a.id ? '#' + CSS.escape(a.id) : a.localName + Object.entries(a.dataset).map(([k, v]) => `[data-${k.replace(/[A-Z]/g, c => '-' + c.toLowerCase())}="${CSS.escape(v)}"]`).join('');
    if (a.matches('input:not([type=checkbox])')) caret = a.selectionStart;
  }
  painted.set(el, html); el.innerHTML = html;
  el.querySelectorAll('.cb.mixed input').forEach(x => { x.indeterminate = true; });
  if (find) { const b = el.querySelector(find); if (b) { b.focus({ preventScroll: true }); if (caret !== null) b.setSelectionRange(caret, caret); } }
  return true;
}
const segOn = (id, arg) => $$(`#${id} button`).forEach(b => { const on = b.dataset.arg === String(arg); b.classList.toggle('on', on); b.setAttribute('aria-pressed', on); });
const still = () => document.documentElement.classList.contains('still') || document.hidden;
const shown = new WeakMap();
function countTo(el, bytes) {
  const from = shown.get(el) ?? 0; shown.set(el, bytes);
  if (Math.abs(bytes - from) < 1 || still()) { el.textContent = fmt(bytes); return; }
  const t0 = performance.now(), dur = 500;
  const step = now => {
    if (shown.get(el) !== bytes) return;
    const k = Math.min(1, (now - t0) / dur), e = 1 - Math.pow(1 - k, 3);
    el.textContent = fmt(from + (bytes - from) * e);
    if (k < 1) requestAnimationFrame(step);
  };
  requestAnimationFrame(step);
  setTimeout(() => { if (shown.get(el) === bytes) el.textContent = fmt(bytes); }, dur + 60); // frames pause in background tabs
}
const emptyBox = (icon, title, text, extra = '') => `<div class="empty"><div class="hero">${ic(icon, 26)}</div><h3>${title}</h3><p>${text}</p>${extra}</div>`;
const bar = (done, total) => total > 0 ? `<div class="progress"><i style="width:${Math.min(100, done / total * 100).toFixed(1)}%"></i></div>` : '<div class="progress indet"><i></i></div>';
const typeBar = (types, on, act) => {
  const all = Math.max(1, sum(types, t => t.size));
  return `<div class="tbar">${types.map(t => `<button data-act="${act}" data-arg="${esc(t.cat)}" class="${on && on !== t.cat ? 'off' : ''}" title="${esc(t.cat)}: ${fmt(t.size)}" aria-label="${esc(t.cat)}: ${fmt(t.size)}" tabindex="-1" style="--c:${typeVar(t.cat)};width:${t.size / all * 100}%"></button>`).join('')}</div>
    <div class="legend">${types.map(t => `<button class="lg ${on === t.cat ? 'on' : ''}" data-act="${act}" data-arg="${esc(t.cat)}" aria-pressed="${on === t.cat}" style="--c:${typeVar(t.cat)}"><i></i>${esc(t.cat)} <b>${fmt(t.size)}</b><span>${num(t.count)}</span></button>`).join('') || '<span class="dimtxt">No files here.</span>'}</div>`;
};

/* ---------- clicks and changes: data-act="name" data-arg="…" ---------- */
const ACT = {}, CHG = {};
document.addEventListener('click', e => {
  const t = e.target, el = t.closest('[data-act]');
  if (el && !el.disabled) {
    const box = t.closest('.cb, .toggle, select, input'); // a control inside a clickable row keeps its own click
    if (!box || box.contains(el) || !el.contains(box)) { ACT[el.dataset.act]?.(el.dataset.arg, el, e); return; }
  }
  // Clicking anywhere on a file row ticks it.
  const row = t.closest('.trow:not(.th), .drow');
  if (row && !t.closest('.cb, a, button, input, select, label') && !String(getSelection())) { const i = row.querySelector('input[data-chg]'); if (i && !i.disabled) i.click(); }
});
document.addEventListener('change', e => { const n = e.target.dataset?.chg; if (n) CHG[n]?.(e.target.dataset.arg, e.target); });

// Shift-click a checkbox to tick (or untick) everything between it and the last one you clicked.
const shiftSel = { last: null, shift: false };
document.addEventListener('mousedown', e => { shiftSel.shift = e.shiftKey; if (e.shiftKey && e.target.closest('.cb, .trow, .drow, .mrow')) e.preventDefault(); }, true);
document.addEventListener('keydown', e => { if (e.key === ' ') shiftSel.shift = e.shiftKey; }, true);
function withRange(input) { // the paths to change: the clicked one and, with Shift, all in between
  const { chg, arg } = input.dataset, prev = shiftSel.last, shift = shiftSel.shift, box = input.closest('[data-range]'), list = box?.dataset.range || '';
  shiftSel.last = { chg, arg, list }; shiftSel.shift = false;
  if (!box || !shift || !prev || prev.chg !== chg || prev.list !== list || prev.arg === arg) return [arg]; // never across two lists
  const all = [...box.querySelectorAll(`input[data-chg="${chg}"]`)], keys = all.map(x => x.dataset.arg);
  const a = keys.indexOf(prev.arg), b = keys.indexOf(arg);
  if (a < 0 || b < 0) return [arg];
  return [arg, ...all.slice(Math.min(a, b), Math.max(a, b) + 1).filter(x => !x.disabled && x !== input).map(x => x.dataset.arg)];
}

/* ---------- dialogs and messages ---------- */
const dlg = $('#modal');
function modal(title, body, footer) {
  dlg.innerHTML = `<header><h2 id="mTitle">${title}</h2></header><div class="body">${body}</div><footer>${footer || '<button class="btn primary" data-act="close">Done</button>'}</footer>`;
  if (!dlg.open) dlg.showModal();
}
const closeModal = () => { if (dlg.open) dlg.close(); };
ACT.close = closeModal;
dlg.addEventListener('click', e => { if (e.target === dlg) closeModal(); }); // the dark area around it
// ask shows a question and resolves to true or false. ack: text of a box that must be ticked first.
function ask(title, body, yes, { danger = false, ack = '' } = {}) {
  return new Promise(done => {
    modal(title, body + (ack ? `<label class="toggle"><input type="checkbox" id="ack"><span class="tr"></span>${ack}</label>` : ''),
      `<button class="btn ghost" data-act="close">Cancel</button><button class="btn ${danger ? 'danger' : 'primary'}" id="yes" ${ack ? 'disabled' : ''}>${yes}</button>`);
    let ok = false;
    $('#ack')?.addEventListener('change', e => { $('#yes').disabled = !e.target.checked; });
    $('#yes').onclick = () => { ok = true; closeModal(); };
    dlg.addEventListener('close', () => done(ok), { once: true });
    $(danger || ack ? 'dialog [data-act=close]' : '#yes').focus();
  });
}
const note = (kind, title, text, icon) => `<div class="alert ${kind}">${ic(icon || (kind === 'info' ? 'info' : 'warn'), 18)}<p><b>${title}</b>${text || ''}</p></div>`;
function toast(title, sub, err) {
  const t = document.createElement('div');
  t.className = 'toast' + (err ? ' err' : '');
  t.innerHTML = `${ic(err ? 'warn' : 'check', 18)}<div><b>${esc(title)}</b><small>${esc(sub)}</small></div>`;
  const box = $('#toasts');
  box.appendChild(t);
  if (box.showPopover) { if (box.matches(':popover-open')) box.hidePopover(); box.showPopover(); } // above an open dialog
  setTimeout(() => t.remove(), err ? 9000 : 6000);
}

/* ---------- tooltip for charts and the treemap: data-tip="title\nmore" ---------- */
const tip = $('#tip');
function showTip(text, x, y) {
  const [a, ...b] = text.split('\n');
  tip.innerHTML = `<b>${esc(a)}</b>${b.map(esc).join('<br>')}`;
  tip.classList.remove('hidden');
  const r = tip.getBoundingClientRect();
  tip.style.left = Math.max(8, Math.min(innerWidth - r.width - 8, x + 14)) + 'px';
  tip.style.top = (y + r.height + 22 > innerHeight ? y - r.height - 12 : y + 16) + 'px';
}
const hideTip = () => tip.classList.add('hidden');
document.addEventListener('mousemove', e => { const t = e.target.closest?.('[data-tip]'); if (t) showTip(t.dataset.tip, e.clientX, e.clientY); else if (!e.target.closest?.('.chart')) hideTip(); });
addEventListener('scroll', hideTip, { passive: true });

/* ---------- background: slow light and dust that drifts away ---------- */
const BG = (() => {
  const c = $('#bg'), ctx = c.getContext('2d');
  let w, h, dpr, orbs = [], dust = [], bursts = [], on = true, last = 0;
  const light = () => document.documentElement.dataset.theme === 'light';
  const pal = () => light() ? [[109, 93, 252], [8, 145, 178], [109, 93, 252]] : [[139, 124, 255], [34, 160, 238], [110, 96, 230]];
  function size() { dpr = Math.min(2, devicePixelRatio || 1); w = c.width = innerWidth * dpr; h = c.height = innerHeight * dpr; }
  const mote = any => ({ x: Math.random() * w, y: any ? Math.random() * h : h + 10, r: (Math.random() * 1.4 + .4) * dpr, v: (Math.random() * .3 + .08) * dpr, a: Math.random() * .35 + .1, s: Math.random() * 6.28 });
  function frame(t) {
    requestAnimationFrame(frame);
    if ((!on && !bursts.length) || document.hidden || t - last < 33) return;
    last = t; ctx.clearRect(0, 0, w, h);
    if (on) {
      for (const o of orbs) {
        o.x += o.vx; o.y += o.vy;
        if (o.x < -o.r / 2 || o.x > w + o.r / 2) o.vx *= -1;
        if (o.y < -o.r / 2 || o.y > h + o.r / 2) o.vy *= -1;
        const g = ctx.createRadialGradient(o.x, o.y, 0, o.x, o.y, o.r);
        g.addColorStop(0, `rgba(${o.c},${light() ? .07 : .09})`); g.addColorStop(1, `rgba(${o.c},0)`);
        ctx.fillStyle = g; ctx.fillRect(o.x - o.r, o.y - o.r, o.r * 2, o.r * 2);
      }
      for (const d of dust) {
        d.y -= d.v; d.s += .02; d.x += Math.sin(d.s) * .2 * dpr;
        if (d.y < -10) Object.assign(d, mote(false));
        ctx.fillStyle = light() ? `rgba(80,80,140,${d.a * .5})` : `rgba(200,210,255,${d.a})`;
        ctx.beginPath(); ctx.arc(d.x, d.y, d.r, 0, 6.29); ctx.fill();
      }
    }
    for (let i = bursts.length - 1; i >= 0; i--) {
      const b = bursts[i]; b.x += b.vx; b.y += b.vy; b.vy += .12 * dpr; b.life -= .018;
      if (b.life <= 0) { bursts.splice(i, 1); continue; }
      ctx.fillStyle = `rgba(${b.c},${b.life})`; ctx.beginPath(); ctx.arc(b.x, b.y, b.r, 0, 6.29); ctx.fill();
    }
  }
  size();
  orbs = [0, 1, 2].map(i => ({ x: Math.random() * w, y: Math.random() * h, r: (300 + Math.random() * 240) * dpr, vx: (Math.random() - .5) * .2 * dpr, vy: (Math.random() - .5) * .2 * dpr, c: pal()[i] }));
  dust = Array.from({ length: 48 }, () => mote(true));
  addEventListener('resize', size); requestAnimationFrame(frame);
  return {
    set(v) { on = v; ctx.clearRect(0, 0, w, h); const p = pal(); orbs.forEach((o, i) => { o.c = p[i]; }); },
    burst(el) { // a little celebration when space was freed
      const r = el?.getBoundingClientRect(); if (!r || !on) return;
      for (let i = 0; i < 70; i++) { const a = Math.random() * 6.28, s = (Math.random() * 5 + 2) * dpr; bursts.push({ x: (r.left + r.width / 2) * dpr, y: r.top * dpr, vx: Math.cos(a) * s, vy: Math.sin(a) * s - 3 * dpr, r: (Math.random() * 2.2 + 1) * dpr, c: [[52, 211, 153], [143, 129, 255], [34, 211, 238]][i % 3], life: 1 }); }
    }
  };
})();

/* ---------- theme and motion ---------- */
const PREF = { theme: store.get('theme', 'auto'), motion: store.get('motion', true) };
const lightSys = matchMedia('(prefers-color-scheme: light)');
function applyPrefs() {
  document.documentElement.dataset.theme = PREF.theme === 'dark' || (PREF.theme === 'auto' && !lightSys.matches) ? 'dark' : 'light';
  document.documentElement.classList.toggle('still', !PREF.motion);
  BG.set(PREF.motion && !matchMedia('(prefers-reduced-motion: reduce)').matches);
}
lightSys.addEventListener('change', applyPrefs);
applyPrefs();

/* ---------- shared state ---------- */
const S = { tab: 'overview', info: {}, state: null, drives: [], places: [], deleting: false };
const isAdmin = () => !!S.state?.admin;
async function pick() { toast('Choose a folder', 'A folder picker opened. It may be behind the browser.'); return (await attempt('Folder picker', () => api('/api/pick', {})))?.path || ''; }
ACT.open = async arg => { const r = await attempt('Could not open it', () => api('/api/open', { path: arg })); if (r && !r.ok) toast('Could not open it', 'It no longer exists.', true); };
const openBtn = p => `<button class="icon-btn" data-act="open" data-arg="${esc(p)}" title="Show in Explorer" aria-label="Show in Explorer">${ic('folder')}</button>`;
ACT.cancelTask = async id => { await attempt('Could not stop it', () => api('/api/task/cancel', { id })); poll(); };
