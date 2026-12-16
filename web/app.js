// Reclaim, the app itself: pages, live updates, overview, cleanup, startup apps,
// tools, history, settings and the command palette.
'use strict';

const TABS = [
  ['overview', 'Overview', 'home'], ['cleanup', 'Cleanup', 'trash'], ['map', 'Space map', 'map'], ['folders', 'Folders', 'folder'],
  ['search', 'Search', 'search'], ['startup', 'Startup apps', 'bolt'], ['tools', 'Tools', 'tool'], ['history', 'History', 'clock']
];
const TAB_OF = { cleanup: 'cleanup', clean: 'cleanup', folder: 'folders', dups: 'folders', search: 'search', map: 'map', tool: 'tools' }; // task kind -> page
Object.assign(S, { sel: new Set(), closed: new Set(store.get('collapsed', [])), q: '', risk: 'all', over: null, kinds: new Set(), begun: new Set(), job: false, act: false, offline: false, bye: false });

/* =============================== pages =============================== */
const LOAD = {
  overview: () => loadOverview(), cleanup: () => renderCleanup(), map: () => reloadMap(), folders: () => reloadFolders(),
  search: () => reloadSearches(), startup: () => loadStartup(), tools: () => loadTools(), history: () => loadHistory()
};
const refreshView = () => LOAD[S.tab]();
$('#tabs').innerHTML = TABS.map(([id, name, icon]) => `<button class="nav" data-act="tab" data-arg="${id}" title="${name}">${ic(icon)}<span class="t">${name}</span><span class="count" id="n-${id}"></span></button>`).join('');
function showTab(tab, push = true) {
  if (!LOAD[tab]) tab = 'overview';
  const same = tab === S.tab;
  S.tab = tab;
  TABS.forEach(([id]) => $('#v-' + id).classList.toggle('hidden', id !== tab));
  $$('#tabs .nav').forEach(b => { const on = b.dataset.arg === tab; b.classList.toggle('on', on); if (on) b.setAttribute('aria-current', 'page'); else b.removeAttribute('aria-current'); });
  const name = TABS.find(t => t[0] === tab)[1];
  $('#title').textContent = name; document.title = `${name} · Reclaim`;
  if (push && !same) { if (tab === 'map') M.d = 0; history.pushState(tab === 'map' ? { mp: M.path, d: 0 } : null, '', '#' + tab); scrollTo(0, 0); }
  hideTip();
  if (['overview', 'map', 'folders', 'search'].includes(tab)) loadPlaces(); // a USB drive may have been plugged in
  return refreshView();
}
ACT.tab = t => showTab(t);
addEventListener('popstate', () => { const t = location.hash.slice(1); if (t !== S.tab) showTab(t, false); });

let placesKey = '';
async function loadPlaces() {
  const r = await api('/api/drives').catch(() => null); if (!r) return;
  S.drives = r.drives || []; S.places = r.places || [];
  renderMapRoots(); renderPlaces();
  const key = JSON.stringify([S.drives.map(d => d.root + d.label), S.places]);
  if (key !== placesKey) { placesKey = key; renderRootOptions(); if (S.tab === 'search' && qCur()) { Q.formFor = -1; reloadSearches(); } if (S.tab === 'overview') renderOverview(); }
}

/* =============================== live updates =============================== */
let timer = 0, polling = false, again = false, fails = 0;
// poll('map') after starting a scan: small ones end before they are ever seen
// running, and their page must still be loaded again. An answer that was on its
// way before the start doesn't count, so the names wait for the next request.
async function poll(...begun) {
  begun.forEach(k => S.begun.add(k));
  if (polling) { again = true; return; }
  polling = true; clearTimeout(timer);
  const fresh = S.begun; S.begun = new Set();
  let wait = 4000;
  try {
    const st = await api('/api/state');
    if (S.offline) { S.offline = false; $('#offline').classList.add('hidden'); }
    fails = 0; S.state = st;
    const kinds = new Set(st.tasks.map(t => t.kind)), touched = new Set([...kinds, ...S.kinds, ...fresh]); // what runs now, or has just finished
    S.kinds = kinds;
    const jobOn = !!st.job?.active;
    if ((S.job || fresh.has('clean')) && !jobOn) jobFinished(st.job);
    S.job = jobOn;
    renderFrame();
    if (S.tab === 'cleanup') renderCleanup();
    else if (S.tab === 'overview') await (touched.size || !S.over ? loadOverview() : renderOverview());
    else if ([...touched].some(k => TAB_OF[k] === S.tab)) await refreshView();
    wait = kinds.size || st.scan.running || jobOn ? 600 : document.hidden ? 20000 : 4000;
  } catch (e) {
    fresh.forEach(k => S.begun.add(k));
    if (e.status === 403) { location.reload(); return; } // Reclaim was restarted: get a page with the new token
    wait = Math.min(8000, 700 * 2 ** fails++);
    if (fails > 1 && !e.status) goOffline();
    else if (e.status) console.error(e);
  } finally { polling = false; }
  if (again) { again = false; wait = 50; }
  timer = setTimeout(poll, wait);
}
function goOffline() {
  S.offline = true;
  $('#offline').textContent = S.bye ? 'Reclaim was closed. You can close this tab, or start Reclaim.exe again.' : 'Reclaim is not answering. Start Reclaim.exe again: this page reconnects by itself.';
  $('#offline').classList.remove('hidden');
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) poll(); });

/* =============================== frame: drive bar, badges, activity =============================== */
const needsAdmin = i => i.admin && !isAdmin();
const selItems = () => (S.state?.items || []).filter(i => S.sel.has(i.id));
const safeItems = () => (S.state?.items || []).filter(i => i.risk === 'safe' && i.size > 0 && i.status !== 'error' && !i.never && !needsAdmin(i));
function renderFrame() {
  const st = S.state; if (!st) return;
  $('#problem').classList.toggle('hidden', !st.problem);
  if (st.problem) paint($('#problem'), `<p>${esc(st.problem)}.</p><button class="btn sm" data-act="resetSettings">Reset the settings</button>`);
  const d = st.drive, used = d.total - d.free, sel = sum(selItems(), i => i.size), low = d.total > 0 && d.free / d.total < .1;
  $('#dFree').textContent = fmt(d.free); $('#dTotal').textContent = fmt(d.total); $('#dLetter').textContent = d.letter;
  $('#dUsed').style.width = (d.total ? Math.max(0, used - sel) / d.total * 100 : 0) + '%';
  $('#dSel').style.width = (d.total ? Math.min(sel, used) / d.total * 100 : 0) + '%';
  $('#dBar').classList.toggle('crit', low);
  paint($('#dAfter'), sel ? `After cleanup: <strong class="ok">${fmt(d.free + sel)}</strong>` : low ? '<span class="err">Low disk space</span>' : '');
  $('#adminChip').classList.toggle('hidden', !st.admin);
  $('#elevate').classList.toggle('hidden', st.admin || !!S.info.demo);
  const kinds = S.kinds, spin = '<span class="spin"></span>', on = (...k) => k.some(x => kinds.has(x));
  const badge = (id, html) => paint($('#n-' + id), html);
  badge('cleanup', st.scan.running || on('clean') ? spin : fmt(sum(st.items, i => i.size)));
  badge('map', on('map') ? spin : ''); badge('folders', on('folder', 'dups') ? spin : ''); badge('search', on('search') ? spin : ''); badge('tools', on('tool') ? spin : '');
  $('#actCount').textContent = st.tasks.length; $('#actCount').classList.toggle('hidden', !st.tasks.length);
  if (S.act) renderActivity();
}
function renderActivity() {
  const list = S.state?.tasks || [];
  paint($('#activity'), `<div class="ch">Activity<span class="sp"></span><button class="xbtn" data-act="activity" title="Close" aria-label="Close">${ic('x', 14)}</button></div>`
    + (list.map(t => `<div class="task"><div class="tl"><b title="${esc(t.title)}">${esc(t.title)}</b>${t.cancel ? `<button class="btn sm" data-act="cancelTask" data-arg="${esc(t.id)}">Stop</button>` : ''}</div><small>${esc(t.detail)}${t.detail ? ' · ' : ''}${secs(t.elapsed)}</small>${bar(t.done, t.total)}</div>`).join('') || '<p class="hint">Nothing is running. Scans, searches and cleanups show up here, and several can run at the same time.</p>'));
}
ACT.activity = () => {
  S.act = !S.act; $('#activity').classList.toggle('hidden', !S.act); $('#actBtn').setAttribute('aria-expanded', S.act);
  if (S.act) { renderActivity(); $('#activity .xbtn').focus(); } else $('#actBtn').focus();
};
document.addEventListener('click', e => { if (S.act && e.target.isConnected && !e.target.closest('#activity, #actBtn')) ACT.activity(); });

/* =============================== overview =============================== */
const smartRoots = () => { const ok = new Set(S.drives.map(d => d.root)), r = (store.get('smartRoots', []) || []).filter(x => ok.has(x)); return r.length ? r : S.drives.filter(d => d.system).map(d => d.root); };
async function loadOverview() { const o = await attempt('Could not read the overview', () => api('/api/overview')); if (o) { S.over = o; if (S.tab === 'overview') renderOverview(); } }
function renderOverview() {
  const o = S.over, st = S.state; if (!o || !st) return;
  const dl = o.downloads, busyMap = o.map.status === 'scanning', busyDl = dl && (dl.status === 'scanning' || dl.dup.status === 'hashing');
  const busy = !!o.smart && (st.scan.running || busyMap || busyDl), safe = safeItems(), safeB = sum(safe, i => i.size);
  const lane = (done, title, text, part, all) => `<div class="lane"><b>${done ? `<span class="ok">${ic('check', 15)}</span>` : '<span class="spin"></span>'}${title}</b><small title="${esc(text)}">${esc(text)}</small>${done ? bar(1, 1) : bar(part, all)}</div>`;
  const chooser = S.drives.length > 1 ? `<div class="chips" style="margin-bottom:14px">${S.drives.map(d => { const on = smartRoots().includes(d.root); return `<button class="pchip ${on ? 'on' : ''}" aria-pressed="${on}" data-act="smartRoot" data-arg="${esc(d.root)}">${ic('drive', 15)}${d.letter}: ${esc(d.label)}</button>`; }).join('')}</div>` : '';
  if (busy) {
    const m = o.map;
    paint($('#ovSmart'), `<div class="card smart busy"><div class="lead"><h2>Scanning ${esc((o.smart.roots || []).map(baseOf).join(', '))}</h2><p>${dl ? 'All four checks' : 'Both checks'} run at the same time. You can use the other pages meanwhile. Nothing is deleted.</p></div><div class="lanes">`
      + lane(!st.scan.running, 'Cleanup items', `${num(st.scan.done)} of ${num(st.scan.total)} locations measured`, st.scan.done, st.scan.total)
      + lane(!busyMap, 'Space map', `${num(m.files)} files, ${fmt(m.bytes)}`, 0, 0)
      + (dl ? lane(dl.status !== 'scanning', 'Downloads folder', dl.status === 'scanning' ? `${num(dl.done)} files read` : `${nfiles(dl.count)}, ${fmt(dl.total)}`, 0, 0)
        + lane(finished(dl.dup.status), 'Duplicates in Downloads', dl.dup.status === 'hashing' ? `${fmt(dl.dup.done)} of ${fmt(dl.dup.total)} compared` : finished(dl.dup.status) ? `${plural(dl.dup.sets, 'set')} found` : 'Waiting for the file list', dl.dup.done, dl.dup.total) : '') + '</div></div>');
  } else if (o.smart) {
    paint($('#ovSmart'), `<div class="card smart"><div class="lead"><h2>${safeB ? `${fmt(safeB)} can go without losing anything` : 'Nothing safe is left to clean'}</h2><p>Checked ${num(st.scan.total)} cleanup locations, ${nfiles(o.map.files)} on ${esc((o.smart.roots || []).map(baseOf).join(', '))}${dl ? ' and your Downloads folder' : ''}. Last scan: ${esc(when(o.smart.started))}.</p>${chooser}</div><div class="go">${safeB ? `<button class="btn primary lg" data-act="goSafe">Review safe items</button>` : ''}<button class="btn ${safeB ? '' : 'primary lg'}" data-act="smart">Scan again</button></div></div>`);
  } else {
    paint($('#ovSmart'), `<div class="card smart"><div class="lead"><h2>Find out what fills this PC</h2><p>A smart scan checks three things at the same time: known caches and leftovers, every folder on the drives you choose, and your Downloads folder with its duplicates. It only reads. You decide what goes.</p>${chooser}</div><div class="go"><button class="btn primary lg" data-act="smart">Start smart scan</button></div></div>`);
  }
  // what was found
  const card = (act, arg, icon, title, v, text) => `<button class="fcard" data-act="${act}" data-arg="${esc(arg)}"><span class="fh">${ic(icon)}${esc(title)}</span><span class="fv">${v}</span><small>${esc(text)}</small></button>`;
  const review = st.items.filter(i => i.risk !== 'safe' && i.size > 0 && !i.never), cards = [];
  if (!st.scan.running) {
    if (safeB) cards.push(card('goSafe', '', 'check', 'Safe to clean', fmt(safeB), `${plural(safe.length, 'item')}: caches and leftovers that apps rebuild by themselves.`));
    if (review.length) cards.push(card('goReview', '', 'warn', 'Needs your decision', fmt(sum(review, i => i.size)), `${plural(review.length, 'item')} that cost time or data to bring back. Read the note on each.`));
  }
  if (!busyMap) for (const x of o.map.insights || []) cards.push(card('ovInsight', x.id, INS_ICON[x.id] || 'info', x.name, x.id === 'empty' ? num(x.count) : (x.id === 'growing' ? '+' : '') + fmt(x.size), x.desc));
  if (dl && finished(dl.dup.status) && dl.dup.sets) cards.push(card('ovDups', dl.id, 'copy', 'Duplicates in Downloads', fmt(dl.dup.wasted), `${plural(dl.dup.sets, 'set')} of identical files.`));
  paint($('#ovFound'), cards.length ? `<div class="found">${cards.join('')}</div>` : '');
  renderTrend(o);
  paint($('#ovDrives'), `<div class="ch">Drives</div>` + o.drives.map(d => { const used = d.total - d.free, low = d.free / d.total < .1; return `<div class="drow2"><div class="dl"><b>${d.letter}: ${esc(d.label || (d.removable ? 'USB drive' : 'Drive'))}${low ? ' <span class="chip data">Low space</span>' : ''}</b><span>${fmt(d.free)} free of ${fmt(d.total)}</span></div><div class="dbar ${low ? 'crit' : ''}"><div class="used" style="width:${used / d.total * 100}%"></div></div><div class="acts" style="margin-top:8px"><button class="btn sm ghost" data-act="mapOnly" data-arg="${esc(d.root)}">Map this drive</button></div></div>`; }).join(''));
  const h = o.history;
  paint($('#ovRecent'), `<div class="ch">Recent cleanups <span class="dimtxt">${h.count ? `${fmt(h.freed)} freed in ${plural(h.count, 'run')}` : ''}</span><span class="sp"></span>${h.count ? '<button class="btn sm ghost" data-act="tab" data-arg="history">Show all</button>' : ''}</div>` + (h.recent.map(histRow).join('') || '<p class="hint">Nothing was cleaned yet.</p>'));
}
Object.assign(ACT, {
  smartRoot: r => { const s = new Set(smartRoots()); if (!s.delete(r)) s.add(r); if (s.size) store.set('smartRoots', [...s]); renderOverview(); },
  smart: async () => { const roots = smartRoots(); if (!await attempt('Scan not started', () => api('/api/smart', { roots }))) return; resetMap(roots); F.full.clear(); F.dups.clear(); F.sel.clear(); if (S.tab !== 'overview') showTab('overview'); await loadOverview(); poll('cleanup', 'map', 'folder', 'dups'); },
  goSafe: () => { S.risk = 'all'; S.q = $('#q').value = ''; S.sel = new Set(safeItems().map(i => i.id)); showTab('cleanup'); renderFrame(); },
  goReview: () => { S.risk = 'caution'; S.q = $('#q').value = ''; if (!S.state.items.some(i => i.risk === 'caution' && i.size > 0)) S.risk = 'data'; showTab('cleanup'); },
  ovInsight: async id => { M.insight = id; M.cat = ''; await showTab('map'); $('#mCatChip').scrollIntoView({ block: 'center' }); },
  ovDups: id => { F.cur = +id; F.view = 'dups'; showTab('folders'); },
  mapOnly: root => { M.roots = new Map([[lc(root), root]]); saveRoots(); showTab('map'); scanMap(); }
});

/* ---------- free space over time ---------- */
const T = { drive: '', table: false, pts: [] };
function renderTrend(o) {
  const el = $('#ovTrend'), letters = Object.keys(o.trend || {}).filter(k => o.trend[k]?.length).sort();
  if (!letters.includes(T.drive)) T.drive = letters.includes(S.state.drive.letter) ? S.state.drive.letter : letters[0] || '';
  const list = (o.trend?.[T.drive] || []).slice(-180), W = Math.max(320, el.clientWidth - 38), H = 190, L = 54, R = 64, TOP = 10, B = 24;
  const tabs = letters.length > 1 ? `<div class="seg">${letters.map(l => `<button class="${l === T.drive ? 'on' : ''}" aria-pressed="${l === T.drive}" data-act="trendDrive" data-arg="${l}">${l}:</button>`).join('')}</div>` : '';
  const head = `<div class="ch">Free space${T.drive ? ` on ${T.drive}:` : ''}<span class="sp"></span>${tabs}${list.length > 1 ? `<button class="btn sm ghost" data-act="trendTable" aria-pressed="${T.table}">${T.table ? 'Show chart' : 'Show table'}</button>` : ''}</div>`;
  T.pts = [];
  if (list.length < 2) { paint(el, head + `<p class="hint">${list.length ? `Today: ${fmt(list[0].free)} free. ` : ''}Reclaim saves one measurement a day when it runs. The chart appears from the second day on.</p>`); return; }
  const day = p => new Date(p.d + 'T12:00'), label = p => day(p).toLocaleDateString([], { day: 'numeric', month: 'short' });
  if (T.table) { paint(el, head + `<div class="mlist scroll" style="max-height:190px">${[...list].reverse().map(p => `<div class="mitem"><span>${esc(day(p).toLocaleDateString([], { dateStyle: 'medium' }))}</span><span>${fmt(p.free)}</span></div>`).join('')}</div>`); return; }
  let lo = Math.min(...list.map(p => p.free)), hi = Math.max(...list.map(p => p.free));
  const raw = Math.max(hi - lo, hi * .02, GB / 2) / 3, pow = 10 ** Math.floor(Math.log10(raw / GB)), step = [1, 2, 5, 10].map(k => k * pow * GB).find(k => k >= raw);
  lo = Math.max(0, Math.floor(lo / step) * step); hi = Math.ceil(hi / step) * step; if (hi === lo) hi += step;
  const t0 = +day(list[0]), t1 = +day(list.at(-1)), x = p => L + (+day(p) - t0) / (t1 - t0) * (W - L - R), y = v => TOP + (hi - v) / (hi - lo) * (H - TOP - B);
  T.pts = list.map(p => ({ x: x(p), y: y(p.free), p }));
  const last = T.pts.at(-1), ticks = []; for (let v = lo; v <= hi + step / 2; v += step) ticks.push(v);
  const tick = v => +(v / GB).toFixed(step < GB ? 1 : 0) + ' GB';
  paint(el, head + `<div class="chart" id="trend"><svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" role="img" aria-label="Free space on ${T.drive}: from ${fmt(list[0].free)} on ${esc(label(list[0]))} to ${fmt(list.at(-1).free)} on ${esc(label(list.at(-1)))}">
    ${ticks.map(v => `<line class="gl" x1="${L}" x2="${W - R}" y1="${y(v).toFixed(1)}" y2="${y(v).toFixed(1)}"/><text x="${L - 8}" y="${(y(v) + 4).toFixed(1)}" text-anchor="end">${tick(v)}</text>`).join('')}
    <text x="${L}" y="${H - 4}">${esc(label(list[0]))}</text><text x="${W - R}" y="${H - 4}" text-anchor="end">${esc(label(list.at(-1)))}</text>
    <path class="ln" d="M${T.pts.map(p => p.x.toFixed(1) + ' ' + p.y.toFixed(1)).join('L')}"/><circle class="pt" cx="${last.x.toFixed(1)}" cy="${last.y.toFixed(1)}" r="4.5"/><text x="${(last.x + 9).toFixed(1)}" y="${(last.y + 4).toFixed(1)}" style="fill:var(--text);font-weight:600">${fmt(last.p.free)}</text>
    <g id="xh" style="display:none"><line class="xh" y1="${TOP}" y2="${H - B}"/><circle class="pt" r="4.5"/></g></svg></div>`);
}
$('#ovTrend').addEventListener('mousemove', e => {
  const c = e.target.closest('.chart'), g = $('#xh'); if (!c || !g || !T.pts.length) return;
  const r = c.getBoundingClientRect(), at = e.clientX - r.left, p = T.pts.reduce((a, b) => Math.abs(b.x - at) < Math.abs(a.x - at) ? b : a);
  g.style.display = ''; g.firstElementChild.setAttribute('x1', p.x); g.firstElementChild.setAttribute('x2', p.x); g.lastElementChild.setAttribute('cx', p.x); g.lastElementChild.setAttribute('cy', p.y);
  showTip(`${fmt(p.p.free)} free\n${new Date(p.p.d + 'T12:00').toLocaleDateString([], { dateStyle: 'medium' })}`, e.clientX, e.clientY);
});
$('#ovTrend').addEventListener('mouseleave', () => { hideTip(); if ($('#xh')) $('#xh').style.display = 'none'; });
ACT.trendDrive = d => { T.drive = d; renderOverview(); };
ACT.trendTable = () => { T.table = !T.table; renderOverview(); };
addEventListener('resize', () => { if (S.tab === 'overview') renderOverview(); });

/* =============================== cleanup =============================== */
const CATS = { 'Windows': 'Temp files, logs, caches and the Recycle Bin', 'Browsers': 'Web caches of every browser profile', 'AI apps': 'Downloaded AI models and model caches', 'Editors': 'VS Code, Cursor and other editors', 'Developer caches': 'Package managers and build tools', 'Android': 'Emulators and Android Studio', 'Apps': 'Other apps on this PC', 'App caches': 'Detected automatically: Electron and Chromium apps', 'Old app versions': 'Previous versions kept by self-updating apps', 'Custom': 'Folders you added in Settings' };
const RISK = { safe: 'Safe', caution: 'Caution', data: 'Deletes data' };
const measuring = i => i.status === 'queued' || i.status === 'scanning', working = i => i.status === 'cleaning' || i.status === 'queued-clean';
const canPick = i => i.size > 0 && !i.never && !measuring(i) && !working(i);
function visibleItems() {
  const q = S.q.trim().toLowerCase();
  return S.state.items.filter(i => (i.size > 0 || measuring(i) || working(i) || i.freed > 0 || i.status === 'error' || i.cat === 'Custom') && (S.risk === 'all' || i.risk === S.risk) && (!q || `${i.name} ${i.note} ${i.cat}`.toLowerCase().includes(q)));
}
function itemStatus(i) {
  const row = (c, t) => `<div class="rstat ${c}">${t}</div>`;
  if (i.status === 'queued-clean') return row('', '<span class="spin"></span>Waiting…');
  if (i.status === 'cleaning') return row('', '<span class="spin"></span>Cleaning…');
  if (i.status === 'cleaned') return row('ok', `${ic('check', 13)}Freed ${fmt(i.freed)}${i.size > MB ? ` <span class="wtxt">${fmt(i.size)} kept: in use or too recent</span>` : ''}`);
  if (i.status === 'needs-admin') return row('wtxt', 'Skipped: needs administrator rights');
  if (i.status === 'error') return row('err', 'Error: ' + esc(i.error));
  return '';
}
function renderCleanup() {
  const st = S.state; if (!st) return;
  const busy = st.scan.running, job = !!st.job?.active, real = st.items.filter(i => i.size > 0);
  countTo($('#sTotal'), sum(real, i => i.size)); countTo($('#sSafe'), sum(real.filter(i => i.risk === 'safe'), i => i.size)); countTo($('#sFreed'), st.freed);
  $('#sTotalSub').textContent = busy ? `Measuring ${st.scan.done} of ${st.scan.total} locations…` : `${plural(real.length, 'item')}, measured in ${secs(st.scan.ms)}`;
  for (const id of [...S.sel]) { const i = st.items.find(x => x.id === id); if (!i || i.never || (i.size <= 0 && !measuring(i))) S.sel.delete(id); }
  const vis = visibleItems(), max = Math.max(1, ...vis.map(i => i.size)), by = {};
  vis.forEach(i => (by[i.cat] ||= []).push(i));
  segOn('riskSeg', S.risk);
  $('#expandAll').textContent = S.closed.size ? 'Expand all' : 'Collapse all';
  let html = '';
  if (!vis.length && !busy) html = S.q || S.risk !== 'all' ? emptyBox('search', 'No matching items', 'Try another filter.') : emptyBox('check', 'All clean', 'Nothing here is worth cleaning right now.');
  for (const c of [...Object.keys(CATS), ...Object.keys(by).filter(k => !CATS[k])]) {
    const list = by[c]?.sort((a, b) => b.size - a.size); if (!list) continue;
    const can = list.filter(canPick), n = can.filter(i => S.sel.has(i.id)).length, closed = S.closed.has(c);
    html += `<section class="group ${closed ? 'closed' : ''}"><div class="ghead" data-act="toggleCat" data-arg="${esc(c)}"><label class="cb ${n && n < can.length ? 'mixed' : ''}"><input type="checkbox" data-chg="cat" data-arg="${esc(c)}" aria-label="Select all in ${esc(c)}" ${n && n === can.length ? 'checked' : ''} ${job || !can.length ? 'disabled' : ''}><span></span></label>
      <div class="gicon">${ic(c, 18)}</div><button class="gtitle" data-act="toggleCat" data-arg="${esc(c)}" aria-expanded="${!closed}"><b>${esc(c)}</b><small>${esc(CATS[c] || '')} · ${plural(list.length, 'item')}${n ? ` · <span class="acc">${n} selected</span>` : ''}</small></button><div class="gsize">${fmt(sum(list, i => i.size))}</div><span class="chev">${ic('down', 18)}</span></div><div class="rows">`;
    for (const i of list) {
      const on = S.sel.has(i.id), m = measuring(i);
      html += `<div class="row ${on ? 'sel' : ''} ${i.never || (i.status === 'cleaned' && i.size <= MB) ? 'dim' : ''}"><label class="cb"><input type="checkbox" data-chg="item" data-arg="${esc(i.id)}" aria-label="Select ${esc(i.name)}" ${on ? 'checked' : ''} ${job || !canPick(i) ? 'disabled' : ''}><span></span></label>
        <div><div class="rname">${esc(i.name)} <span class="chip ${i.risk}">${RISK[i.risk] || ''}</span>${i.never ? '<span class="chip">Never cleaned</span>' : ''}${needsAdmin(i) ? '<span class="chip admin">Needs admin</span>' : ''}${i.running?.length ? `<span class="chip run" title="Close it first for the best result">${esc(i.running.map(p => p.replace(/\.exe$/i, '')).join(', '))} running</span>` : ''}</div><div class="rnote">${esc(i.note)}</div>${itemStatus(i)}</div>
        ${m ? '<div class="skel" style="height:6px"></div><div class="skel"></div>' : `<div class="sbar ${i.risk}"><i style="width:${i.size ? Math.max(2, i.size / max * 100) : 0}%"></i></div><div class="rsize">${fmt(i.size)}</div>`}
        <div class="ricons">${i.cat === 'Custom' ? `<button class="icon-btn" data-act="unCustom" data-arg="${esc(i.id)}" title="Remove this folder from Cleanup" aria-label="Remove ${esc(i.name)} from Cleanup">${ic('x')}</button>` : `<button class="icon-btn ${i.never ? 'acc' : ''}" data-act="never" data-arg="${esc(i.id)}" aria-pressed="${!!i.never}" title="${i.never ? 'Allow cleaning again' : 'Never clean this'}" aria-label="${i.never ? 'Allow cleaning' : 'Never clean'} ${esc(i.name)}">${ic('ban')}</button>`}${i.canOpen ? `<button class="icon-btn" data-act="openItem" data-arg="${esc(i.id)}" title="Show in Explorer" aria-label="Show ${esc(i.name)} in Explorer">${ic('folder')}</button>` : ''}</div></div>`;
    }
    html += '</div></section>';
  }
  paint($('#groups'), html);
  const sel = selItems(), b = sum(sel, i => i.size), risky = sel.filter(i => i.risk === 'data').length, run = sel.filter(i => i.running?.length).length;
  countTo($('#sSel'), b); $('#sSelSub').textContent = sel.length ? plural(sel.length, 'item') : 'Nothing selected';
  $('#stopJob').classList.toggle('hidden', !job); $('#stopJob').disabled = !!st.job?.stopped; $('#stopJob').textContent = st.job?.stopped ? 'Stopping…' : 'Stop';
  paint($('#abBig'), job ? `<span class="spin"></span> Cleaning: ${fmt(st.job.freed)} freed so far` : sel.length ? `${plural(sel.length, 'item')} · ${fmt(b)}` : 'Select items to clean');
  paint($('#abSub'), job ? 'You can keep using your PC. Files in use are skipped.' : sel.length ? [risky ? `<span class="err">${risky === 1 ? '1 deletes data' : risky + ' delete data'}</span>` : '', run ? `<span class="wtxt">${run === 1 ? '1 belongs to a running app' : run + ' belong to running apps'}</span>` : '', `${st.drive.letter}: will have about ${fmt(st.drive.free + b)} free`].filter(Boolean).join(' · ') : '"Select all safe" picks everything that loses no data.');
  $('#cleanBtn').disabled = !sel.length || job || busy;
  renderFrame();
}
async function cleanSelected() {
  const items = selItems().sort((a, b) => b.size - a.size); if (!items.length) return;
  const total = fmt(sum(items, i => i.size)), data = items.filter(i => i.risk === 'data'), run = [...new Set(items.flatMap(i => i.running || []))], adm = items.filter(needsAdmin);
  const body = (run.length ? note('warn', 'Close these apps first for the best result', `${esc(run.join(', '))}. Files in use are skipped, so nothing breaks.`) : '')
    + (data.length ? note('danger', 'This deletes data you can\'t get back', data.map(i => esc(i.name)).join(', ')) : '')
    + (adm.length ? note('info', `${plural(adm.length, 'item')} will be skipped`, 'They need administrator rights. Use "Restart as admin" at the top to include them.') : '')
    + `<div class="mlist scroll">${items.map(i => `<div class="mitem"><span>${esc(i.name)} <span class="chip ${i.risk}">${RISK[i.risk]}</span></span><span>${fmt(i.size)}</span></div>`).join('')}</div>`;
  if (!await ask(`Clean ${total}?`, body, `Clean ${total}`, { danger: !!data.length, ack: data.length ? 'I understand that this data will be deleted' : '' })) return;
  const r = await attempt('Nothing was cleaned', () => api('/api/clean', { ids: items.map(i => i.id) })); if (!r) return;
  if (!r.started) toast('Nothing was cleaned', adm.length === items.length ? 'These items need administrator rights.' : 'Reclaim is still measuring or cleaning. Try again in a moment.', true);
  else { S.sel.clear(); if (r.skipped.length) toast(`${plural(r.skipped.length, 'item')} skipped`, 'They need administrator rights.', true); }
  poll(...r.started ? ['clean'] : []);
}
function jobFinished(job) {
  if (!job) return;
  toast(job.stopped ? 'Cleanup stopped' : 'Cleanup finished', `${fmt(job.freed)} freed`);
  if (job.freed > 0) BG.burst($('#toasts').lastElementChild);
  if (S.tab === 'history') loadHistory();
  if (S.tab === 'overview') S.over = null;
}
Object.assign(ACT, {
  clean: cleanSelected,
  risk: r => { S.risk = r; renderCleanup(); },
  selSafe: () => { safeItems().filter(canPick).forEach(i => S.sel.add(i.id)); renderCleanup(); },
  selNone: () => { S.sel.clear(); renderCleanup(); },
  toggleCat: c => { if (!S.closed.delete(c)) S.closed.add(c); store.set('collapsed', [...S.closed]); renderCleanup(); },
  collapseAll: () => { if (S.closed.size) S.closed.clear(); else Object.keys(CATS).forEach(c => S.closed.add(c)); store.set('collapsed', [...S.closed]); renderCleanup(); },
  never: async (id, el) => { const i = S.state.items.find(x => x.id === id), on = el.dataset.off ? false : !i?.never; if (await attempt('Not saved', () => api('/api/settings/never', { id, on }))) { if (on) S.sel.delete(id); if (dlg.open) openSettings(); poll(); } },
  openItem: id => attempt('Could not open it', () => api('/api/open', { id })),
  unCustom: async id => { if (await attempt('Not removed', () => api('/api/custom/remove', { id }))) { toast('Folder removed', 'The folder itself was not touched.'); if (dlg.open) openSettings(); poll(); } }
});
Object.assign(CHG, {
  item: (_, input) => { const on = input.checked; withRange(input).forEach(id => on ? S.sel.add(id) : S.sel.delete(id)); renderCleanup(); },
  cat: (c, input) => { visibleItems().filter(i => i.cat === c && canPick(i)).forEach(i => input.checked ? S.sel.add(i.id) : S.sel.delete(i.id)); renderCleanup(); }
});
$('#q').oninput = e => { S.q = e.target.value; renderCleanup(); };

/* =============================== startup apps =============================== */
let startup = null;
async function loadStartup() { const r = await attempt('Could not read the startup apps', () => api('/api/startup')); if (r) { startup = r.items || []; renderStartup(); } }
function renderStartup() {
  if (!startup) return;
  const q = $('#stq').value.trim().toLowerCase(), list = startup.filter(x => !q || `${x.name} ${x.command}`.toLowerCase().includes(q));
  $('#stCount').textContent = `${startup.filter(x => x.enabled).length} of ${startup.length} turned on`;
  paint($('#stList'), list.map(x => {
    const locked = x.admin && !isAdmin();
    return `<div class="srow ${x.enabled ? '' : 'off'}"><label class="toggle on-good" title="${locked ? 'Needs administrator rights' : x.enabled ? 'Turn off' : 'Turn on'}"><input type="checkbox" data-chg="startup" data-arg="${esc(x.id)}" aria-label="Start ${esc(x.name)} with Windows" ${x.enabled ? 'checked' : ''} ${locked ? 'disabled' : ''}><span class="tr"></span></label>
      <div class="ftext"><b>${esc(x.name)} ${x.running ? '<span class="chip run">running</span>' : ''} ${x.missing ? '<span class="chip data" title="The program it starts no longer exists">missing file</span>' : ''} ${locked ? '<span class="chip admin">Needs admin</span>' : ''}</b><small title="${esc(x.command)}">${esc(x.command)}</small></div><div><span class="chip">${esc(x.source)}</span></div><div>${x.path && !x.missing ? openBtn(x.path) : ''}</div></div>`;
  }).join('') || `<div class="more">${startup.length ? 'No startup app matches.' : 'No app starts with Windows.'}</div>`);
}
CHG.startup = async (id, input) => {
  const x = startup.find(i => i.id === id), on = input.checked;
  if (await attempt('Not changed', () => api('/api/startup/set', { id, enabled: on }))) { x.enabled = on; toast(x.name, on ? 'Starts with Windows again.' : 'No longer starts with Windows.'); renderStartup(); } else input.checked = !on;
};
$('#stq').oninput = renderStartup;

/* =============================== tools and automatic cleanup =============================== */
let tools = null, sched = null; // sched: what the form shows
const DAYS = { MON: 'Monday', TUE: 'Tuesday', WED: 'Wednesday', THU: 'Thursday', FRI: 'Friday', SAT: 'Saturday', SUN: 'Sunday' };
async function loadTools() {
  if (!tools) paint($('#toolsBody'), '<div class="more"><span class="spin"></span> Checking hibernation, page file and schedule…</div>');
  const r = await attempt('Could not read the tools', () => api('/api/tools')); if (!r) return;
  tools = r.tools;
  if (!sched?.dirty) sched = { ...r.schedule, every: r.schedule.every || 'weekly', day: r.schedule.day || 'SUN', time: r.schedule.time || '12:00', was: r.schedule.on };
  if (S.tab === 'tools') renderTools();
}
function scheduleCard() {
  const s = sched, opt = (v, t, cur) => `<option value="${v}" ${String(cur) === String(v) ? 'selected' : ''}>${t}</option>`;
  const day = s.every === 'weekly' ? `<select class="sel" data-chg="sched" data-arg="day" aria-label="Day">${Object.entries(DAYS).map(([v, t]) => opt(v, t, s.day)).join('')}</select>` : s.every === 'monthly' ? `<select class="sel" data-chg="sched" data-arg="day" aria-label="Day of the month">${Array.from({ length: 28 }, (_, i) => opt(i + 1, 'Day ' + (i + 1), s.day)).join('')}</select>` : '';
  return `<div class="gtitle2">Automatic cleanup</div><div class="card tcard">${s.missing ? note('danger', 'The scheduled cleanup can\'t run', `It starts ${esc(s.exe)}, which no longer exists. Save it again to use this copy of Reclaim.`) : ''}<h4>Clean safe items on a schedule ${s.was ? '<span class="chip safe">On</span>' : '<span class="chip">Off</span>'}</h4><p>Windows Task Scheduler runs Reclaim in the background. It cleans only items marked "Safe", and never the ones you set to "Never clean".</p>
    <div class="toolbar" style="margin:0"><label class="toggle on-good"><input type="checkbox" data-chg="sched" data-arg="on" ${s.on ? 'checked' : ''}><span class="tr"></span>Run automatically</label>${s.on ? `<select class="sel" data-chg="sched" data-arg="every" aria-label="How often">${opt('daily', 'Every day', s.every)}${opt('weekly', 'Every week', s.every)}${opt('monthly', 'Every month', s.every)}</select>${day}<input class="inp" type="time" data-chg="sched" data-arg="time" aria-label="Time" value="${esc(s.time)}" required>` : ''}<span style="flex:1"></span><button class="btn sm primary" data-act="saveSched" ${s.dirty || s.missing ? '' : 'disabled'}>Save</button></div></div>`;
}
function renderTools() {
  const groups = {}; tools.filter(t => !t.hidden).forEach(t => (groups[t.group] ||= []).push(t));
  let html = scheduleCard();
  if (!isAdmin()) html += `<div style="height:14px"></div>` + note('info', 'Some tools need administrator rights', 'Use "Restart as admin" at the top. Reclaim restarts and this page reloads.', 'shield');
  for (const [g, list] of Object.entries(groups)) html += `<div class="gtitle2">${esc(g)}</div><div class="tgrid">` + list.map(t => {
    const run = t.status === 'running', locked = t.admin && !isAdmin();
    return `<div class="card tcard"><h4>${esc(t.name)}${t.admin ? ' <span class="chip admin">Admin</span>' : ''}${t.risk === 'caution' ? ' <span class="chip caution">Caution</span>' : ''}${t.detail ? ` <span class="chip">${esc(t.detail)}</span>` : ''}</h4><p>${esc(t.desc)}</p>
      <div class="tf"><span class="dimtxt">${run ? `<span class="spin"></span> Running for ${t.secs}s` : t.status === 'done' ? `<span class="ok">Finished in ${t.secs}s</span>` : t.status === 'error' ? '<span class="err">Finished with an error</span>' : ''}</span>${t.action === 'info' ? '' : `<button class="btn sm ${t.risk === 'caution' || t.action === 'open' ? '' : 'primary'}" data-act="tool" data-arg="${esc(t.id)}" ${locked || run ? 'disabled' : ''}>${esc(t.button)}</button>`}</div>${t.output ? `<pre tabindex="0">${esc(t.output)}</pre>` : ''}</div>`;
  }).join('') + '</div>';
  paint($('#toolsBody'), html);
}
CHG.sched = (k, el) => {
  sched[k] = el.type === 'checkbox' ? el.checked : el.value; sched.dirty = true;
  if (k === 'every') sched.day = sched.every === 'monthly' ? '1' : 'SUN';
  renderTools();
};
ACT.saveSched = async () => {
  const { on, every, day, time } = sched;
  if (!await attempt('Schedule not saved', () => api('/api/schedule', { on, every, day: every === 'daily' ? '' : String(day), time }))) return;
  toast(on ? 'Automatic cleanup is on' : 'Automatic cleanup is off', on ? `${every === 'daily' ? 'Every day' : every === 'weekly' ? 'Every ' + DAYS[day] : `On day ${day} of every month`} at ${time}.` : 'The scheduled task was removed.');
  sched = null; loadTools();
};
ACT.tool = async id => {
  const t = tools.find(x => x.id === id);
  if (t.action !== 'open' && !await ask(`${esc(t.name)}?`, `<p class="hint">${esc(t.desc)}</p>`, esc(t.button), { danger: t.risk === 'caution' })) return;
  if (await attempt(t.name, () => api('/api/tools/run', { id }))) { if (t.action === 'open') toast(t.name, 'Opened in Windows.'); loadTools(); poll('tool'); }
};

/* =============================== history =============================== */
const SOURCE = { app: 'Cleanup', cli: 'Command line', schedule: 'Scheduled', folders: 'Folders', search: 'Search', map: 'Space map' };
const H = { view: 'runs', runs: null, audit: null };
function histRow(x) {
  const items = x.items || [], del = x.action === 'delete' || x.action === 'recycle';
  return `<div class="hitem"><div class="fdate">${esc(when(x.date))}<br><span class="chip">${SOURCE[x.source] || 'Cleanup'}</span></div><div class="hnames">${items.slice(0, 6).map(i => `<span title="${esc(i.name)}">${esc(del ? baseOf(i.name) : i.name)}</span>`).join(', ')}${items.length > 6 || x.more ? ` and ${num(items.length - Math.min(6, items.length) + (x.more || 0))} more` : ''}<small>${x.action === 'recycle' ? 'Moved to the Recycle Bin' : x.action === 'delete' ? 'Deleted permanently' : 'Cleaned'}: ${plural(items.length + (x.more || 0), 'item')} in ${x.seconds}s${x.failed ? `, <span class="err">${num(x.failed)} failed</span>` : ''}</small></div><div class="hbig">${fmt(x.freed)}</div></div>`;
}
async function loadHistory() {
  await attempt('Could not read the history', async () => {
    if (H.view === 'runs' || !H.runs) H.runs = (await api('/api/history')).items || [];
    if (H.view === 'audit') H.audit = (await api('/api/audit?q=' + encodeURIComponent($('#hq').value.trim()))).items || [];
  });
  if (S.tab === 'history') renderHistory();
}
function renderHistory() {
  const h = H.runs || [], real = h.filter(x => x.action !== 'recycle'), bin = h.filter(x => x.action === 'recycle');
  paint($('#hStats'), stat('Freed in total', fmt(sum(real, x => x.freed)), `${plural(real.length, 'cleanup or permanent delete', 'cleanups and permanent deletes')}`, 'hl') + stat('Moved to the Recycle Bin', fmt(sum(bin, x => x.freed)), plural(bin.length, 'time')) + stat('Last run', h[0] ? ago(h[0].date) : 'Never', h[0] ? when(h[0].date) : ''));
  segOn('hSeg', H.view);
  if (H.view === 'runs') {
    const q = $('#hq').value.trim().toLowerCase(), list = h.filter(x => !q || `${SOURCE[x.source] || ''} ${(x.items || []).map(i => i.name).join(' ')}`.toLowerCase().includes(q));
    paint($('#hList'), list.map(histRow).join('') || `<div class="more">${h.length ? 'Nothing matches.' : 'No cleanups yet. They will appear here.'}</div>`);
    return;
  }
  paint($('#hList'), `<div class="arow th"><span>Time</span><span>From</span><span>Action</span><span>Target</span><span class="r">Size</span></div>` + (H.audit || []).map(e => `<div class="arow"><span class="dimtxt">${esc(when(e.time))}</span><span>${esc(e.source)}</span><span class="${e.ok ? '' : 'err'}">${esc(e.action)}</span><div class="ftext"><span title="${esc(e.target)}" style="overflow-wrap:anywhere">${esc(e.target)}</span>${e.error ? `<small class="err" title="${esc(e.error)}">${esc(e.error)}</small>` : ''}</div><span class="r">${e.size ? fmt(e.size) : ''}</span></div>`).join('') + (H.audit?.length >= 500 ? '<div class="more">The newest 500 entries. Export the list to get all of them.</div>' : H.audit?.length ? '' : '<div class="more">Nothing here yet. Every delete, cleanup and changed setting is logged on this PC only.</div>'));
}
ACT.hView = v => { H.view = v; loadHistory(); };
ACT.hExport = () => ACT.export(H.view === 'audit' ? 'audit' : 'history');
let hTimer; $('#hq').oninput = () => { clearTimeout(hTimer); if (H.view === 'runs') renderHistory(); else hTimer = setTimeout(loadHistory, 250); };

/* =============================== export =============================== */
let exporting = null;
ACT.export = (what, _el, _e, id = 0) => { exporting = { what, id }; modal('Export this list', '<p class="hint">The file holds the whole list, not only the rows on screen.</p>', '<button class="btn ghost" data-act="close">Cancel</button><button class="btn" data-act="exportAs" data-arg="json">JSON</button><button class="btn primary" data-act="exportAs" data-arg="csv">CSV (Excel)</button>'); };
ACT.exportAs = format => attempt('Not exported', async () => {
  closeModal();
  const r = await fetch('/api/export?' + new URLSearchParams({ ...exporting, format }), { headers: { 'X-Token': TOKEN } });
  if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || 'HTTP ' + r.status);
  const a = document.createElement('a'), name = /filename="([^"]+)"/.exec(r.headers.get('Content-Disposition') || '')?.[1] || 'reclaim.' + format;
  a.href = URL.createObjectURL(await r.blob()); a.download = name; a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 10000);
  toast('Exported', name);
});

/* =============================== settings =============================== */
const SPEEDS = { gentle: ['Gentle', 'Scans slower and leaves the disk free for your other work.'], balanced: ['Balanced', 'Fast, and the PC stays responsive. Recommended.'], max: ['Maximum', 'As fast as the disk allows. Best for SSDs when you are not doing anything else.'] };
async function openSettings() {
  const s = await attempt('Could not read the settings', () => api('/api/settings')); if (!s) return;
  const info = S.info, at = dlg.open ? dlg.querySelector('.body').scrollTop : 0, names = new Map((S.state?.items || []).map(i => [i.id, i.name]));
  const list = (rows, none) => `<div class="mlist">${rows.join('') || `<div class="mitem"><span class="dimtxt">${none}</span><span></span></div>`}</div>`;
  const seg = (act, cur, opts) => `<div class="seg">${Object.entries(opts).map(([v, t]) => `<button data-act="${act}" data-arg="${v}" class="${cur === v ? 'on' : ''}" aria-pressed="${cur === v}">${t}</button>`).join('')}</div>`;
  const speed = SPEEDS[s.speed] ? s.speed : 'balanced';
  modal('Settings', `<div class="gtitle2">Appearance</div><div class="toolbar">${seg('theme', PREF.theme, { auto: 'Like Windows', dark: 'Dark', light: 'Light' })}<label class="toggle on-accent"><input type="checkbox" data-chg="motion" ${PREF.motion ? 'checked' : ''}><span class="tr"></span>Animations</label></div>
    <div class="gtitle2">Scan speed</div>${seg('speed', speed, Object.fromEntries(Object.entries(SPEEDS).map(([k, v]) => [k, v[0]])))}<p class="hint" style="margin-top:8px">${SPEEDS[speed][1]}</p>
    <div class="gtitle2">Protected folders</div><p class="hint">Reclaim never deletes anything in these folders, on any page and from the command line. Windows, program and profile folders are always protected.</p>
    ${list((s.protect || []).map(p => `<div class="mitem"><span title="${esc(p)}">${esc(p)}</span><span><button class="btn sm ghost" data-act="unprotect" data-arg="${esc(p)}">Remove</button></span></div>`), 'None added')}<div class="toolbar"><button class="btn sm" data-act="protect">${ic('lock', 14)}Protect a folder</button></div>
    <div class="gtitle2">Your own cleanup folders</div><p class="hint">Folders you empty regularly, such as screen recordings or exports. They appear in Cleanup under "Custom".</p>
    ${list((s.custom || []).map(c => `<div class="mitem"><span title="${esc(c.path)}">${esc(c.name)}<small>${esc(c.path)}${c.days ? ` · older than ${c.days} days` : ''}</small></span><span><button class="btn sm ghost" data-act="unCustom" data-arg="${esc(c.id)}">Remove</button></span></div>`), 'None added')}
    <div class="toolbar"><input class="inp" id="cPath" placeholder="Folder path" aria-label="Folder path" style="flex:1;min-width:160px"><button class="btn sm" data-act="customPick">Browse…</button><select class="sel" id="cDays" aria-label="What to clean"><option value="0">Everything inside</option><option value="7">Older than 7 days</option><option value="30">Older than 30 days</option><option value="90">Older than 90 days</option></select><button class="btn sm primary" data-act="customAdd">Add</button></div>
    <div class="gtitle2">Never cleaned</div>${list((s.never || []).map(id => `<div class="mitem"><span>${esc(names.get(id) || id)}</span><span><button class="btn sm ghost" data-act="never" data-arg="${esc(id)}" data-off="1">Allow again</button></span></div>`), 'Nothing. Use the "Never clean this" button on any cleanup item.')}
    <div class="gtitle2">About</div><div class="mlist"><div class="mitem"><span>Version</span><span>${esc(info.version)}</span></div><div class="mitem"><span>History, settings and audit log</span><span><button class="btn sm ghost" data-act="open" data-arg="${esc(info.dataDir)}">Open folder</button></span></div><div class="mitem"><span>License</span><span>GPL-3.0</span></div></div>
    <div class="toolbar"><button class="btn sm" data-act="update">Check for updates</button><a class="btn sm ghost" href="https://github.com/${esc(info.repo)}" target="_blank" rel="noopener">GitHub page</a><span class="dimtxt" id="upd"></span></div>`);
  dlg.querySelector('.body').scrollTop = at;
}
const saved = async (title, path, body) => { const ok = await attempt(title, () => api(path, body)); if (ok) { if (dlg.open) openSettings(); poll(); } return ok; };
Object.assign(ACT, {
  settings: openSettings,
  theme: t => { PREF.theme = t; store.set('theme', t); applyPrefs(); if (dlg.open) openSettings(); },
  speed: v => saved('Not saved', '/api/settings/speed', { speed: v }),
  protect: async () => { const p = await pick(); if (p) saved('Not added', '/api/settings/protect/add', { path: p }); },
  unprotect: p => saved('Not removed', '/api/settings/protect/remove', { path: p }),
  customPick: async () => { const p = await pick(); if (p && $('#cPath')) $('#cPath').value = p; },
  customAdd: () => saved('Not added', '/api/custom/add', { path: $('#cPath').value, days: +$('#cDays').value }),
  update: async () => {
    paint($('#upd'), '<span class="spin"></span>');
    const r = await api('/api/update').catch(e => ({ error: e.message })), el = $('#upd'); if (!el) return;
    paint(el, r.error ? esc(r.error) : r.newer ? `<a class="ok" href="${esc(r.url)}" target="_blank" rel="noopener">${esc(r.latest)} is available</a>` : `You have the latest version (${esc(r.latest)}).`);
  },
  rescan: () => {
    const c = fCur(), q = qCur();
    if (S.tab === 'folders' && c) return scanFolder(c.folder);
    if (S.tab === 'map' && M.data?.roots?.length) return scanMap(M.data.roots);
    if (S.tab === 'search' && q) return startSearch(q.req, q.id);
    if (S.tab === 'overview') return ACT.smart();
    if (S.tab !== 'cleanup') return refreshView();
    return attempt('Scan not started', () => api('/api/scan', {})).then(() => setTimeout(poll, 60));
  },
  resetSettings: async () => {
    if (!await ask('Reset the settings?', '<p class="hint">Reclaim starts with new settings. Your protected folders, own cleanup folders and "Never clean" items have to be added again. The damaged file is kept next to the new one as settings.json.bad, in case you want to copy something from it.</p>', 'Reset the settings', { danger: true })) return;
    if (await attempt('Not reset', () => api('/api/settings/reset', {}))) { toast('Settings reset', 'Add your protected folders again in Settings.'); poll(); }
  },
  quit: async () => {
    const n = S.state?.tasks.length;
    if (!await ask('Quit Reclaim?', `<p class="hint">${n ? `${plural(n, 'task')} still running will be stopped. ` : ''}Start Reclaim.exe again at any time.</p>`, 'Quit')) return;
    S.bye = true; await api('/api/shutdown', {}).catch(() => {}); setTimeout(poll, 400);
  },
  elevate: async () => {
    if (!await ask('Restart as administrator?', '<p class="hint">Windows asks for permission, then Reclaim restarts and this page reloads by itself. Open scans are lost. As administrator you can also clean Windows Temp and Windows Update files, change startup apps of all users and run the system tools.</p>', 'Restart as admin')) return;
    if (await attempt('Not restarted', () => api('/api/elevate', {}))) toast('Restarting as administrator', 'This page reloads in a moment.'); // poll() notices the new server
  }
});
CHG.motion = (_, el) => { PREF.motion = el.checked; store.set('motion', PREF.motion); applyPrefs(); };

/* =============================== command palette =============================== */
const pal = $('#palette'), P = { list: [], at: 0 };
function commands() {
  const c = (icon, name, hint, run) => ({ icon, name, hint, run });
  return [
    ...TABS.map(([id, name, icon]) => c(icon, name, 'Open page', () => showTab(id))),
    c('refresh', 'Start smart scan', 'Overview', ACT.smart), c('check', 'Select all safe items', 'Cleanup', ACT.goSafe),
    ...S.drives.map(d => c('map', `Map drive ${d.letter}:`, `${fmt(d.free)} free`, () => ACT.mapOnly(d.root))),
    ...S.places.map(p => c('folder', `Analyze ${p.name}`, p.path, () => { showTab('folders'); scanFolder(p.path); })),
    c('plus', 'Analyze another folder…', 'Folders', () => { showTab('folders'); scanFolder('__pick'); }),
    ...PRESETS.map((p, i) => c(p.ic, `Find: ${p.n}`, 'Search', async () => { await showTab('search'); ACT.preset(i); })),
    ...(tools || []).filter(t => !t.hidden && t.action !== 'info' && (!t.admin || isAdmin())).map(t => c('tool', t.name, 'Tools', () => { showTab('tools'); ACT.tool(t.id); })),
    c('activity', 'Show activity', 'What is running', () => { if (!S.act) setTimeout(ACT.activity); }), c('gear', 'Settings', '', openSettings),
    c('sun', 'Use the light theme', '', () => ACT.theme('light')), c('sun', 'Use the dark theme', '', () => ACT.theme('dark')),
    c('download', 'Export the cleanup list', '', () => ACT.export('cleanup')), c('download', 'Export the audit log', '', () => ACT.export('audit')),
    ...(isAdmin() || S.info.demo ? [] : [c('shield', 'Restart as administrator', '', ACT.elevate)]), c('power', 'Quit Reclaim', '', ACT.quit)
  ];
}
function renderPalette() {
  const words = $('#palQ').value.toLowerCase().split(/\s+/).filter(Boolean);
  P.list = P.all.filter(x => words.every(w => `${x.name} ${x.hint}`.toLowerCase().includes(w)));
  P.at = Math.max(0, Math.min(P.at, P.list.length - 1));
  paint($('#palList'), P.list.map((x, i) => `<button class="pal ${i === P.at ? 'on' : ''}" id="pal-${i}" role="option" aria-selected="${i === P.at}" tabindex="-1" data-act="run" data-arg="${i}">${ic(x.icon)}<span>${esc(x.name)}</span><small>${esc(x.hint)}</small></button>`).join('') || '<div class="more">No command matches.</div>');
  $('#palQ').setAttribute('aria-activedescendant', P.list.length ? 'pal-' + P.at : '');
  $('#pal-' + P.at)?.scrollIntoView({ block: 'nearest' });
}
ACT.palette = () => { if (pal.open || dlg.open) return; P.all = commands(); P.at = 0; $('#palQ').value = ''; pal.showModal(); renderPalette(); $('#palQ').focus(); };
ACT.run = i => { const x = P.list[i]; if (!x) return; pal.close(); x.run(); };
$('#palQ').oninput = () => { P.at = 0; renderPalette(); };
$('#palQ').onkeydown = e => {
  const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
  if (step && P.list.length) { e.preventDefault(); P.at = (P.at + step + P.list.length) % P.list.length; renderPalette(); } else if (e.key === 'Enter') { e.preventDefault(); ACT.run(P.at); }
};
pal.addEventListener('click', e => { if (e.target === pal) pal.close(); });
document.addEventListener('keydown', e => {
  if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'k') { e.preventDefault(); if (pal.open) pal.close(); else ACT.palette(); return; }
  if (e.key === 'Escape' && S.act && !dlg.open && !pal.open) { ACT.activity(); return; }
  if (e.key === '/' && !e.target.closest('input, textarea, select') && !dlg.open && !pal.open) { const f = $(`#v-${S.tab} [data-filter]`) || (S.tab === 'search' ? $('#sq') : null); if (f?.offsetParent) { e.preventDefault(); f.focus(); f.select(); } }
});

/* =============================== start =============================== */
(async () => {
  S.info = await api('/api/info').catch(() => ({ version: '', repo: '', dataDir: '' }));
  $('#verLine').textContent = S.info.demo ? 'Demo mode' : /^\d/.test(S.info.version) ? 'v' + S.info.version : S.info.version;
  paint($('#footVer'), S.info.repo ? `<a href="https://github.com/${esc(S.info.repo)}" target="_blank" rel="noopener">Reclaim ${esc(S.info.version)}</a>, GPL-3.0` : '');
  const first = location.hash.slice(1);
  if (first === 'map') history.replaceState({ mp: '', d: 0 }, '', '#map');
  await poll();
  showTab(LOAD[first] ? first : 'overview', false);
})();
