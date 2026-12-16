// Reclaim, everything that shows your files: Space map, Folders, Search, and deleting.
'use strict';

/* =============================== deleting =============================== */
// items: {path, name, size, dir, empty}. Every path is checked again by the server.
function outermost(items) { // an item inside a selected folder goes with it
  const dirs = new Set(items.filter(x => x.dir).map(x => lc(x.path).replace(/\\$/, '')));
  return dirs.size ? items.filter(x => !coveredBy(x.path, dirs, false)) : items;
}
function deleteBar(ids, sel) {
  const [big, sub, btn, perm] = ids.map($), b = sum(sel, x => x.size || 0), p = perm.checked;
  paint(big, S.deleting ? `<span class="spin"></span> ${S.deleting === 'check' ? 'Checking…' : 'Deleting…'}` : sel.length ? `${num(sel.length)} selected · ${fmt(b)}` : 'Select files or folders');
  sub.textContent = p ? 'Deletes for good: the space is free right away. This cannot be undone.' : 'Goes to the Recycle Bin: you can restore it. The space is free after you empty the bin.';
  btn.disabled = !sel.length || S.deleting;
  btn.textContent = p ? `Delete ${sel.length ? fmt(b) + ' ' : ''}permanently` : 'Move to Recycle Bin';
  btn.className = 'btn ' + (p ? 'danger' : 'primary');
}
function cloudNote(now, perm) { // files in OneDrive are deleted everywhere, not only here
  if (!now?.oneDrive && !now?.online) return '';
  const only = now.online ? `${plural(now.online, 'file')} (${fmt(now.onlineBytes)}) ${now.online === 1 ? 'is' : 'are'} online only: deleting frees no space on this PC. ` : '';
  return note('warn', now.oneDrive ? 'These items are in OneDrive' : 'Some of these files are only in the cloud', `Deleting them here also deletes them from the cloud and from your other devices. ${only}${now.online && !perm ? 'Online-only files may not be in the Recycle Bin of this PC. ' : ''}${now.oneDrive ? 'OneDrive keeps deleted files for a limited time in the recycle bin on onedrive.com.' : ''}`);
}
async function deleteItems(items, perm, scope, source, extra = {}) {
  const list = [...outermost(items)].sort((a, b) => b.size - a.size);
  if (!list.length || S.deleting) return null;
  // Look again before asking: the lists may be old, and online-only files count as 0 B.
  S.deleting = 'check'; refreshView();
  const now = await api('/api/delete/check', { paths: list.map(x => x.path) }).catch(() => null);
  S.deleting = false; refreshView();
  const total = now && !now.cut ? now.bytes : sum(list, x => x.size || 0);
  const body = (perm ? note('danger', 'This cannot be undone', 'These items skip the Recycle Bin.') : now?.online ? '' : note('info', 'You can restore them from the Recycle Bin', 'To really free the space, empty the bin afterwards (it is in Cleanup), or turn on "Delete permanently".'))
    + cloudNote(now, perm) + (extra.warn || '')
    + (!perm && (total >= 4 * GB || list.some(x => x.size >= 4 * GB)) ? note('warn', 'Some items may be too big for the Recycle Bin', 'Windows then asks whether to delete them for good. That question can open behind your browser window.') : '')
    + `<div class="mlist scroll">${list.slice(0, 200).map(x => `<div class="mitem"><span title="${esc(x.path)}">${esc(x.name || baseOf(x.path))}${x.dir ? ' <span class="chip">folder</span>' : ''}<small>${esc(parentOf(x.path))}</small></span><span>${x.empty ? 'empty' : fmt(x.size)}</span></div>`).join('')}${list.length > 200 ? `<div class="mitem"><span>and ${num(list.length - 200)} more</span><span></span></div>` : ''}</div>`;
  const title = `${perm ? 'Permanently delete' : 'Move to the Recycle Bin'}: ${plural(list.length, 'item')} (${fmt(total)})`;
  if (!await ask(title, body, perm ? 'Delete permanently' : 'Move to Recycle Bin', { danger: perm, ack: extra.ack })) return null;
  S.deleting = true; refreshView(); setTimeout(poll, 300);
  const r = await attempt('Nothing was deleted', () => api('/api/delete', { paths: list.map(x => x.path), sizes: list.map(x => Math.round(x.size || 0)), empty: list.filter(x => x.empty).map(x => x.path), permanent: perm, source, ...scope }));
  S.deleting = false;
  if (!r) { refreshView(); return null; }
  const size = new Map(list.map(x => [x.path, x.size || 0])), ok = r.results.filter(x => x.ok), bad = r.results.filter(x => !x.ok);
  if (ok.length) toast(`${perm ? 'Deleted' : 'Moved to the Recycle Bin'}: ${plural(ok.length, 'item')}`, fmt(perm ? sum(ok, x => x.freed || 0) : ok.length === list.length ? total : sum(ok, x => size.get(x.path) || 0)) + (perm ? ' freed' : ' can be freed by emptying the bin'));
  if (bad.length) toast(bad.every(x => x.partial) ? `${plural(bad.length, 'folder')} only partly deleted` : `${plural(bad.length, 'item')} could not be deleted`, `${baseOf(bad[0].path)}: ${bad[0].error}${bad.length > 1 ? ` (and ${bad.length - 1} more)` : ''}`, true);
  if (ok.length && perm) BG.burst($('#toasts').lastElementChild);
  // The server took the deleted items out of all open results: read them again.
  F.full.clear(); F.dups.clear(); Q.res.clear();
  const gone = new Set(ok.map(x => lc(x.path)));
  for (const m of [M.sel, ...F.sel.values(), ...Q.sel.values()]) for (const k of [...m.keys()]) if (coveredBy(k, gone)) m.delete(k);
  refreshView(); poll();
  return gone;
}

/* =============================== space map =============================== */
const M = { path: '', sort: 'total', view: store.get('mapView', 'list'), data: null, seq: 0, d: 0, deep: false, cat: '', insight: '', tray: false,
  sel: new Map(),  // lower-case path -> {path, name, size, dir, empty}: kept while you move between folders
  rows: new Map(), // what the current view can select
  roots: new Map((store.get('mapRoots', []) || []).map(p => [lc(p), p])), extra: store.get('mapExtra', []) || [] };
const INS_ICON = { dev: 'code', installers: 'disc', huge: 'big', old: 'clock', growing: 'grow', empty: 'dashed' };
const mapKey = it => lc(it.path).replace(/\\$/, '');

async function loadMap(path) {
  if (path !== undefined) M.path = path;
  const seq = ++M.seq, q = new URLSearchParams({ path: M.path });
  if (M.deep) q.set('deep', 1);
  if (M.cat) q.set('cat', M.cat);
  if (M.insight) q.set('insight', M.insight);
  if (M.view === 'tree') q.set('tree', 1);
  const d = await api('/api/map?' + q);
  if (seq !== M.seq) return; // a newer request is on its way
  M.data = d;
  if (d.node) M.path = d.node.path;
  if (S.tab === 'map') renderMap();
}
const reloadMap = path => attempt('Could not read the map', () => loadMap(path));
// Opening a folder adds a browser history entry, so Back (button, Alt+←, mouse) works.
function mapNav(path) {
  if (lc(path) === lc(M.data?.node ? M.data.node.path : M.path)) return;
  M.d++; history.pushState({ mp: path, d: M.d }, '', '#map'); hideTip();
  reloadMap(path);
  const y = $('#crumbs').getBoundingClientRect().top + scrollY - 84;
  if (scrollY > y) scrollTo({ top: y, behavior: still() ? 'auto' : 'smooth' });
}
const mapUp = () => { const c = M.data?.crumbs || []; if (c.length > 1) mapNav(c[c.length - 2].path); };
Object.assign(ACT, { mapNav, mapUp, mapBack: () => { if (M.d > 0) history.back(); } });
addEventListener('popstate', e => { if (location.hash === '#map' && e.state && 'mp' in e.state) { M.d = e.state.d || 0; reloadMap(e.state.mp); } });

const mapRootList = () => [...M.roots.values()];
const saveRoots = () => { store.set('mapRoots', mapRootList()); renderMapRoots(); };
function renderMapRoots() {
  if (!S.drives.length) return;
  if (!M.roots.size) { const sys = S.drives.find(d => d.system) || S.drives[0]; M.roots.set(lc(sys.root), sys.root); }
  const chip = (path, label, sub, icon) => `<button class="pchip ${M.roots.has(lc(path)) ? 'on' : ''}" aria-pressed="${M.roots.has(lc(path))}" data-act="mapRoot" data-arg="${esc(path)}" title="${esc(path)}">${ic(icon, 15)}${esc(label)}${sub ? ` <small>${sub}</small>` : ''}</button>`;
  const known = new Set([...S.drives.map(d => lc(d.root)), ...S.places.map(p => lc(p.path))]);
  paint($('#mapDrives'), '<span class="mgl">Drives</span>' + S.drives.map(d => chip(d.root, `${d.letter}: ${d.label || (d.removable ? 'USB drive' : 'Drive')}`, `${fmt(d.total - d.free)} used · ${fmt(d.free)} free`, 'drive')).join('')
    + '<span class="mgl">Folders</span>' + S.places.map(p => chip(p.path, p.name, '', 'folder')).join('')
    + M.extra.filter(p => !known.has(lc(p))).map(p => chip(p, baseOf(p), '', 'folder')).join('')
    + `<button class="pchip" data-act="mapRoot" data-arg="__pick">${ic('plus', 14)}Choose folder</button>`);
  const sel = mapRootList(), busy = M.data?.status === 'scanning';
  $('#mapGo').disabled = !sel.length || busy;
  $('#mapGo').textContent = busy ? 'Mapping…' : sel.length === 1 ? `Map ${baseOf(sel[0])}` : sel.length ? `Map ${sel.length} locations` : 'Pick something to map';
  $('#mAllDrives').textContent = S.drives.every(d => M.roots.has(lc(d.root))) ? 'Clear drives' : 'All drives';
  $('#mAllDrives').classList.toggle('hidden', S.drives.length < 2);
}
ACT.mapRoot = async p => {
  if (p === '__pick') { p = await pick(); if (!p) return; M.extra = [p, ...M.extra.filter(x => lc(x) !== lc(p))].slice(0, 6); store.set('mapExtra', M.extra); M.roots.set(lc(p), p); }
  else if (!M.roots.delete(lc(p))) M.roots.set(lc(p), p);
  saveRoots();
};
$('#mapDrives').addEventListener('dblclick', e => {
  const c = e.target.closest('[data-act=mapRoot]'); if (!c || c.dataset.arg === '__pick') return;
  M.roots = new Map([[lc(c.dataset.arg), c.dataset.arg]]); saveRoots(); scanMap();
});
ACT.mapAllDrives = () => { const all = S.drives.every(d => M.roots.has(lc(d.root))); S.drives.forEach(d => all ? M.roots.delete(lc(d.root)) : M.roots.set(lc(d.root), d.root)); saveRoots(); };
ACT.mapGo = () => scanMap();
async function scanMap(roots = mapRootList()) {
  if (!roots.length || !await attempt('Could not start the map', () => api('/api/map/scan', { roots }))) return;
  resetMap(roots);
  if (S.tab === 'map') history.replaceState({ mp: '', d: 0 }, '', '#map');
  renderMap(); poll('map');
}
function resetMap(roots) {
  M.seq++; // an answer about the old map may still be on its way
  Object.assign(M, { path: '', d: 0, cat: '', deep: false, insight: '', tray: false }); M.sel.clear();
  M.data = { status: 'scanning', roots, dirs: 0, files: 0, bytes: 0, elapsed: 0 };
}

// Selection: a selected folder includes everything inside it.
const mCover = p => { const k = coveredBy(p.replace(/\\$/, ''), M.sel, false); return k ? M.sel.get(k) : null; };
function mInside(p) { const pre = lc(p).replace(/\\$/, '') + '\\'; let n = 0, b = 0; for (const [k, v] of M.sel) if (k.startsWith(pre)) { n++; b += v.size; } return [n, b]; }
function mToggle(it, on) {
  const l = mapKey(it);
  if (!on) { M.sel.delete(l); return; }
  if (it.protected || mCover(it.path)) return;
  if (it.dir) for (const k of [...M.sel.keys()]) if (k.startsWith(l + '\\')) M.sel.delete(k); // the folder now covers them
  M.sel.set(l, { path: it.path, name: it.name, size: it.size, dir: it.dir, empty: it.empty });
}
function mCheck(it) { // checkbox cell for a folder or file row
  M.rows.set(it.path, it);
  const anc = mCover(it.path), on = M.sel.has(mapKey(it)) || !!anc, [ni, nb] = on || !it.dir ? [0, 0] : mInside(it.path);
  const t = it.protected ? it.protected : anc ? `Included: "${anc.name}" is selected` : ni ? `${ni} selected inside (${fmt(nb)}). Tick to select the whole folder.` : it.dir ? 'Select this folder and everything in it (Shift-click for a range)' : 'Select this file (Shift-click for a range)';
  return { on, ni, nb, html: `<label class="cb ${ni ? 'mixed' : ''}" title="${esc(t)}"><input type="checkbox" data-chg="msel" data-arg="${esc(it.path)}" aria-label="Select ${esc(it.name)}" ${on ? 'checked' : ''} ${it.protected || anc || S.deleting ? 'disabled' : ''}><span></span></label>` };
}
CHG.msel = (p, input) => { const on = input.checked; withRange(input).forEach(x => { const it = M.rows.get(x); if (it) mToggle(it, on); }); renderMap(); };
CHG.mall = (kind, input) => { for (const it of M.rows.values()) if ((kind === 'big') === !!it.big && !it.protected && !mCover(it.path)) mToggle(it, input.checked); renderMap(); };

const insightCards = (list, on, act) => `<div class="found">${list.map(x => `<button class="fcard ${on === x.id ? 'on' : ''}" data-act="${act}" data-arg="${x.id}" aria-pressed="${on === x.id}"><span class="fh">${ic(INS_ICON[x.id] || 'info')}${esc(x.name)}</span><span class="fv">${x.id === 'empty' ? num(x.count) : x.id === 'growing' ? '+' + fmt(x.size) : fmt(x.size)}</span><small>${x.id === 'empty' ? '' : `${plural(x.count, x.id === 'dev' || x.id === 'growing' ? 'folder' : 'file')}. `}${esc(x.desc)}</small></button>`).join('')}</div>`;

function renderMap() {
  renderMapRoots();
  const d = M.data, scanning = d?.status === 'scanning', has = !!d?.node && !scanning;
  $('#mapMain').classList.toggle('hidden', !has);
  $('#mapEmpty').classList.toggle('hidden', has);
  if (!has) {
    paint($('#mapEmpty'), scanning
      ? emptyBox('map', `Mapping ${esc((d.roots || []).map(baseOf).join(', '))}…`, 'You can use the other pages meanwhile.', `<div class="live"><span><b>${num(d.dirs)}</b> folders</span><span><b>${num(d.files)}</b> files</span><span><b>${fmt(d.bytes)}</b></span><span>${secs(d.elapsed || 0)}</span></div><div class="progress indet"><i></i></div><button class="btn sm" data-act="cancelTask" data-arg="map">Stop and show what was read</button>`)
      : emptyBox('map', 'See where all the space goes', 'Maps every folder by size, shows which file types fill it and what grew in the last 7 days. It also lists what is usually worth deleting: old installers, build leftovers, huge and forgotten files.'));
    return;
  }
  const n = d.node, crumbs = d.crumbs || [], list = M.view === 'list';
  paint($('#mapInsights'), (d.partial ? note('warn', 'This map is not complete', 'The scan was stopped early. Map again for the full picture.') : '') + (d.insights?.length ? `<div class="ch">Worth a look <span class="sp"></span><button class="btn sm ghost" data-act="export" data-arg="insights">${ic('download', 14)}Export</button></div>` + insightCards(d.insights, M.insight, 'insight') : ''));
  $('#mBack').disabled = M.d <= 0; $('#mUp').disabled = crumbs.length <= 1;
  paint($('#crumbs'), crumbs.map((c, i) => `${i ? '<span>›</span>' : ''}<button data-act="mapNav" data-arg="${esc(c.path)}">${esc(i === 0 && c.path ? c.path.replace(/\\$/, '') : c.name)}</button>`).join(''));
  segOn('mapView', M.view); segOn('mapSort', M.sort); segOn('mBigSeg', M.deep ? 1 : 0);
  $('#mapSort').classList.toggle('hidden', !list);

  const st = (k, v, s, c = '') => `<div class="card stat ${c}"><div class="k">${k}</div><div class="v">${v}</div><div class="s" title="${esc(s)}">${esc(s)}</div></div>`;
  paint($('#mapStats'), st('This folder', fmt(n.total), n.path || (d.roots || []).join(' · '), 'hl') + st('Written in the last 7 days', fmt(n.recent), 'New or changed files')
    + st('Files', num(n.files), plural(n.dirs, 'sub-folder')) + st('Scan', secs(d.ms), `${nfiles(d.files)} in ${plural(d.dirs, 'folder')}${d.denied ? ` · ${num(d.denied)} without access` : ''}`));

  // whole-folder selection
  const hereOn = M.sel.has(mapKey(n)), hereAnc = n.path ? mCover(n.path) : null, sh = $('#mSelHere');
  sh.classList.toggle('hidden', !n.path || (!!n.protected && crumbs.length <= 1));
  sh.disabled = !!n.protected || !!hereAnc || S.deleting;
  sh.classList.toggle('primary', hereOn);
  sh.textContent = hereOn ? 'Whole folder selected' : 'Select whole folder';
  sh.title = n.protected || (hereAnc ? `Included: "${hereAnc.name}" is selected` : `Select ${n.path} and everything in it`);
  paint($('#mapTypes'), `<div class="ch">What fills this folder <span class="dimtxt">Click a type to list its biggest files</span></div>${typeBar(d.types || [], M.cat, 'mapCat')}`);

  M.rows = new Map();
  $('#mapTree').classList.toggle('hidden', list); $('#mapList').classList.toggle('hidden', !list);
  if (list) renderMapList(d, n, !!hereAnc || hereOn); else renderTree(d.tree);
  renderBigFiles(d);
  renderDock();
}
function renderMapList(d, n, allCovered) {
  const kids = [...(d.children || [])].sort((a, b) => b[M.sort] - a[M.sort]), own = d.own || 0;
  const max = Math.max(1, ...kids.map(k => k[M.sort]), M.sort === 'total' ? own : 0);
  const free = kids.filter(k => !k.protected), allOn = free.length && free.every(k => M.sel.has(mapKey(k)) || mCover(k.path));
  let html = `<div class="mrow th nodrill"><label class="cb" title="Select every folder shown"><input type="checkbox" data-chg="mall" data-arg="dirs" aria-label="Select every folder shown" ${allOn ? 'checked' : ''} ${!free.length || allCovered || S.deleting ? 'disabled' : ''}><span></span></label><span>Folder</span><span></span><span class="r">Size</span><span class="r">Last 7 days</span><span></span></div>`;
  for (const k of kids) {
    if (M.sort === 'recent' && k.recent <= 0) continue;
    const c = mCheck({ path: k.path, name: k.name, size: k.total, dir: true, protected: k.protected });
    html += `<div class="mrow ${c.on ? 'sel' : ''}" data-act="mapNav" data-arg="${esc(k.path)}">${c.html}
      <div class="fname">${fileIcon('Folder')}<div class="ftext"><b><button class="link" data-act="mapNav" data-arg="${esc(k.path)}">${esc(k.name)}</button></b><small>${nfiles(k.files)}${k.denied ? ' · <span class="wtxt">no access</span>' : ''}${k.protected ? ` · <span title="${esc(k.protected)}">protected</span>` : ''}${c.ni ? ` · <span class="acc">${c.ni} selected inside, ${fmt(c.nb)}</span>` : ''}</small></div></div>
      <div class="mbar"><i style="width:${Math.max(1, k[M.sort] / max * 100)}%"></i>${M.sort === 'total' && k.recent > 0 ? `<b style="width:${k.recent / max * 100}%"></b>` : ''}</div>
      <div class="rsize">${fmt(k.total)}<div class="mpct">${n.total ? (k.total / n.total * 100).toFixed(1) : 0}%</div></div>
      <div class="r ${k.recent > GB ? 'wtxt' : 'dimtxt'}">${k.recent > 0 ? '+' + fmt(k.recent) : '–'}</div>${openBtn(k.path)}</div>`;
  }
  if (own > 0 && M.sort === 'total') html += `<div class="mrow nodrill"><span></span><div class="fname"><div class="ficon">•••</div><div class="ftext"><b>Files directly in this folder</b><small>Not in any sub-folder</small></div></div><div class="mbar"><i style="width:${own / max * 100}%;background:var(--dim)"></i></div><div class="rsize">${fmt(own)}</div><div></div><div></div></div>`;
  if (!kids.length && !own) html += '<div class="more">This folder is empty.</div>';
  else if (M.sort === 'recent' && !kids.some(k => k.recent > 0)) html += '<div class="more">Nothing was written here in the last 7 days.</div>';
  paint($('#mapList'), html);
}
function renderBigFiles(d) {
  const ins = d.insight && (d.insights || []).find(x => x.id === d.insight), big = d.big || [], cat = M.cat ? esc(M.cat) : '';
  $('#mBigSeg').classList.toggle('hidden', !!ins);
  paint($('#mCatChip'), ins ? `<span class="chip">${esc(ins.name)} in the whole map<button class="xbtn" data-act="insight" data-arg="${ins.id}" title="Close this list" aria-label="Close this list">${ic('x', 12)}</button></span>` : cat ? `<span class="chip">Only ${cat}<button class="xbtn" data-act="mapCat" data-arg="${cat}" title="Show every type" aria-label="Show every type">${ic('x', 12)}</button></span>` : '');
  if (!big.length) { paint($('#mapBig'), `<div class="more">No ${cat ? cat.toLowerCase() + ' ' : ''}files of 20 MB or more ${M.deep ? 'anywhere in this folder.' : 'directly in this folder. Try "Biggest anywhere below".'}</div>`); return; }
  const free = big.filter(f => !f.protected), all = free.length && free.every(f => M.sel.has(mapKey(f)) || mCover(f.path));
  let html = `<div class="table"><div class="trow th mb"><label class="cb" title="Select everything shown"><input type="checkbox" data-chg="mall" data-arg="big" aria-label="Select everything shown" ${all ? 'checked' : ''} ${!free.length || S.deleting ? 'disabled' : ''}><span></span></label><span>${ins ? `${esc(ins.name)}${ins.count > big.length ? ` (the ${num(big.length)} biggest of ${num(ins.count)})` : ''}` : M.deep ? 'Biggest files anywhere in this folder' : 'Big files directly in this folder'}</span><span class="r">${ins?.id === 'growing' ? 'Last 7 days' : 'Size'}</span><span>Modified</span><span></span></div>`;
  for (const f of big) {
    const c = mCheck({ path: f.path, name: f.name, size: ins?.id === 'growing' ? f.total || 0 : f.size, dir: !!f.dir, protected: f.protected, empty: ins?.id === 'empty', big: true }), where = parentOf(f.path);
    html += `<div class="trow mb ${c.on ? 'sel' : ''}">${c.html}<div class="fname">${fileIcon(f.dir ? 'Folder' : f.cat)}<div class="ftext"><b title="${esc(f.path)}">${f.dir ? `<button class="link" data-act="mapNav" data-arg="${esc(f.path)}">${esc(f.name)}</button>` : esc(f.name)}</b><small>${ins?.id === 'growing' ? `${fmt(f.total)} in total · ` : ''}${f.note ? `<span class="wtxt">${esc(f.note)}</span> · ` : ''}${f.protected ? esc(f.protected) + ' · ' : ''}${M.deep || ins ? `<button class="link" data-act="mapNav" data-arg="${esc(where)}" title="Open this folder in the map">${esc(where)}</button>` : ''}</small></div></div><div class="rsize">${ins?.id === 'empty' ? 'empty' : (ins?.id === 'growing' ? '+' : '') + fmt(f.size)}</div><div class="fdate">${f.dir ? '' : ago(f.modified)}</div>${openBtn(f.path)}</div>`;
  }
  paint($('#mapBig'), html + '</div>');
}
function renderDock() {
  const sel = [...M.sel.values()];
  $('#mapDock').classList.toggle('hidden', !sel.length && !S.deleting);
  if (!sel.length) M.tray = false;
  deleteBar(['#mBig', '#mSub', '#mDelete', '#mPerm'], sel);
  $('#mShow').textContent = M.tray ? 'Hide list' : 'Show selected';
  $('#mClear').disabled = $('#mShow').disabled = !sel.length || S.deleting;
  $('#mTray').classList.toggle('hidden', !M.tray);
  if (M.tray) paint($('#mTray'), sel.sort((a, b) => b.size - a.size).slice(0, 300).map(x => `<div class="titem"><div class="ftext"><b title="${esc(x.path)}">${esc(x.name)}</b><small><button class="link" data-act="mapNav" data-arg="${esc(parentOf(x.path))}" title="Open its folder">${esc(parentOf(x.path))}</button></small></div><div class="rsize">${fmt(x.size)}</div><button class="xbtn" data-act="mapUnsel" data-arg="${esc(x.path)}" title="Remove from the selection" aria-label="Remove from the selection">${ic('x', 14)}</button></div>`).join(''));
}
Object.assign(ACT, {
  mapCat: c => { M.cat = M.cat === c ? '' : c; M.insight = ''; if (M.cat) M.deep = true; reloadMap(); },
  mapDeep: v => { M.deep = v === '1'; M.insight = ''; reloadMap(); },
  mapView: v => { M.view = v; store.set('mapView', v); reloadMap(); },
  mapSort: v => { M.sort = v; renderMap(); },
  mapSelHere: () => { const n = M.data.node; mToggle({ path: n.path, name: n.name, size: n.total, dir: true }, !M.sel.has(mapKey(n))); renderMap(); },
  mapTray: () => { M.tray = !M.tray; renderDock(); },
  mapClear: () => { M.sel.clear(); renderMap(); },
  mapUnsel: p => { M.sel.delete(mapKey({ path: p })); renderMap(); },
  mapDelete: () => deleteItems([...M.sel.values()], $('#mPerm').checked, { withinAny: M.data?.roots || [] }, 'map'),
  insight: async id => { M.insight = M.insight === id ? '' : id; await reloadMap(); if (M.insight) $('#mCatChip').scrollIntoView({ block: 'center', behavior: still() ? 'auto' : 'smooth' }); }
});
$('#mPerm').onchange = renderDock;
document.addEventListener('keydown', e => {
  // Alt+← is the browser's own Back, which already walks the map history.
  if (S.tab !== 'map' || e.target.closest?.('input,textarea,select') || dlg.open) return;
  if (e.key === 'Backspace') { e.preventDefault(); ACT.mapBack(); } else if (e.altKey && e.key === 'ArrowUp') { e.preventDefault(); mapUp(); }
});

/* ---------- treemap: every rectangle is as large as its share of the space ---------- */
function squarify(items, x, y, w, h, put) { // items sorted by size, biggest first
  let i = 0, left = sum(items, k => k.s);
  while (i < items.length && w > 0 && h > 0 && left > 0) {
    const side = Math.min(w, h), scale = w * h / left;
    let row = 0, n = 0, worst = Infinity;
    for (let j = i; j < items.length; j++) { // add to this strip while the shapes get squarer
      const s = row + items[j].s, thick = s * scale / side, lo = items[j].s * scale / thick, hi = items[i].s * scale / thick;
      const w2 = Math.max(thick / lo, lo / thick, hi / thick, thick / hi);
      if (w2 > worst) break;
      worst = w2; row = s; n++;
    }
    const thick = row * scale / side;
    let at = 0;
    for (let j = i; j < i + n; j++) {
      const len = items[j].s * scale / thick;
      if (w >= h) put(items[j], x, y + at, thick, len); else put(items[j], x + at, y, len, thick);
      at += len;
    }
    if (w >= h) { x += thick; w -= thick; } else { y += thick; h -= thick; }
    left -= row; i += n;
  }
}
function renderTree(tree) {
  const el = $('#mapTree');
  if (!tree) { paint(el, '<div class="more"><span class="spin"></span></div>'); return; }
  const W = el.clientWidth - 2, H = Math.max(340, Math.min(560, innerHeight * .62)) - 2, total = Math.max(1, tree.s);
  let html = '';
  const draw = (n, x, y, w, h, top) => {
    if (!n.k?.length) return;
    squarify(n.k, x, y, w, h, (k, a, b, c, d) => {
      const g = 1; a += g; b += g; c -= 2 * g; d -= 2 * g; // a gap between neighbours
      if (c < 3 || d < 3) return;
      const pos = `left:${a.toFixed(1)}px;top:${b.toFixed(1)}px;width:${c.toFixed(1)}px;height:${d.toFixed(1)}px`;
      if (!k.p) { html += `<div class="o" style="${pos}" data-tip="${esc(`${k.n}\n${fmt(k.s)}`)}"></div>`; return; }
      M.rows.set(k.p, { path: k.p, name: k.n, size: k.s, dir: !!k.d, protected: k.x });
      const on = M.sel.has(mapKey({ path: k.p })) || mCover(k.p), label = c > 44 && d > 16;
      const t = `${k.n}\n${fmt(k.s)} · ${(k.s / total * 100).toFixed(1)}%${k.d ? (k.c ? ' · mostly ' + k.c : '') : ' · ' + (k.c || 'Other')}\n${k.d ? 'Click to open, Ctrl-click to select' : 'Click to select'}${k.x ? '\n' + k.x : ''}`;
      const open = k.d && c > 40 && d > 44 && k.k?.length; // its content is drawn inside
      html += `<div class="${k.d ? 'd' : 'f'} ${k.d && !open && k.c ? 'tint' : ''} ${on ? 'picked' : ''}" style="${pos};--c:${typeVar(k.c)}" data-act="cell" data-arg="${esc(k.p)}" data-tip="${esc(t)}">${label ? `<em>${esc(k.n)}${k.d && c > 110 ? ` <span>${fmt(k.s)}</span>` : ''}</em>` : ''}</div>`;
      if (open) draw(k, a + 3, b + 19, c - 6, d - 22);
    });
  };
  draw(tree, 0, 0, W, H);
  paint(el, `<div class="tm" style="height:${H + 2}px" role="img" aria-label="Treemap of ${esc(M.data.node.path || 'all mapped locations')}. The list view shows the same folders as a table.">${html || '<div class="more" style="position:static">This folder is empty.</div>'}</div>`);
}
ACT.cell = (p, el, e) => {
  const it = M.rows.get(p); if (!it) return;
  if (it.dir && !(e.ctrlKey || e.shiftKey || e.metaKey)) { mapNav(p); return; }
  if (it.protected) { toast('Protected', it.protected, true); return; }
  mToggle(it, !M.sel.has(mapKey(it))); renderMap();
};
let sizeTimer;
addEventListener('resize', () => { clearTimeout(sizeTimer); sizeTimer = setTimeout(() => { if (S.tab === 'map' && M.view === 'tree' && M.data?.tree) renderMap(); }, 150); });

/* =============================== folders =============================== */
const F = { list: [], cur: 0, full: new Map(), dups: new Map(), sel: new Map(), view: 'top', q: '', type: '', age: 0, min: 0, sort: { k: 'size', d: -1 }, limit: 200, keep: store.get('keep', 'new'), dupMin: store.get('dupMin', MB) };
const fCur = () => F.list.find(x => x.id === F.cur);
const fSel = () => { if (!F.sel.has(F.cur)) F.sel.set(F.cur, new Map()); return F.sel.get(F.cur); }; // lower-case path -> path
const finished = s => s === 'done' || s === 'cancelled';
async function loadFolders() {
  F.list = (await api('/api/folders')).folders;
  if (!fCur()) F.cur = F.list.at(-1)?.id || 0;
  const c = fCur();
  if (c && finished(c.status)) {
    const key = c.version + ':' + c.count, old = F.full.get(c.id);
    if (old?.key !== key) { const d = await api(`/api/folder?full=1&id=${c.id}`); if (old && old.d.version !== d.version) F.sel.delete(c.id); F.full.set(c.id, { key, d }); }
    const dk = `${c.version}:${c.dup.min}:${c.dup.ms}:${c.dup.sets}`;
    if (finished(c.dup.status) && F.dups.get(c.id)?.key !== dk) F.dups.set(c.id, { key: dk, g: (await api(`/api/folder?dups=1&id=${c.id}`)).dup.groups || [] });
    if (!finished(c.dup.status)) F.dups.delete(c.id);
  }
  if (S.tab === 'folders') renderFolders();
}
const reloadFolders = () => attempt('Could not read the results', loadFolders);
async function scanFolder(path) {
  if (path === '__pick') { path = await pick(); if (!path) return; }
  const r = await attempt('Could not open the folder', () => api('/api/folder/scan', { path }));
  if (!r) return;
  F.cur = r.ids[0]; F.sel.delete(F.cur); F.type = '';
  if (!S.places.some(p => sameDir(p.path, path)) && !S.drives.some(d => sameDir(d.root, path))) store.set('fdExtra', [path, ...(store.get('fdExtra', []) || []).filter(x => !sameDir(x, path))].slice(0, 5));
  await reloadFolders(); poll('folder');
}
function fdRows(d) {
  const q = F.q.trim().toLowerCase(), cut = F.age ? Date.now() - F.age * DAY : 0, { k, d: dir } = F.sort;
  const val = x => k === 'name' ? x.name.toLowerCase() : k === 'modified' ? +new Date(x.modified) : k === 'cat' ? x.cat : x.size;
  return (F.view === 'files' ? d.files : d.top).filter(x => (!q || lc(x.rel || x.name).includes(q)) && (!F.type || x.cat === F.type) && (!cut || new Date(x.modified) < cut) && x.size >= F.min)
    .sort((a, b) => { const x = val(a), y = val(b); return (x > y ? 1 : x < y ? -1 : 0) * dir; });
}
function fdPicked() { // the selected items with their sizes
  const d = F.full.get(F.cur)?.d, sel = fSel(); if (!d || !sel.size) return [];
  const all = new Map();
  for (const x of [...d.top, ...d.files]) all.set(lc(x.path), x);
  for (const g of F.dups.get(F.cur)?.g || []) for (const f of g.files) if (!all.has(lc(f.path))) all.set(lc(f.path), { ...f, size: g.size });
  return outermost([...sel.keys()].map(k => all.get(k)).filter(Boolean));
}
const keepIndex = files => { // which copy stays: files come newest first
  if (F.keep === 'old') return files.length - 1;
  if (F.keep === 'short') return files.reduce((b, f, i) => f.path.length < files[b].path.length ? i : b, 0);
  return 0;
};
const sortHead = (s, act, k, label, cls = '') => `<button class="${cls}" data-act="${act}" data-arg="${k}">${label}${s.k === k ? (s.d < 0 ? ' ↓' : ' ↑') : ''}</button>`;
const stat = (k, v, s, c = '') => `<div class="card stat ${c}"><div class="k">${esc(k)}</div><div class="v">${v}</div><div class="s" title="${esc(s)}">${esc(s)}</div></div>`;
function stripTab(id, on, label, sub, busy, act, close) {
  return `<div class="stab ${on ? 'on' : ''}"><button data-act="${act}" data-arg="${id}" aria-pressed="${on}" title="${esc(label)}">${busy ? '<span class="spin"></span>' : ''}<span>${esc(label)}</span><small>${esc(sub)}</small></button><button class="xbtn" data-act="${close}" data-arg="${id}" title="Close" aria-label="Close ${esc(label)}">${ic('x', 13)}</button></div>`;
}
function renderPlaces() {
  const open = p => F.list.some(x => sameDir(x.folder, p));
  const chip = (path, label, icon) => `<button class="pchip ${open(path) ? 'on' : ''}" data-act="fdScan" data-arg="${esc(path)}" title="${esc(path)}">${ic(icon, 15)}${esc(label)}</button>`;
  paint($('#fdPlaces'), S.places.map(p => chip(p.path, p.name, 'folder')).join('') + S.drives.map(d => chip(d.root, `${d.letter}: ${d.label || (d.removable ? 'USB drive' : 'Drive')}`, 'drive')).join('')
    + (store.get('fdExtra', []) || []).map(p => chip(p, baseOf(p), 'folder')).join('') + `<button class="pchip" data-act="fdScan" data-arg="__pick">${ic('plus', 14)}Choose folder</button>`);
}
function renderFolders() {
  renderPlaces();
  const c = fCur(), full = F.full.get(F.cur)?.d, has = !!c && finished(c.status) && !!full;
  $('#fdStrip').classList.toggle('hidden', !F.list.length);
  paint($('#fdStrip'), F.list.map(x => { const busy = x.status === 'scanning' || x.dup.status === 'hashing'; return stripTab(x.id, x.id === F.cur, baseOf(x.folder), x.status === 'scanning' ? `${num(x.done)} files` : x.dup.status === 'hashing' ? 'comparing' : fmt(x.total), busy, 'fdTab', 'fdClose'); }).join(''));
  $('#fdMain').classList.toggle('hidden', !has); $('#fdEmpty').classList.toggle('hidden', has);
  if (!has) {
    paint($('#fdEmpty'), c ? emptyBox('folder', `Reading ${esc(c.folder)}…`, 'Start more folders above if you like: they run at the same time.', `<div class="live"><span><b>${num(c.done)}</b> files</span><span><b>${fmt(c.bytes)}</b></span><span>${secs(c.elapsed || 0)}</span></div><div class="progress indet"><i></i></div><button class="btn sm" data-act="cancelTask" data-arg="folder:${c.id}">Stop and show what was read</button>`)
      : emptyBox('folder', 'Analyze any folder', 'Lists everything in it by size, groups files by type and finds duplicate files by content. Pick a folder above.'));
    return;
  }
  const d = full, dup = c.dup, year = Date.now() - 365 * DAY, old = d.top.filter(t => new Date(t.modified) < year), big = d.types[0], groups = F.dups.get(F.cur)?.g;
  paint($('#fdStats'), stat(baseOf(d.folder), fmt(d.total), `${nfiles(d.count)}, read in ${secs(d.ms)}${c.status === 'cancelled' ? ' (stopped early)' : ''}`, 'hl')
    + stat('Older than 1 year', fmt(sum(old, t => t.size)), `${plural(old.length, 'item')} not changed in a year`) + stat('Biggest type', big ? fmt(big.size) : '–', big ? `${big.cat}, ${nfiles(big.count)}` : '')
    + (groups ? stat('Duplicates', fmt(dup.wasted), `${plural(dup.sets, 'set')} of identical files${dup.links ? `, ${num(dup.links)} hard links ignored` : ''}`) : dup.status === 'hashing' ? stat('Duplicates', '<span class="spin"></span>', `${fmt(dup.done)} of ${fmt(dup.total)} compared`) : stat('Duplicates', '–', 'Not checked yet')));
  paint($('#fdTypes'), `<div class="ch">By file type <span class="dimtxt">Click a type to filter</span></div>${typeBar(d.types, F.type, 'fdType')}`);
  segOn('viewSeg', F.view);
  $$('#fdMain > .toolbar .search, #dAge, #dMin').forEach(e => e.classList.toggle('hidden', F.view === 'dups')); // these filter files, not sets
  paint($('#fdList'), F.view === 'dups' ? dupsHtml(dup, groups) : rowsHtml(d));
  deleteBar(['#fdBig', '#fdSub', '#fdDelete', '#perm'], fdPicked());
}
function rowsHtml(d) {
  const list = fdRows(d), rows = list.slice(0, F.limit), max = Math.max(1, ...list.slice(0, 50).map(x => x.size)), sel = fSel();
  let html = `<div class="table" data-range="files"><div class="trow th"><label class="cb"><input type="checkbox" data-chg="fdAll" data-arg="1" aria-label="Select everything shown" ${rows.length && rows.every(x => sel.has(lc(x.path))) ? 'checked' : ''}><span></span></label>${sortHead(F.sort, 'fdSort', 'name', 'Name')}${sortHead(F.sort, 'fdSort', 'cat', 'Type')}${sortHead(F.sort, 'fdSort', 'size', 'Size', 'r')}${sortHead(F.sort, 'fdSort', 'modified', 'Modified')}<span></span></div>`;
  if (!rows.length) html += '<div class="more">Nothing matches these filters.</div>';
  for (const x of rows) {
    const on = sel.has(lc(x.path)), sub = F.view === 'files' ? (x.rel.includes('\\') ? x.rel.slice(0, x.rel.lastIndexOf('\\')) : 'Top level') : x.dir ? nfiles(x.files) : 'File';
    html += `<div class="trow ${on ? 'sel' : ''}"><label class="cb"><input type="checkbox" data-chg="fdSel" data-arg="${esc(x.path)}" aria-label="Select ${esc(x.name)}" ${on ? 'checked' : ''}><span></span></label>
      <div class="fname">${fileIcon(x.dir ? 'Folder' : x.cat)}<div class="ftext"><b title="${esc(x.path)}">${esc(x.name)}</b><small>${esc(sub)}${x.online ? ` · <span class="wtxt">${fmt(x.online)} online only</span>` : ''}</small></div></div><div><span class="chip">${esc(x.cat)}</span></div>
      <div class="fsize"><span>${fmt(x.size)}</span><div class="sbar"><i style="--c:${typeVar(x.cat)};width:${Math.min(100, Math.max(1.5, x.size / max * 100))}%"></i></div></div>
      <div class="fdate" title="${esc(when(x.modified))}">${ago(x.modified)}</div>${openBtn(x.path)}</div>`;
  }
  if (list.length > rows.length) html += `<div class="more"><button class="btn sm" data-act="fdMore">Show ${num(Math.min(200, list.length - rows.length))} more of ${num(list.length - rows.length)}</button></div>`;
  return html + '</div>';
}
const DUP_MIN = [[100 * KB, '100 KB'], [MB, '1 MB'], [10 * MB, '10 MB'], [100 * MB, '100 MB']];
function dupsHtml(dup, groups) {
  const minSel = `<select class="sel" data-chg="dupMin" aria-label="Smallest file to compare">${DUP_MIN.map(([v, t]) => `<option value="${v}" ${F.dupMin === v ? 'selected' : ''}>Files over ${t}</option>`).join('')}</select>`;
  if (dup.status === 'hashing') return emptyBox('copy', 'Comparing files…', `${fmt(dup.done)} of ${fmt(dup.total)} read, ${plural(dup.files, 'candidate')} in this step`, bar(dup.done, dup.total) + `<button class="btn sm" data-act="cancelTask" data-arg="folder:${F.cur}">Stop</button>`);
  if (!groups) return emptyBox('copy', 'Find identical files', 'Compares the content of files, not their names, so only true copies are listed. Hard links are recognised: they share one copy on disk.', `<div class="toolbar" style="justify-content:center">${minSel}<button class="btn primary" data-act="findDups">Find duplicates</button></div>`);
  const head = `<div class="toolbar">${minSel}<button class="btn sm" data-act="findDups">Compare again</button><span style="flex:1"></span><label class="dimtxt">Keep <select class="sel" data-chg="keep"><option value="new" ${F.keep === 'new' ? 'selected' : ''}>the newest copy</option><option value="old" ${F.keep === 'old' ? 'selected' : ''}>the oldest copy</option><option value="short" ${F.keep === 'short' ? 'selected' : ''}>the shortest path</option></select></label><button class="btn sm primary" data-act="autoDups" ${groups.length ? '' : 'disabled'}>Select all other copies</button></div>`;
  const part = dup.status === 'cancelled' ? note('warn', 'The comparison was stopped early', 'Only sets that were fully compared are listed.') : '';
  if (!groups.length) return part + head + emptyBox('check', 'No duplicates found', 'Every file of this size is unique.');
  const sel = fSel();
  return part + head + '<div data-range="dups">' + groups.slice(0, F.limit).map(g => {
    const keep = keepIndex(g.files), all = g.files.every(f => sel.has(lc(f.path)));
    return `<div class="dgroup"><div class="dhead"><b title="${esc(g.files[0].name)}">${esc(g.files[0].name)}</b>${all ? '<span class="chip data">Every copy is selected</span>' : ''}<span class="chip">${g.files.length} copies of ${fmt(g.size)}</span><span class="chip caution">${fmt(g.wasted)} wasted</span></div>`
      + g.files.map((f, i) => { const on = sel.has(lc(f.path)); return `<div class="drow ${on ? 'sel' : ''}"><label class="cb"><input type="checkbox" data-chg="fdSel" data-arg="${esc(f.path)}" aria-label="Select ${esc(f.rel)}" ${on ? 'checked' : ''}><span></span></label><div class="ftext"><b title="${esc(f.path)}">${esc(f.rel)}</b></div><div class="fdate">${ago(f.modified)}</div><div>${i === keep ? '<span class="chip safe">Keep</span>' : ''}</div>${openBtn(f.path)}</div>`; }).join('') + '</div>';
  }).join('') + '</div>' + (groups.length > F.limit ? `<div class="more"><button class="btn sm" data-act="fdMore">Show more of ${num(groups.length - F.limit)} sets</button></div>` : '');
}
const flip = (s, k, up) => ({ k, d: s.k === k ? -s.d : up.includes(k) ? 1 : -1 });
Object.assign(ACT, {
  fdScan: scanFolder,
  fdTab: id => { F.cur = +id; F.limit = 200; reloadFolders(); },
  fdClose: async id => { await attempt('Could not close it', () => api('/api/folder/close', { id: +id })); F.full.delete(+id); F.dups.delete(+id); F.sel.delete(+id); reloadFolders(); },
  fdView: v => { F.view = v; F.limit = 200; renderFolders(); },
  fdType: c => { F.type = F.type === c ? '' : c; if (F.view === 'dups') F.view = 'files'; renderFolders(); },
  fdSort: k => { F.sort = flip(F.sort, k, ['name', 'cat']); renderFolders(); },
  fdMore: () => { F.limit += 200; renderFolders(); },
  fdExport: () => ACT.export(F.view === 'dups' ? 'dups' : 'folder', null, null, F.cur),
  findDups: async () => { if (await attempt('Not started', () => api('/api/folder/dups', { id: F.cur, min: F.dupMin }))) { F.dups.delete(F.cur); F.sel.delete(F.cur); reloadFolders(); poll('dups'); } },
  autoDups: () => { const sel = fSel(); for (const g of F.dups.get(F.cur)?.g || []) { const keep = keepIndex(g.files); g.files.forEach((f, i) => i === keep ? sel.delete(lc(f.path)) : sel.set(lc(f.path), f.path)); } renderFolders(); },
  fdDelete: () => {
    const items = fdPicked(), gone = new Set(items.map(x => lc(x.path))), d = F.full.get(F.cur).d;
    const lost = (F.dups.get(F.cur)?.g || []).filter(g => g.files.every(f => coveredBy(f.path, gone)));
    // For every copy picked, name the ones that stay: the server checks that one is still there.
    const copies = {}, asked = new Map(items.map(x => [lc(x.path), x.path]));
    for (const g of F.dups.get(F.cur)?.g || []) {
      const stay = g.files.filter(f => !coveredBy(f.path, gone)).map(f => f.path);
      if (stay.length) for (const f of g.files) if (asked.has(lc(f.path))) copies[asked.get(lc(f.path))] = stay;
    }
    deleteItems(items, $('#perm').checked, { within: d.folder, copies }, 'folders', lost.length ? { warn: note('danger', `Every copy of ${plural(lost.length, 'file')} is selected`, `No copy of ${lost.slice(0, 3).map(g => esc(g.files[0].name)).join(', ')}${lost.length > 3 ? ' and others' : ''} would be left in this folder.`), ack: 'Delete every copy of these files' } : {});
  }
});
Object.assign(CHG, {
  fdSel: (p, input) => { const on = input.checked, sel = fSel(); withRange(input).forEach(x => on ? sel.set(lc(x), x) : sel.delete(lc(x))); renderFolders(); },
  fdAll: (_, input) => { const sel = fSel(); fdRows(F.full.get(F.cur).d).slice(0, F.limit).forEach(x => input.checked ? sel.set(lc(x.path), x.path) : sel.delete(lc(x.path))); renderFolders(); },
  dupMin: (_, s) => { F.dupMin = +s.value; store.set('dupMin', F.dupMin); },
  keep: (_, s) => {
    F.keep = s.value; store.set('keep', F.keep);
    const sel = fSel(); // the copy now marked "Keep" must not stay ticked
    for (const g of F.dups.get(F.cur)?.g || []) {
      const on = g.files.filter(f => sel.has(lc(f.path))).length, keep = keepIndex(g.files);
      if (on === g.files.length - 1) g.files.forEach((f, i) => i === keep ? sel.delete(lc(f.path)) : sel.set(lc(f.path), f.path));
      else if (on && on < g.files.length) sel.delete(lc(g.files[keep].path));
    }
    renderFolders();
  }
});
$('#dq').oninput = e => { F.q = e.target.value; F.limit = 200; renderFolders(); };
$('#dAge').onchange = e => { F.age = +e.target.value; renderFolders(); };
$('#dMin').onchange = e => { F.min = +e.target.value; renderFolders(); };
$('#perm').onchange = () => renderFolders();

/* =============================== search =============================== */
const DEV_DIRS = ['node_modules', '__pycache__', '.next', '.nuxt', '.parcel-cache', '.turbo', '.pytest_cache', '.mypy_cache', '.ruff_cache', '.dart_tool', '.angular', '.svelte-kit', 'bower_components', '.gradle', '.cxx', '.expo'];
const PRESETS = [
  { n: 'Over 1 GB', ic: 'big', f: { kind: 'files', min: GB } },
  { n: 'Over 100 MB', ic: 'box', f: { kind: 'files', min: 100 * MB } },
  { n: 'Old installers', ic: 'disc', f: { kind: 'files', exts: 'exe, msi, msix, appx, apk, iso, img', age: 'o30', min: MB } },
  { n: 'Videos', ic: 'film', f: { kind: 'files', exts: 'mp4, mkv, avi, mov, webm, wmv, m4v, flv', min: 50 * MB } },
  { n: 'Archives and disk images', ic: 'box', f: { kind: 'files', exts: 'zip, rar, 7z, tar, gz, xz, iso, vhd, vhdx, vmdk', min: 100 * MB } },
  { n: 'Build folders (node_modules…)', ic: 'code', f: { kind: 'folders', names: DEV_DIRS } },
  { n: 'Logs, dumps and temp files', ic: 'text', f: { kind: 'files', exts: 'log, tmp, dmp, mdmp, bak, old, etl, chk', age: 'o7', min: MB } },
  { n: 'Empty folders', ic: 'dashed', f: { kind: 'empty' } },
  { n: 'Changed this week', ic: 'grow', f: { kind: 'files', age: 'n7', min: 50 * MB } }
];
const Q = { list: [], cur: 0, res: new Map(), sel: new Map(), names: null, q: '', sort: { k: 'size', d: -1 }, limit: 300, formFor: -1 };
const qCur = () => Q.list.find(x => x.id === Q.cur);
const qSel = () => { if (!Q.sel.has(Q.cur)) Q.sel.set(Q.cur, new Map()); return Q.sel.get(Q.cur); };
const presetOf = r => PRESETS.findIndex(p => !r.query && p.f.kind === r.kind && (p.f.min || 0) === (r.minSize || 0) && (p.f.exts || '') === (r.exts || []).join(', ') && (p.f.names || []).length === (r.names || []).length && (p.f.age || '0') === ageOf(r));
const ageOf = r => r.olderDays ? 'o' + r.olderDays : r.newerDays ? 'n' + r.newerDays : '0';
const searchLabel = r => { const i = presetOf(r); return i >= 0 ? PRESETS[i].n : r.query || [(r.exts || []).join(', '), r.minSize ? 'over ' + fmt(r.minSize) : ''].filter(Boolean).join(' ') || (r.kind === 'folders' ? 'All folders' : 'All files'); };
function renderPresets() { const on = qCur()?.req ? presetOf(qCur().req) : -1; paint($('#presets'), PRESETS.map((p, i) => `<button class="pchip ${i === on ? 'on' : ''}" data-act="preset" data-arg="${i}">${ic(p.ic, 15)}${esc(p.n)}</button>`).join('')); }
function renderRootOptions() {
  const s = $('#sRoot'), keep = s.value;
  s.innerHTML = (S.drives.length > 1 ? `<option value="__all">All drives (${S.drives.map(d => d.letter + ':').join(' ')})</option>` : '') + S.places.map(p => `<option value="${esc(p.path)}">${esc(p.name)}</option>`).join('') + S.drives.map(d => `<option value="${esc(d.root)}">Whole drive ${esc(d.letter)}: ${esc(d.label)}</option>`).join('') + '<option value="__pick">Choose a folder…</option>';
  setRoot(keep && keep !== '__pick' ? keep : S.places.find(p => p.name === 'User folder')?.path || S.drives[0]?.root || '');
}
function setRoot(p) { const s = $('#sRoot'); if (p && ![...s.options].some(o => o.value === p)) s.add(new Option(p, p), 0); s.value = p; }
$('#sRoot').onchange = async e => { if (e.target.value === '__pick') { const p = await pick(); setRoot(p || S.places.find(x => x.name === 'User folder')?.path || ''); } };
function fillForm(r) { // show what the open search looked for
  if (r.roots?.length > 1 && S.drives.length > 1) $('#sRoot').value = '__all'; else setRoot(r.roots?.[0] || r.root);
  $('#sq').value = r.query || ''; $('#sMode').value = r.mode || 'contains'; $('#sKind').value = r.kind || 'files'; $('#sExt').value = (r.exts || []).join(', '); $('#sSys').checked = !!r.includeSystem;
  const pickOpt = (s, v) => { s.value = [...s.options].some(o => o.value === v) ? v : '0'; };
  pickOpt($('#sMin'), String(r.minSize || 0)); pickOpt($('#sAge'), ageOf(r)); Q.names = r.names?.length ? r.names : null;
}
async function startSearch(req, again = 0) {
  const r = await attempt('Search not started', () => api('/api/search', { id: again, ...req }));
  if (!r) return;
  Q.cur = r.id; Q.formFor = r.id; Q.res.delete(r.id); Q.sel.delete(r.id); Q.limit = 300; Q.q = '';
  await reloadSearches(); poll('search');
}
function formRequest() {
  const root = $('#sRoot').value, age = $('#sAge').value, n = +age.slice(1) || 0;
  return { roots: root === '__all' ? S.drives.map(d => d.root) : [root], query: $('#sq').value, mode: $('#sMode').value, kind: $('#sKind').value, minSize: +$('#sMin').value, exts: $('#sExt').value.split(/[\s,;]+/).filter(Boolean), names: Q.names || [], olderDays: age[0] === 'o' ? n : 0, newerDays: age[0] === 'n' ? n : 0, includeSystem: $('#sSys').checked };
}
$('#sForm').onsubmit = e => { e.preventDefault(); Q.names = null; startSearch(formRequest()); };
ACT.preset = i => {
  const f = PRESETS[i].f; Q.names = f.names || null;
  $('#sq').value = ''; $('#sMode').value = 'contains'; $('#sKind').value = f.kind; $('#sMin').value = String(f.min || 0); $('#sAge').value = f.age || '0'; $('#sExt').value = f.exts || '';
  startSearch(formRequest());
};
async function loadSearches() {
  Q.list = (await api('/api/searches')).searches;
  if (!qCur()) Q.cur = Q.list.at(-1)?.id || 0;
  const c = qCur();
  if (c && finished(c.status) && !Q.res.has(c.id)) Q.res.set(c.id, await api(`/api/search?results=1&limit=5000&id=${c.id}`));
  if (c?.req && Q.formFor !== c.id && S.drives.length) { Q.formFor = c.id; fillForm(c.req); }
  if (S.tab === 'search') renderSearch();
}
const reloadSearches = () => attempt('Could not read the results', loadSearches);
function srRows() {
  const q = Q.q.trim().toLowerCase(), { k, d } = Q.sort, val = x => k === 'name' ? lc(x.name) : k === 'modified' ? +new Date(x.modified) : k === 'cat' ? (x.dir ? 'Folder' : x.cat) : x.size;
  return (Q.res.get(Q.cur)?.results || []).filter(x => !q || lc(x.path).includes(q)).sort((a, b) => { const x = val(a), y = val(b); return (x > y ? 1 : x < y ? -1 : 0) * d; });
}
function renderSearch() {
  renderPresets();
  const c = qCur(), el = $('#srBody');
  $('#srStrip').classList.toggle('hidden', !Q.list.length);
  paint($('#srStrip'), Q.list.map(x => { const busy = !finished(x.status) && x.status !== 'error'; return stripTab(x.id, x.id === Q.cur, searchLabel(x.req), `${(x.req.roots || []).map(baseOf).join(' ')} · ${num(x.matches)}`, busy, 'srTab', 'srClose'); }).join(''));
  if (!c) { paint(el, emptyBox('search', 'Search your whole PC', 'Find huge files, old installers, forgotten videos, empty folders and build leftovers on any drive. Start with a preset above. Several searches can run at the same time.')); return; }
  if (c.status === 'error') { paint(el, emptyBox('warn', 'Search failed', esc(c.error))); return; }
  if (!finished(c.status)) {
    paint(el, emptyBox('search', c.status === 'sizing' ? 'Measuring the matched folders…' : 'Searching…', 'You can start another search meanwhile.', `<div class="live"><span><b>${num(c.dirs)}</b> folders</span><span><b>${num(c.files)}</b> files</span><span><b>${num(c.matches)}</b> matches</span>${c.status === 'sizing' ? `<span><b>${num(c.sized)}</b> of ${num(c.toSize)} measured</span>` : ''}<span>${secs(c.elapsed || 0)}</span></div>${bar(c.status === 'sizing' ? c.sized : 0, c.status === 'sizing' ? c.toSize : 0)}<button class="btn sm" data-act="cancelTask" data-arg="search:${c.id}">Stop</button>`));
    return;
  }
  const s = Q.res.get(c.id); if (!s) return;
  let html = `<div class="stats">${stat('Found', num(s.count), (s.status === 'cancelled' ? 'Stopped early. ' : '') + (s.kept < s.count ? `The largest ${num(s.kept)} are kept` : 'All listed below'), 'hl')}${stat('Total size', fmt(s.bytes), 'Of everything found')}${stat('Searched', num(s.files), `Files in ${plural(s.dirs, 'folder')}`)}${stat('Time', secs(s.ms), (s.req?.roots || []).join(' '))}</div>`;
  if (!s.count) { paint(el, html + emptyBox('search', 'Nothing found', 'Try a bigger area, a smaller size limit or fewer filters.')); return; }
  const list = srRows(), rows = list.slice(0, Q.limit), max = Math.max(1, ...list.slice(0, 30).map(x => x.size)), sel = qSel(), free = rows.filter(x => !x.protected);
  html += `<div class="toolbar"><label class="search">${ic('search')}<input id="srq" data-filter placeholder="Filter these results" aria-label="Filter these results" value="${esc(Q.q)}"></label><button class="btn sm ghost" data-act="srAgain">${ic('refresh', 14)}Search again</button><button class="icon-btn" data-act="srExport" title="Export this list" aria-label="Export this list">${ic('download')}</button></div>
    <div class="table" data-range="search"><div class="trow th"><label class="cb"><input type="checkbox" data-chg="srAll" data-arg="1" aria-label="Select everything shown" ${free.length && free.every(x => sel.has(lc(x.path))) ? 'checked' : ''}><span></span></label>${sortHead(Q.sort, 'srSort', 'name', 'Name')}${sortHead(Q.sort, 'srSort', 'cat', 'Type')}${sortHead(Q.sort, 'srSort', 'size', 'Size', 'r')}${sortHead(Q.sort, 'srSort', 'modified', 'Modified')}<span></span></div>`;
  for (const x of rows) {
    const on = sel.has(lc(x.path)), cat = x.dir ? 'Folder' : x.cat;
    html += `<div class="trow ${on ? 'sel' : ''}"><label class="cb" title="${esc(x.protected || '')}"><input type="checkbox" data-chg="srSel" data-arg="${esc(x.path)}" aria-label="Select ${esc(x.name)}" ${on ? 'checked' : ''} ${x.protected ? 'disabled' : ''}><span></span></label>
      <div class="fname">${fileIcon(cat)}<div class="ftext"><b title="${esc(x.path)}">${esc(x.name)}</b><small>${x.protected ? `<span class="wtxt" title="${esc(x.protected)}">protected</span> · ` : ''}${x.online ? `<span class="wtxt">${fmt(x.online)} online only</span> · ` : ''}${esc(parentOf(x.path))}</small></div></div><div><span class="chip">${esc(cat)}</span></div>
      <div class="fsize"><span>${s.req?.kind === 'empty' ? 'empty' : fmt(x.size)}</span><div class="sbar"><i style="--c:${typeVar(cat)};width:${Math.min(100, Math.max(1.5, x.size / max * 100))}%"></i></div></div>
      <div class="fdate" title="${esc(when(x.modified))}">${ago(x.modified)}</div>${openBtn(x.path)}</div>`;
  }
  if (!rows.length) html += '<div class="more">Nothing matches this filter.</div>';
  if (list.length > rows.length) html += `<div class="more"><button class="btn sm" data-act="srMore">Show ${num(Math.min(300, list.length - rows.length))} more of ${num(list.length - rows.length)}</button></div>`;
  const perm = $('#srPerm')?.checked;
  html += `</div><div class="actionbar"><div class="info"><div class="big" id="srBig"></div><div class="sub" id="srSub"></div></div><label class="toggle" title="Skip the Recycle Bin and free the space right away"><input type="checkbox" id="srPerm" data-chg="srPerm"><span class="tr"></span>Delete permanently</label><button class="btn primary" id="srDelete" data-act="srDelete" disabled>Move to Recycle Bin</button></div>`;
  if (paint(el, html) && perm) $('#srPerm').checked = true;
  deleteBar(['#srBig', '#srSub', '#srDelete', '#srPerm'], srPicked());
}
const srPicked = () => { const sel = qSel(); return (Q.res.get(Q.cur)?.results || []).filter(x => sel.has(lc(x.path))).map(x => ({ ...x, empty: qCur()?.req?.kind === 'empty' })); };
$('#srBody').addEventListener('input', e => { if (e.target.id === 'srq') { Q.q = e.target.value; Q.limit = 300; renderSearch(); } });
Object.assign(ACT, {
  srTab: id => { Q.cur = +id; Q.limit = 300; Q.q = ''; reloadSearches(); },
  srClose: async id => { await attempt('Could not close it', () => api('/api/search/close', { id: +id })); Q.res.delete(+id); Q.sel.delete(+id); reloadSearches(); },
  srSort: k => { Q.sort = flip(Q.sort, k, ['name', 'cat']); renderSearch(); },
  srMore: () => { Q.limit += 300; renderSearch(); },
  srAgain: () => startSearch(qCur().req, Q.cur),
  srExport: () => ACT.export('search', null, null, Q.cur),
  srDelete: () => deleteItems(srPicked(), $('#srPerm').checked, {}, 'search')
});
Object.assign(CHG, {
  srSel: (p, input) => { const on = input.checked, sel = qSel(); withRange(input).forEach(x => on ? sel.set(lc(x), x) : sel.delete(lc(x))); renderSearch(); },
  srAll: (_, input) => { const sel = qSel(); srRows().slice(0, Q.limit).filter(x => !x.protected).forEach(x => input.checked ? sel.set(lc(x.path), x.path) : sel.delete(lc(x.path))); renderSearch(); },
  srPerm: () => deleteBar(['#srBig', '#srSub', '#srDelete', '#srPerm'], srPicked())
});
