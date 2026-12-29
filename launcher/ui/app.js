'use strict';
const $ = s => document.querySelector(s);
// h('div.row', {onclick}, ...children): text always goes in as text, never as HTML.
function h(tag, a, ...kids) {
  const [t, ...cls] = tag.split('.');
  const e = document.createElement(t);
  if (cls.length) e.className = cls.join(' ');
  if (a && (typeof a !== 'object' || a instanceof Node || Array.isArray(a))) { kids.unshift(a); a = null; }
  for (const [k, v] of Object.entries(a || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) e[k] = v;
    else if (['checked', 'value', 'disabled'].includes(k)) e[k] = v;
    else e.setAttribute(k, v === true ? '' : v);
  }
  for (const k of kids.flat(9)) if (k != null && k !== false) e.append(k);
  return e;
}
async function api(name, body, raw) {
  let r;
  try {
    r = await fetch('api/' + name, body === undefined ? {} : { method: 'POST', body: raw ? body : JSON.stringify(body) });
  } catch { throw new Error('The launcher stopped answering. Close it and open it again.'); }
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || 'That did not work.');
  return j;
}
let toastT;
function toast(msg, err) {
  const t = $('#toast');
  t.textContent = msg; t.className = err ? 'err' : ''; t.hidden = false;
  clearTimeout(toastT); toastT = setTimeout(() => t.hidden = true, err ? 9000 : 4000);
}
const tryit = f => async (...a) => { try { return await f(...a); } catch (e) { toast(e.message, true); } };
const bytes = n => n >= 1e9 ? (n / 1e9).toFixed(1) + ' GB' : n >= 1e6 ? Math.round(n / 1e6) + ' MB' : Math.max(1, Math.round(n / 1e3)) + ' kB';
const plural = (n, one, many) => n + ' ' + (n === 1 ? one : many || one + 's');
const gb = mb => (mb / 1024).toFixed(1).replace('.0', '') + ' GB';
function ago(d) {
  const s = (Date.now() - new Date(d)) / 1000;
  if (!(s < 4e8)) return 'never';
  if (s < 90) return 'just now';
  if (s < 5400) return Math.round(s / 60) + ' minutes ago';
  if (s < 129600) return plural(Math.round(s / 3600), 'hour') + ' ago';
  if (s < 86400 * 45) return plural(Math.round(s / 86400), 'day') + ' ago';
  return new Date(d).toLocaleDateString('en-US', { year: 'numeric', month: 'short', day: 'numeric' });
}
const day = d => new Date(d).toLocaleDateString('en-US', { year: 'numeric', month: 'long', day: 'numeric' });
const open = (What, URL) => tryit(() => api('open', { What, URL }))();

let S = {}, boot = {}, page = 'home', rel = null, relErr = '', seenTask = 0, wasPlaying = false;
let mods = null, modQ = '', modF = 'all', found = null, places = null;
const busy = () => S.task && !S.task.finished;

// ---- the launcher itself ----
let fresh = null, freshBig = false, newsUntil = 0, newsOpen = false;
async function checkSelf() {
  try { fresh = (await api('self/check')).new; } catch { return; } // offline, or GitHub is busy: ask again next time
  freshBig = !!fresh && S.installed && page === 'home';
  offerSelf();
}
const getSelf = tryit(async () => {
  if (fresh.self) { await api('self/update', {}); freshBig = false; } else { await open('url', fresh.url); toast('It downloads in your browser. Close this launcher before you open the new one.'); }
  offerSelf();
});
// The parts of a release text that tell what is different, without the download links.
function freshNews(md) {
  const l = []; let skip = false;
  for (const x of (md || '').split(/\r?\n/)) {
    const t = x.match(/^(?:#+\s*|\*\*)([^*]+)/);
    if (t) skip = /download|how to|blocks it/i.test(t[1]);
    else if (!skip && /^\s*[-*+] /.test(x)) l.push(x.trim());
  }
  return l;
}
// It sits in the middle and is hard to miss, but it blocks nothing: opening a page or Not now turns it into a button.
function offerSelf() {
  const box = $('#new'), b = $('#upself'), off = busy() || S.playing || S.engine, why = S.playing || S.engine ? 'Close Minecraft first.' : 'Wait until the launcher is done.';
  const show = !!fresh && freshBig && page === 'home' && S.installed;
  b.hidden = !fresh || show;
  if (fresh) { b.textContent = 'Get NTNH Launcher ' + fresh.version; b.disabled = off; b.onclick = getSelf; b.title = off ? why : ''; }
  box.hidden = !show;
  if (!show) return box.replaceChildren();
  const l = freshNews(fresh.notes), some = l.slice(0, 4);
  box.replaceChildren(h('div.plate', h('div.in',
    h('h1', 'NTNH Launcher ' + fresh.version + ' is out'),
    h('p.dim', 'You have ' + S.launcher + '.'),
    some.length ? h('div.what', notes(some.join('\n')), l.length > 4 ? h('p.dim', 'And ' + (l.length - 4) + ' more.') : null) : null,
    h('button.btn.main.big', { disabled: off, onclick: getSelf }, 'Download new launcher'),
    off ? h('p.dim', why) : null,
    h('button.link', { onclick: () => { freshBig = false; offerSelf(); } }, 'Not now'))));
}
const newsOf = () => (boot.news || '').split(/^## /m).slice(1).map(x => { const [v, ...l] = x.split('\n'); return [v.trim(), l.join('\n')]; });
const allNews = () => dialog("What's new in the launcher", newsOf().map(([v, l]) => h('div', h('h3', v), notes(l))), [['Close', 0, 'main']]);

// ---- dialogs ----
function dialog(title, body, buttons) {
  const d = $('#dlg');
  return new Promise(res => {
    let val = null;
    const done = v => { val = v; d.close(); };
    d.replaceChildren(
      h('div.head', h('h2', title)),
      h('div.scroll.stack', body),
      h('div.foot', buttons.map(([label, v, kind]) => h('button.btn' + (kind ? '.' + kind : ''), { onclick: () => done(v) }, label))));
    d.onclose = () => { if (!d.open) res(val); }; // open here means the event is from the dialog this one replaced
    if (d.open) d.close();
    d.showModal();
    (d.querySelector('.foot .main') || d.querySelector('.foot button')).focus();
  });
}
const names = l => h('ul.cols', (l || []).map(x => h('li', x)));
const part = (title, l) => l && l.length ? h('div', h('h3', title), names(l)) : null;

function reportBody(r) {
  if (!r) return [];
  return [
    r.fresh ? null : h('p', r.downloaded ? 'Downloaded ' + bytes(r.downloaded) + '.' : 'Nothing had to be downloaded.'),
    (r.notes || []).map(n => h('p', n)),
    part('Mods you added, still on', (r.added || []).filter(x => !(r.clashes || []).includes(x))), part('Mods you added, switched off', r.addedOff),
    part('Still turned off, as you had them', r.stillOff),
    part('New mods', r.modsNew), part('Updated mods', r.modsChanged), part('No longer in the pack', r.modsGone),
    part('Your own versions, kept', r.keptMods), part('Your changes carried over in', r.keptConfig),
    part('Turned off because the pack now has them', r.clashes)];
}
function setupBody(r) {
  if (!r) return [];
  const none = !['off', 'on', 'added', 'changed'].some(k => r[k] && r[k].length) && !r.files;
  return [
    none && !(r.notes || []).length ? h('p', 'Everything already matched.') : null,
    r.files ? h('p', plural(r.files, 'settings file') + ' changed.') : null,
    part('Turned off', r.off), part('Turned on', r.on), part('Added', r.added), part('Other versions', r.changed),
    r.missing && r.missing.length ? h('div', h('h3', 'Not included'), h('p', 'These could not be downloaded automatically. Ask for the files if you want them.'), names(r.missing)) : null,
    (r.notes || []).map(n => h('p.note', n))];
}
async function finished(t) {
  if (t.err) { toast(t.err, true); S = await api('state'); frame(); return refresh(); }
  const r = t.result || {};
  await refresh();
  if (t.kind === 'install') {
    await dialog('NTNH ' + r.report.version + ' is ready', [
      h('p', 'Press Play. The first time, a small window asks you to sign in with the Microsoft account that owns Minecraft. It closes by itself, and then the game downloads and starts. To play offline instead, click Sign in under the menu and add an offline account first.'),
      h('p', 'The game takes a few minutes to load. That is normal for this pack.'), setupBody(r.setup)], [['Got it', 1, 'main']]);
  } else if (t.kind === 'update' || t.kind === 'repair') {
    api('boot').then(b => { order = b.backgrounds.sort(() => Math.random() - .5); }).catch(() => {}); // a new pack brings new pictures
    await dialog(t.kind === 'update' ? 'You are on ' + (S.testing ? 'test version ' : 'NTNH ') + r.report.version : 'Check finished', reportBody(r.report), [['Done', 1, 'main']]);
  } else if (t.kind === 'self') toast('Opening NTNH Launcher ' + r.version + '.');
  else if (t.kind === 'undo') toast('The last change was undone.');
  else if (t.kind === 'accounts') { if (r.ok) toast(r.name ? 'Signed in as ' + r.name + '. Press Play when you are ready.' : 'Signed in.'); else if (r.ok === false) toast('Not signed in. You can do it later, when you press Play.', true); }
  else if (t.kind === 'play') { if (r.note) toast(r.note, true); else if (r.report) toast('Now on test version ' + r.report.version + '.'); }
  else if (t.kind === 'testuse') { page = 'home'; await switched(); toast('You are now testing ' + r.name + '.'); }
  else if (t.kind === 'worldcopy') toast('Copied.');
  else if (t.kind === 'backup') toast(r.name + ' is backed up.');
  else if (t.kind === 'restore') toast(r.name + ' is back.');
  else if (t.kind === 'testgone') toast('The testing copy is deleted.');
  else if (t.kind === 'setup') await dialog('Setup in place', setupBody(r), [['Done', 1, 'main']]);
  else if (t.kind === 'bring') await dialog('Brought over', [r.worlds ? h('p', plural(r.worlds, 'world') + ' copied. The originals are untouched.') : null, setupBody(r.report)], [['Done', 1, 'main']]);
  else if (t.kind === 'modcheck') {
    await loadMods(); draw();
    const own = mods.mods.filter(m => m.update && m.kind === 'added').length, pack = mods.mods.filter(m => m.update && m.kind !== 'added').length;
    toast([own ? plural(own, 'mod') + ' you added can be updated.' : pack ? 'Your mods are up to date.' : 'Nothing newer found.', r.failed ? r.failed + ' could not be checked.' : ''].filter(Boolean).join(' '));
  }
  else if (t.kind === 'modupdate') toast('Now on ' + r.label + '.');
  else if (t.kind === 'modrevert') toast('Back to the pack version.');
  else if (t.kind === 'add') toast('Added ' + (r.added || []).join(' and ') + '.');
}

// ---- frame ----
async function refresh() {
  if (page === 'mods') await loadMods();
  if (page === 'config') await configRefresh();
  if (page === 'places' || page === 'home') await loadPlaces();
  if (page === 'places') await loadBacks();
  if (page === 'share' || page === 'shots') await loadShots();
  if (page === 'update') { await loadMods(); await loadReleases(); if (S.testing && !S.version) loadBranches().then(() => { if (page === 'update') draw(); }); }
  if (page === 'branches') await loadBranches();
  if (page === 'settings' || page === 'places') testing = S.installed ? await api('testing/info') : null;
  draw();
}
const accounts = tryit(async () => {
  const l = S.accounts || [], off = l.filter(x => x.offline);
  const input = h('input', { id: 'offname', type: 'text', maxlength: '16', placeholder: 'Player name', 'aria-label': 'Offline account name', autocomplete: 'off', spellcheck: 'false' });
  const change = f => tryit(async (...a) => { // one change at a time
    const bs = [...$('#dlg').querySelectorAll('button')];
    bs.forEach(b => { b.disabled = true; });
    try { await f(...a); } finally { bs.forEach(b => { b.disabled = false; }); }
  });
  const pick = x => api('settings', { account: x.name, accountOffline: x.offline });
  const choose = change(async x => { await pick(x); S = await api('state'); frame(); draw(); accounts(); });
  const add = change(async () => {
    const name = input.value.trim();
    if (!name) return toast('Type a player name first.', true);
    const r = await api('account/add', { name });
    await pick({ name: r.name, offline: true });
    S = await api('state'); frame(); draw();
    toast('Added offline account ' + r.name + '.');
    accounts();
  });
  const remove = change(async n => {
    await api('account/remove', { name: n });
    S = await api('state'); frame(); draw();
    toast('Removed offline account ' + n + '.');
    accounts();
  });
  const v = await dialog('Accounts', [
    l.length === 0 ? h('p', 'Sign in with a Microsoft account that owns Minecraft, or add an offline account to play without one.') : h('p', l.length > 1 ? 'Pick who plays.' : 'You play as ' + l[0].name + '.'),
    l.length ? h('div.pick', l.map(x => h('button', { 'aria-pressed': String(x.name === S.player && x.offline === S.playerOffline), onclick: () => choose(x) }, x.name + (x.offline ? ' (offline)' : '')))) : null,
    h('form.tools', { onsubmit: e => { e.preventDefault(); add(); } }, input, h('button.btn', { type: 'submit' }, 'Add offline')),
    off.length ? h('div', h('h3', 'Offline accounts'), off.map(({ name: n }) => h('div.row', h('div', h('div.name', n), h('div.sub', 'No Microsoft sign-in')), h('div.act', h('button.link', { onclick: () => remove(n) }, 'Remove'))))) : null,
    h('p.dim', 'Microsoft accounts are looked after by ' + S.engineName + '. Click the account name in its top right corner, and close it when you are done.')],
    [[l.length ? 'Microsoft accounts' : 'Sign in with Microsoft', 1, l.length ? null : 'main'], ['Done', 0, l.length ? 'main' : null]]);
  if (v) await api('accounts', {});
});
let seenCrash = 0, seenNote = 0;
// Runs the setting and the mod file together, and asks first when other mods depend on it.
const setModern = tryit(async on => {
  await loadMods();
  const m = mods.mods.find(x => x.kind === 'launcher');
  if (m && !S.testing) await setMod(m, on); else await setOpt('modern', on);
  S = await api('state'); draw();
});
// Says what the newest crash report points at. c is there when the game closed just now.
const crashHelp = tryit(async c => {
  const x = await api('crash/help'), one = x.mods.length === 1 && x.mods[0].kind !== 'pack' ? x.mods[0] : null;
  const late = c && c.modern && !x.found;
  const v = await dialog(c ? 'Minecraft closed by itself' : 'Crash helper', [
    h('h3', x.title), x.text.map(t => h('p', t)),
    x.mods.length ? h('div', x.mods.map(m => h('div.row', h('div', h('div.name', m.name), h('div.sub', m.kind === 'pack' ? 'Part of NTNH' : m.kind === 'changed' ? 'Part of NTNH, but you use another version' : 'You added this'))))) : null,
    late ? h('p', 'If it closed while it was still loading, turning off Modern Java can help. You can turn it back on in Settings.') : null,
    x.file ? h('p.dim', (x.found ? 'From the crash report of ' : 'From the log of ') + day2(x.at) + '. A report shows where the game broke, which is not always the mod that caused it.') : null],
    [x.file ? ['Open file', 'file', 'left'] : null, one ? ['Turn off ' + one.name, 'mod'] : late ? ['Turn off Modern Java', 'java'] : null, x.copy ? ['Copy', 'copy', 'main'] : null, ['Close', 0, x.copy ? null : 'main']].filter(Boolean));
  if (v === 'file') await api('crash/open', {});
  if (v === 'java') setModern(false);
  if (v === 'mod') { await loadMods(); const m = mods.mods.find(m => m.path === one.path); if (m) { await setMod(m, false); toast(m.name + ' is off. You can turn it on again in Mods.'); } }
  if (v === 'copy') { await copyText(x.copy); toast('Copied.'); }
});
const crashed = c => crashHelp(c);
async function copyText(s) { try { await navigator.clipboard.writeText(s); } catch { const t = h('textarea', { value: s }); document.body.append(t); t.select(); document.execCommand('copy'); t.remove(); } }
async function poll() {
  try {
    const n = await api('state');
    const before = JSON.stringify([S.installed, S.testing, S.version, S.testRef, S.playing, S.engine, S.settings, S.player, S.playerOffline, S.undo, S.last, busy()]);
    S = n;
    const t = S.task;
    if (t && t.finished && t.id > seenTask) { seenTask = t.id; frame(); finished(t); }
    else if (before !== JSON.stringify([S.installed, S.testing, S.version, S.testRef, S.playing, S.engine, S.settings, S.player, S.playerOffline, S.undo, S.last, busy()])) {
      frame();
      if (wasPlaying && !S.playing && page === 'home') refresh(); else if (page === 'home' || page === 'update') draw(); else if (page === 'config') refresh();
    }
    wasPlaying = S.playing;
    await watchShots();
    if (S.note && S.note.id > seenNote) { seenNote = S.note.id; toast(S.note.text); if (page === 'mods') { await loadMods(); draw(); } }
    if (S.crash && S.crash.at !== seenCrash && !$('dialog[open]')) { seenCrash = S.crash.at; crashed(S.crash); }
    if (S.review && S.review !== seenReview && !S.playing && !busy() && !$('dialog[open]')) { seenReview = S.review; askReviews(); }
    job();
  } catch (e) { toast(e.message, true); }
  setTimeout(poll, busy() ? 400 : 1500);
}
function job() {
  const j = $('#job'), t = S.task;
  const show = !!busy() && !(t.kind === 'play' && t.stage === '');
  document.body.classList.toggle('working', show);
  if (!show) { j.hidden = true; j.replaceChildren(); return; }
  if (!j.firstChild) {
    j.append(h('div.plate', h('div.in', h('div', h('h3'), h('div.dim.num')), h('button.btn.small', { onclick: tryit(() => api('stop', {})) }, 'Stop'), h('div.bar', { role: 'progressbar' }, h('i')))));
  }
  j.hidden = false;
  const pct = t.total > 0 ? Math.min(100, t.done / t.total * 100) : 0;
  let d = '';
  if (t.unit === 'bytes' && t.done > 0) {
    d = bytes(t.done) + (t.total ? ' of ' + bytes(t.total) : '');
    if (t.speed > 1e4) {
      d += ', ' + bytes(t.speed) + ' a second';
      const s = (t.total - t.done) / t.speed;
      if (t.total && s > 5) d += s < 90 ? ', about ' + Math.ceil(s / 5) * 5 + ' seconds left' : ', about ' + Math.ceil(s / 60) + ' minutes left';
    }
  } else if (t.unit && t.total) d = Math.min(t.done, t.total) + ' of ' + t.total + ' ' + t.unit;
  j.querySelector('h3').textContent = t.stage || t.title;
  j.querySelector('.dim').textContent = d || t.title;
  j.querySelector('button').hidden = !t.canStop;
  const b = j.querySelector('.bar');
  b.classList.toggle('wait', !t.total);
  b.setAttribute('aria-valuenow', Math.round(pct));
  b.firstChild.style.width = t.total ? pct + '%' : '';
}
function frame() {
  const m = $('#menu');
  offerSelf();
  $('#ver').textContent = 'Launcher version ' + S.launcher + (S.testing ? ', testing mode' : '');
  $('#who').hidden = !S.installed;
  m.hidden = !S.installed;
  if (!S.installed) return;
  const label = S.playing ? 'Playing' : busy() && S.task.kind === 'play' || S.engine ? 'Starting' : 'Play';
  const b = (id, text, wide) => h('button' + (wide ? '.wide' : '') + (id === 'update' && rel && rel.update ? '.mark' : ''), { onclick: () => go(id), 'aria-current': page === id || id === 'settings' && page === 'config' || id === 'share' && page === 'shots' ? 'page' : null }, text);
  m.replaceChildren(...[
    h('button.wide.play', { disabled: label !== 'Play' || busy(), onclick: () => play(null) }, label),
    S.testing && S.version ? h('button.wide.on', { onclick: () => go('branches'), title: S.testRef }, 'Testing ' + testName()) : null,
    S.playing ? h('button.wide.on', { onclick: endGame }, 'Close Minecraft') : null,
    b('places', 'Worlds and servers', true), b('mods', 'Mods'), b('update', 'Update'), b('share', 'Share'), b('settings', 'Settings'),
    S.testing ? b('branches', 'Testing settings', true) : null,
    h('button.wide', { id: 'quit', onclick: quit }, quitAsk ? 'Confirm?' : 'Quit')].filter(Boolean));
  $('#who').replaceChildren(
    h('span', S.player ? [h('b', S.player + (S.playerOffline ? ' (offline)' : '')), h('span.dim', S.testing ? S.version ? ' on test version ' + S.version : ' in testing mode' : ' on NTNH ' + S.version)] : [h('b', 'Not signed in'), h('span.dim', ' (asked on first Play)')]),
    h('button.link', { disabled: busy(), onclick: accounts }, S.player ? 'Accounts' : 'Sign in'));
}
let quitAsk = 0;
const quitCalm = () => { if (quitAsk) { clearTimeout(quitAsk); quitAsk = 0; frame(); } };
document.addEventListener('click', e => { if (!e.target.closest('#quit')) quitCalm(); });
const quit = tryit(async () => {
  if (busy() && S.task.kind !== 'play') {
    if (!await dialog('Quit now?', h('p', S.task.canStop ? 'The launcher is still working. What it already downloaded is kept, and it picks up from there next time.' : 'The launcher is putting files in place. If you quit now, it puts the old ones back next time you open it.'), [['Keep going', false, 'main'], ['Quit', true]])) return;
  } else if (!quitAsk) { quitAsk = setTimeout(quitCalm, 5000); frame(); $('#quit').focus(); return; }
  await api('quit', {});
});
const endGame = tryit(async () => { if (await dialog('Close Minecraft?', h('p', 'Use this if the game is stuck. Anything it has not saved yet is lost.'), [['Cancel', false], ['Close it', true, 'main']])) await api('game/end', {}); });
const play = tryit(async j => { if (S.testing && !S.version) return page === 'branches' || go('branches'); await api('play', { join: j }); });
async function go(p) {
  page = page === p ? 'home' : p;
  freshBig = false;
  frame(); draw();
  $('#page').focus({ preventScroll: true });
  await tryit(refresh)();
}
function draw() {
  const root = $('#page'), sc = root.querySelector('.scroll'), top = sc ? sc.scrollTop : 0, key = root.dataset.page;
  const f = document.activeElement, fid = f && f.id;
  const pos = fid && f.selectionStart;
  root.replaceChildren((S.installed ? pages[page] : pages.setup)() || '');
  root.dataset.page = S.installed ? page : 'setup';
  $('#later').hidden = !(S.installed && S.playing && page === 'config');
  const n = root.querySelector('.scroll');
  if (n && key === root.dataset.page) n.scrollTop = top;
  if (fid) { const e = document.getElementById(fid); if (e && e !== document.activeElement) { e.focus(); try { e.setSelectionRange(pos, pos); } catch { } } }
}
// ---- riveted frames ----
// The frame art is never scaled to fit. Each side is laid out from the art's own pieces, one rivet each, in the two
// lengths the art uses, so any size comes out in whole pixels with whole rivets.
const RIVETS = { left: [5, 6, [16, 21, 27, 32, 38, 43, 49, 54, 60, 65, 71, 76], 2], right: [5, 6, [22, 27, 33, 38, 44, 49, 55, 60, 66, 71, 77], 2], top: [10, 11, [37, 48, 59, 70, 81, 115, 125, 136, 147, 158, 169, 214, 224], 4], bottom: [10, 11, [37, 48, 59, 70, 81, 115, 125, 136, 147, 181, 191, 202, 213, 224], 4] };
let framePx = 2, frameArt = null;
const frameMade = new Map();
function framePicture(W, H) {
  const key = W + 'x' + H; if (frameMade.has(key)) return frameMade.get(key);
  const c = document.createElement('canvas'), g = c.getContext('2d'), art = frameArt, w = art.width, t = art.height; c.width = W; c.height = H;
  for (const [x, y, X, Y] of [[0, 0, 0, 0], [w - 9, 0, W - 9, 0], [0, t - 9, 0, H - 9], [w - 9, t - 9, W - 9, H - 9]]) g.drawImage(art, x, y, 9, 9, X, Y, 9, 9);
  for (const [side, [short, long, at, lead]] of Object.entries(RIVETS)) {
    const up = side === 'left' || side === 'right', len = (up ? H : W) - 18, n = Math.max(1, Math.floor(len / short)), extra = len - n * short, pieces = { [short]: [], [long]: [] };
    at.forEach((r, i) => pieces[at[i + 1] - r]?.push(r - lead));
    for (let i = 0, p = 9; i < n; i++) {
      const size = Math.floor((i + 1) * extra / n) > Math.floor(i * extra / n) ? long : short, from = pieces[size][i % pieces[size].length];
      if (up) { const x = side === 'left' ? 0 : w - 9, X = side === 'left' ? 0 : W - 9; g.drawImage(art, x, from, 9, size, X, p, 9, size); }
      else { const y = side === 'top' ? 0 : t - 9, Y = side === 'top' ? 0 : H - 9; g.drawImage(art, from, y, size, 9, p, Y, size, 9); }
      p += size;
    }
  }
  if (frameMade.size > 60) frameMade.clear();
  const url = `url(${c.toDataURL()})`; frameMade.set(key, url); return url;
}
function frameFit(e) {
  const W = Math.round(e.offsetWidth / framePx), H = Math.round(e.offsetHeight / framePx);
  if (frameArt && W > 120 && H > 40) e.style.borderImageSource = framePicture(W, H);
}
const frameWatch = new ResizeObserver(l => l.forEach(x => frameFit(x.target)));
const frameScale = () => { const d = devicePixelRatio || 1; framePx = Math.max(1, Math.round(2 * d)) / d; document.documentElement.style.setProperty('--px', framePx + 'px'); document.querySelectorAll('.plate,dialog[open]').forEach(frameFit); };
{
  const seen = new WeakSet(), look = () => document.querySelectorAll('.plate,dialog').forEach(e => { if (!seen.has(e)) { seen.add(e); frameWatch.observe(e, { box: 'border-box' }); frameFit(e); } });
  const i = new Image(); i.onload = () => { frameArt = i; frameScale(); look(); }; i.src = 'art/frame.png';
  new MutationObserver(look).observe(document.body, { childList: true, subtree: true });
  addEventListener('resize', frameScale);
}
const plate = (title, sub, tools, ...body) => h('section.plate.full', h('div.head', h('div', h('h1', title), sub ? h('p.dim', sub) : null), tools ? h('div.tools', tools) : null), h('div.scroll.stack', body));
const toggle = (title, sub, on, f, dis) => h('label.opt', h('span', h('b', title), sub ? h('small', sub) : null), h('input.sw', { type: 'checkbox', role: 'switch', checked: on, disabled: dis, onchange: e => f(e.target.checked) }));
const setOpt = tryit(async (k, v) => { await api('settings', { [k]: v }); S.settings[k] = v; });

const pages = {};

pages.home = () => {
  const l = S.last, w = places && places.worlds[0];
  const c = l || (w ? { kind: 'world', id: w.id, name: w.name, at: w.last } : null);
  const up = !S.testing && rel && rel.update;
  if (Date.now() < newsUntil && newsOf().length) return h('section.plate', { id: 'home' }, h('div.in.news', h('h2', "What's new in " + S.launcher), notes(newsOf()[0][1]),
    h('div.tools', h('button.btn.main', { onclick: () => { newsUntil = 0; draw(); } }, 'Got it'), h('button.link', { onclick: allNews }, 'Older versions'))));
  if (!c && !up) return null;
  return h('section.plate', { id: 'home' }, h('div.in', up
    ? [h('div', h('h2', upName()), h('p.dim', 'You have ' + S.version + '.')), h('button.btn.main', { disabled: busy(), onclick: () => update(up) }, 'Update')]
    : [h('div', h('h2.clip', c.name), h('p.dim', (c.kind === 'server' ? 'Server, joined ' : 'World, played ') + ago(c.at))), h('button.btn.main', { disabled: busy() || S.playing || S.engine, onclick: () => play({ kind: c.kind, id: c.id, name: c.name }) }, c.kind === 'server' ? 'Rejoin' : 'Continue')]));
};

// ---- first install ----
let inst = { drive: '', folder: null, setup: null, parts: null, shortcut: true };
pages.setup = () => {
  if (busy()) return null;
  const ds = boot.drives || [];
  if (!inst.drive && ds.length) inst.drive = (ds.slice().sort((a, b) => (b.free > 12e9) - (a.free > 12e9) || (a.letter === 'C' ? -1 : b.letter === 'C' ? 1 : 0))[0]).letter;
  const d = ds.find(x => x.letter === inst.drive);
  const f = inst.folder, small = f ? f.free > 0 && f.free < 6e9 && !f.found : d && d.free < 6e9;
  return h('section.plate', h('div.head', h('div', h('h1', S.root ? 'Finish installing NTNH' : 'Install NTNH'), h('p.dim', 'One button gets the newest pack from its official GitHub page, plus Java and everything else it needs.'))),
    h('div.scroll.stack',
      S.root ? h('p', 'The install stopped partway. It continues from where it was.') : h('div', h('h3', 'Where to'), h('div.pick', { style: 'margin-top:6px' }, ds.map(x => h('button', { 'aria-pressed': String(!f && x.letter === inst.drive), onclick: () => { inst.drive = x.letter; inst.folder = null; draw(); } }, x.letter + ':  ' + bytes(x.free) + ' free')),
          h('button', { 'aria-pressed': String(!!f), onclick: tryit(async () => { const p = await api('folder', {}); if (p.path) { inst.folder = p; draw(); } }) }, 'Pick a folder')),
        f || d ? h('p.dim', { style: 'margin-top:6px;overflow-wrap:anywhere' }, (f || d).path) : null, f && f.found ? h('p', 'NTNH is already in this folder, so it will be used as it is.') : null, small ? h('p.bad', 'This drive is nearly full. The pack needs about 5 GB.') : null),
      f && f.found ? null : inst.setup ? h('div', h('h3', 'Setup from ' + (inst.setup.name || 'a friend')), partsList(inst.setup, inst), h('button.link', { onclick: () => { inst.setup = null; draw(); } }, 'Install without it'))
        : h('div', h('h3', 'Got a setup file?'), h('p.dim', 'From a friend. It copies the mods and settings. You can also do this later.'), h('div.tools', { style: 'margin-top:8px' }, openers(s => { inst.setup = s; inst.parts = null; draw(); }))),
      f && f.found ? null : h('label.opt', h('span', h('b', boot.mac ? 'Put it in your Applications folder' : boot.linux ? 'Put it in the app menu' : 'Put a shortcut on the desktop')), h('input.sw', { type: 'checkbox', role: 'switch', checked: inst.shortcut, onchange: e => inst.shortcut = e.target.checked })),
      h('div.tools', h('button.btn.main.big', { disabled: !S.root && !d && !f, onclick: tryit(async () => { await api('install', { drive: inst.drive, folder: f ? f.path : '', setup: inst.setup, parts: inst.parts, shortcut: inst.shortcut }); if (f && f.found) { S = await api('state'); frame(); await refresh(); if (inst.setup) offer(inst.setup); } }) }, S.root ? 'Continue' : f && f.found ? 'Use it' : 'Install'))));
};

// ---- worlds and servers ----
let asking = 0;
async function loadPlaces() { if (S.installed) { places = await api('places'); serverNews(); } }
// A server that was just added has not answered yet: look again until it has.
function serverNews() {
  clearTimeout(asking);
  if (page !== 'places' || !places || places.servers.every(s => s.status)) return;
  asking = setTimeout(async () => { try { places = await api('places'); } catch { return; } if (page === 'places' && !addSrv) draw(); serverNews(); }, 1200);
}
let addSrv = false;
let backs = null, backOpen = '';
async function loadBacks() { if (S.installed) backs = await api('backups'); }
const day2 = d => new Date(d).toLocaleString('en-US', { month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit' });
// The backups of one world, with what can be done with each.
function backList(id, name, l) {
  const no = busy() || S.playing || S.engine;
  const restore = tryit(async (b, copy) => {
    if (!copy && !await dialog('Put this backup back?', [h('p', name + ' goes back to how it was on ' + day2(b.at) + '.'), h('p.dim', 'If you played since your last backup, the launcher first saves how the world is now, so you can change your mind.')], [['Cancel', false], ['Put it back', true, 'main']])) return;
    await api('backup/restore', { World: id, File: b.file, Copy: !!copy });
  });
  const del = tryit(async b => {
    if (!await dialog('Delete this backup?', h('p', 'The backup of ' + name + ' from ' + day2(b.at) + ' is gone for good. The world itself is not touched.'), [['Keep it', false, 'main'], ['Delete', true]])) return;
    await api('backup/delete', { World: id, File: b.file }); await loadBacks(); draw();
  });
  return h('div.folded', l.map(b => h('div.row', h('div', h('div.name', day2(b.at), b.auto ? h('span.tag', 'automatic') : null), h('div.sub', bytes(b.size))),
    h('div.act', h('button.link', { disabled: busy(), onclick: () => del(b) }, 'Delete'), h('button.link', { disabled: no, onclick: () => restore(b, true) }, 'Add as a copy'), h('button.btn.small', { disabled: no, onclick: () => restore(b) }, 'Put back')))));
}
// Before the pack changes: worlds are backed up, unless the player said no or there is no room.
async function backupFirst(undo) {
  if (S.testing || S.settings.noBackup) return {};
  await loadBacks();
  if (!backs.due || undo && !backs.undo || backs.size + 3e8 < backs.free || !backs.free) return {};
  const go = await dialog('Not enough space to back up', [h('p', 'Backing up your worlds first needs ' + bytes(backs.size) + ', and this drive has ' + bytes(backs.free) + ' left.'), h('p', 'You can go on without a backup, or free up some space first.')], [['Cancel', false, 'main'], ['Go on without', true]]);
  return go ? { NoBackup: true } : null;
}
pages.places = () => {
  const no = busy() || S.playing || S.engine;
  const ws = places ? places.worlds : [], ss = places ? places.servers : [];
  const mode = { mine: '', game: '', official: 'Listed by NTNH' };
  const spare = S.testing && testing ? testing.worlds : [];
  const all = backs ? backs.list : [], saved = id => (all.find(x => x.world === id) || { list: [] }).list, lost = all.filter(x => x.gone);
  return plate('Worlds and servers', null, h('button.btn.small', { onclick: () => open('saves') }, 'Worlds folder'),
    h('div', h('div.head', { style: 'padding:0 0 8px' }, h('h2', 'Servers'), h('button.btn.small', { onclick: () => { addSrv = !addSrv; draw(); if (addSrv) $('#sa').focus(); } }, addSrv ? 'Cancel' : 'Add server')),
      addSrv ? h('form.tools', { style: 'margin-bottom:8px', onsubmit: e => { e.preventDefault(); tryit(async () => { await api('server/add', { addr: $('#sa').value, name: $('#sn').value }); addSrv = false; await loadPlaces(); draw(); })(); } },
        h('input', { id: 'sa', type: 'text', placeholder: 'Address', 'aria-label': 'Server address', style: 'flex:2 1 200px' }), h('input', { id: 'sn', type: 'text', placeholder: 'Name (optional)', 'aria-label': 'Server name', style: 'flex:1 1 150px' }), h('button.btn.main', 'Add')) : null,
      ss.map(s => {
        const t = s.status;
        return h('div.row', h('div', h('div.name', s.name), h('div.sub', t ? t.online ? [h('span.good', t.players + ' of ' + t.max + ' playing'), ', ' + t.ping + ' ms' + (t.text ? ', ' + t.text.slice(0, 90) : '')] : h('span.bad', 'Offline') : 'Checking', s.name !== s.addr ? h('div', s.addr) : null, mode[s.kind] ? h('div', mode[s.kind]) : null)),
          h('div.act', s.kind === 'mine' ? h('button.link', { onclick: tryit(async () => { await api('server/remove', { addr: s.addr }); await loadPlaces(); draw(); }) }, 'Remove') : null,
            h('button.btn.main', { disabled: no, onclick: () => play({ kind: 'server', id: s.addr, name: s.name }) }, 'Join')));
      })),
    h('div', h('h2', { style: 'margin-bottom:8px' }, 'Worlds'),
      places && !ws.length ? h('p.dim', 'No worlds yet. Press Play and make one in Singleplayer, or ' + (S.testing ? 'copy one from your regular game below.' : 'bring yours over in Settings.')) : null,
      ws.map(w => h('div', h('div.row', h('div', h('div.name', w.name), h('div.sub', (w.hardcore ? 'Hardcore' : w.mode) + ', day ' + (w.days + 1) + ', ' + w.hours.toFixed(w.hours < 10 ? 1 : 0) + ' hours in, ' + bytes(w.size) + '. Played ' + ago(w.last) + '.')),
        h('div.act', saved(w.id).length ? h('button.link', { 'aria-expanded': String(backOpen === w.id), onclick: () => { backOpen = backOpen === w.id ? '' : w.id; draw(); } }, plural(saved(w.id).length, 'backup')) : null,
          h('button.btn.small', { disabled: no, onclick: tryit(() => api('backup/make', { World: w.id })) }, 'Back up'),
          h('button.btn.main', { disabled: no, onclick: () => play({ kind: 'world', id: w.id, name: w.name }) }, 'Open'))), backOpen === w.id ? backList(w.id, w.name, saved(w.id)) : null))),
    lost.length ? h('div', h('h2', 'Backups of worlds you no longer have'), lost.map(x => h('div', h('div.row', { style: 'margin-top:8px' }, h('div.name', x.world)), backList(x.world, x.world, x.list)))) : null,
    spare.length ? h('div', h('h2', 'From your regular game'), h('p.dim', { style: 'margin:4px 0 8px' }, 'Makes a copy to test with.'), spare.map(w => h('div.row', h('div', h('div.name', w.name), h('div.sub', bytes(w.size) + '. Played ' + ago(w.last) + '.')), h('div.act', h('button.btn', { disabled: busy() || S.playing, onclick: tryit(() => api('testing/copy', { id: w.id })) }, 'Copy here'))))) : null);
};

// ---- mods ----
async function loadMods() { if (S.installed) mods = await api('mods'); }
const setMod = tryit(async (m, on) => {
  try {
    let r = await api('mod/set', { path: m.path, on });
    if (r.ask) {
      const l = r.ask.map(x => x.name);
      const ok = await dialog(on ? m.name + ' needs more' : 'Other mods need ' + m.name, [
        h('p', on ? 'It does not work without ' + (l.length === 1 ? 'this mod' : 'these mods') + ', which are off now.' : (l.length === 1 ? 'This mod does' : 'These ' + l.length + ' mods do') + ' not start without it. Leaving them on would stop the game from loading.'), names(l)],
        [['Cancel', false], [on ? 'Turn all on' : 'Turn all off', true, 'main']]);
      if (ok) await api('mod/set', { path: m.path, on, also: r.ask.map(x => x.path), sure: true });
    }
  } finally { await loadMods(); draw(); }
});
function addPage() {
  const bar = (name, sub, f) => h('button.row.way', { type: 'button', onclick: f }, h('div', h('div.name', name), h('div.sub', sub)));
  return plate('Add mods', null, h('button.btn.small', { onclick: () => { found = null; draw(); } }, 'Back to my mods'), h('div',
    bar('Download from Modrinth', boot.linux ? 'Opens in your browser. A 1.7.10 mod you download there is added by itself.' : 'Press Download on a mod and it goes straight into NTNH.', tryit(() => api('mod/site', { path: 'Modrinth' }))),
    bar('Download from CurseForge', boot.linux ? 'Opens in your browser. A 1.7.10 mod you download there is added by itself.' : 'Press Download or Install on a mod and it goes straight into NTNH.', tryit(() => api('mod/site', { path: 'CurseForge' }))),
    bar('Open mods folder', 'Put any mod .jar file in here to add it.', () => open('mods'))));
}
// a mod that was put in the folder shows up as soon as the player is back in the launcher
addEventListener('focus', async () => {
  if (page !== 'mods' || !mods || S.testing) return;
  const had = new Set(mods.mods.map(m => m.path));
  try { await loadMods(); } catch { return; }
  const now = mods.mods.filter(m => !had.has(m.path));
  const wrong = now.find(m => !(m.ids || []).length && !m.core), twice = now.find(m => mods.mods.some(o => o !== m && (o.ids || []).some(i => (m.ids || []).includes(i))));
  if (wrong) toast(wrong.path.slice(5) + ' is not a mod for Minecraft 1.7.10. Take it out of the folder again.', true);
  else if (twice) toast('You have ' + twice.name + ' twice now, which stops the game from starting. Take one out of the folder.', true);
  else if (now.length) toast('Added ' + (now.length > 3 ? now.length + ' mods' : now.map(m => m.name).join(', ')) + '.');
  draw();
});
const addFile = tryit(async f => { const r = await api('mod/file?name=' + encodeURIComponent(f.name), f, true); toast('Added ' + r.name + '.'); found = null; await loadMods(); draw(); });
function filePick(accept, f) { const i = h('input', { type: 'file', accept }); i.onchange = () => i.files[0] && f(i.files[0]); i.click(); }
pages.mods = () => {
  if (!S.testing) return modsPage();
  found = null;
  const p = modsPage();
  for (const x of p.children) x.inert = true;
  p.append(h('div.cover', { role: 'note' }, h('div', h('h2', 'You cannot change the status of your mods when on a testing version.'))));
  return p;
};
const modsPage = () => {
  if (found) return addPage();
  const all = mods ? mods.mods : [];
  const is = { all: () => true, on: m => m.on, off: m => !m.on, newer: m => m.update, mine: m => m.kind !== 'pack' && m.kind !== 'launcher' };
  const c = k => all.filter(is[k]).length;
  const q = modQ.toLowerCase();
  const list = (modF === 'newer' ? all.slice().sort((a, b) => (b.kind === 'added') - (a.kind === 'added')) : all).filter(is[modF]).filter(m => !q || (m.name + ' ' + m.path + ' ' + (m.ids || []).join(' ')).toLowerCase().includes(q));
  const checked = mods && new Date(mods.checked) > new Date(2020, 0);
  return plate('Mods', mods ? c('on') + ' on, ' + c('off') + ' off.' + (checked ? ' Checked for newer versions ' + ago(mods.checked) + '.' : '') : 'Reading the mods folder', [
    h('button.btn.small', { disabled: busy(), onclick: tryit(() => api('mod/check', {})) }, 'Check for newer'), h('button.btn.small', { onclick: () => { found = true; draw(); } }, 'Add mods')],
    h('div.tools', h('input', { id: 'mq', type: 'search', placeholder: 'Find a mod', 'aria-label': 'Find a mod', value: modQ, style: 'flex:1 1 180px', oninput: e => { modQ = e.target.value; draw(); } }),
      h('div.pick', [['all', 'All'], ['on', 'On'], ['off', 'Off'], ['newer', 'Newer'], ['mine', 'Yours']].map(([k, t]) => h('button', { 'aria-pressed': String(modF === k), onclick: () => { modF = k; draw(); } }, t)))),
    modF === 'newer' && list.some(m => m.kind !== 'added') ? h('p.note', 'Mods that come with NTNH do not need updating here. The pack picks the version of each mod on purpose, and newer ones can break it. They arrive with pack updates once they are ready.') : null,
    h('div', list.map(m => h('div.row' + (m.on ? '' : '.off'), h('div', { style: 'min-width:0' },
      h('div.name', m.name, m.version ? h('span.dim', { style: 'font-weight:400;font-size:14px' }, ' ' + m.version.slice(0, 40)) : null, m.kind === 'added' ? h('span.tag', 'added by you') : m.kind === 'launcher' ? h('span.tag', 'comes with the launcher') : m.kind === 'changed' ? h('span.tag', 'not the pack version') : null),
      h('div.sub.clip', { title: m.desc || '' }, m.desc ? m.desc.replace(/§./g, '').split('\n')[0] : m.path.replace('mods/', '')),
      m.update && m.kind !== 'added' ? h('div.sub', 'Newer version found (' + m.update.label + '), but ' + (m.kind === 'changed' ? 'NTNH was made with its own version.' : 'this is the one made to work with NTNH.')) : null),
      h('div.act',
        m.kind === 'changed' ? h('button.link', { disabled: busy(), onclick: tryit(() => api('mod/revert', { path: m.path })) }, 'Use pack version') : null,
        m.kind === 'added' ? h('button.link', { onclick: tryit(async () => { await api('mod/remove', { path: m.path }); toast(m.name + ' removed.'); await loadMods(); draw(); }) }, 'Remove') : null,
        !m.update ? null : m.kind === 'added' ? h('button.btn.small.main', { disabled: busy(), title: m.update.label, onclick: tryit(() => api('mod/update', { path: m.path })) }, 'Get newest')
          : h('button.link', { disabled: busy(), onclick: tryit(async () => {
            if (await dialog('Use a newer ' + m.name + '?', [h('p', 'NTNH was made and tested with the version you have. ' + m.update.label + ' could crash the game or break recipes, quests or worlds, and a server may not let you join with it.'), h('p.dim', 'Back up your worlds first. "Use pack version" puts the mod back, but cannot repair a world.')], [['Use it anyway', true], ['Keep the pack version', false, 'main']])) await api('mod/update', { path: m.path });
          }) }, 'Use newer anyway'),
        h('input.sw', { type: 'checkbox', role: 'switch', checked: m.on, 'aria-label': m.name, disabled: busy() || S.playing, onchange: e => setMod(m, e.target.checked) }))))),
    mods && !list.length ? h('p.dim', modF === 'newer' && !checked ? 'Press Check for newer to look.' : modF === 'newer' ? 'Nothing newer right now.' : 'No mods here.') : null);
};

// ---- updating the pack ----
async function loadReleases(force) {
  try { rel = await api('releases' + (force ? '?force=1' : '')); relErr = ''; } catch (e) { relErr = e.message; }
  frame();
  if (S.testing && S.version && rel && rel.update && !S.playing && !S.engine && !busy() && !relErr) await update('');
}
const update = tryit(async tag => { const q = await backupFirst(); if (q) await api('update', { tag, ...q }); });
function notes(md) {
  const out = []; let ul = null;
  const line = s => s.replace(/!\[[^\]]*\]\([^)]*\)/g, '').replace(/\[([^\]]+)\]\([^)]*\)/g, '$1').replace(/<[^>]+>/g, '').split(/\*\*([^*]+)\*\*/).map((x, i) => i % 2 ? h('b', x.replace(/`/g, '')) : x.replace(/`/g, ''));
  for (const l of (md || '').split(/\r?\n/)) {
    let m;
    if (m = l.match(/^(\s*)[*\-+] (.*)/)) { if (!ul) out.push(ul = h('ul')); ul.append(h('li', { style: 'margin-left:' + Math.min(4, m[1].replace(/ {2,4}/g, '\t').length) * 18 + 'px' }, line(m[2]))); continue; }
    ul = null;
    if (m = l.match(/^(#+)\s*(.*)/)) out.push(h(m[1].length < 3 ? 'h2' : 'h3', line(m[2])));
    else if (l.trim()) out.push(h('p', line(l)));
  }
  return h('div.notes', out);
}
let openTag = '';
pages.update = () => {
  if (S.testing && !S.version) return pages.branches();
  if (S.testing) return plate(rel && rel.update ? 'Newer test version found' : 'Test version', 'You have ' + S.version + '.', [h('button.btn.small', { disabled: busy() || S.playing, onclick: tryit(async () => { await loadReleases(true); draw(); if (relErr) throw new Error(relErr); if (!busy() && !rel.update) toast('This is the newest test version.'); }) }, 'Check again')],
    relErr ? h('p.note', relErr) : null,
    h('p', 'Changed on GitHub ' + ago(S.testAt) + '.'),
    h('p.dim', 'Found a bug? Put the version in your report: ' + S.version + '.'));
  const l = rel ? rel.list : [], up = rel && rel.update;
  const u = l.find(x => x.tag === up);
  const mine = (mods ? mods.mods : []).filter(m => m.kind === 'added' && m.on).length;
  const versions = (title, list) => !list.length ? null : h('div', h('h2', { style: 'margin-bottom:8px' }, title), list.map(x => h('div', h('div.row', h('div', h('div.name', x.beta ? x.name : x.version, isMine(x) ? h('span.tag', 'installed') : x.pre ? h('span.tag', 'test version') : null), x.beta ? h('div.sub', nextText) : null, h('div.sub', x.beta ? 'Changed ' + ago(x.at) + '.' : day(x.at))),
      h('div.act', x.beta ? null : h('button.link', { 'aria-expanded': String(openTag === x.tag), onclick: () => { openTag = openTag === x.tag ? '' : x.tag; draw(); } }, openTag === x.tag ? 'Hide notes' : 'Notes'),
        h('button.btn.small', { disabled: busy() || S.playing, onclick: tryit(async () => {
          if (isMine(x) && !(x.beta && up === x.tag)) return api('repair', {});
          if (x.beta) { if (isMine(x) || await dialog('Install the ' + x.name + '?', h('p', 'Worlds played on it can lose blocks and items if you go back to ' + S.version + '. Copy them first.'), [['Cancel', false], ['Install', true, 'main']])) update(x.tag); return; }
          const older = new Date(x.at) < new Date((l.find(isMine) || { at: 0 }).at);
          if (!older || await dialog('Go back to ' + x.version + '?', h('p', 'Worlds played on a newer version can lose blocks and items when opened in an older one. Copy them first.'), [['Cancel', false], ['Go back', true, 'main']])) update(x.tag);
        }) }, isMine(x) ? x.beta && up === x.tag ? 'Update' : 'Repair files' : 'Install'))), openTag === x.tag ? h('div', { style: 'padding:4px 14px 14px' }, notes(x.notes)) : null)));
  return plate(up ? upName() : rel ? 'NTNH is up to date' : 'Update', 'You have ' + S.version + '.', [
    h('button.btn.small', { disabled: busy(), onclick: tryit(async () => { await loadReleases(true); draw(); if (relErr) throw new Error(relErr); }) }, 'Check again'),
    up ? h('button.btn.main.big', { disabled: busy() || S.playing, onclick: () => update(up) }, 'Update everything') : null],
    relErr ? h('p.note', relErr) : null,
    h('div',
      S.testing ? null : toggle('Back up my worlds first', 'The last 3 automatic backups of each world are kept. You find them in Worlds and servers.', !S.settings.noBackup, v => setOpt('noBackup', !v)),
      toggle('Keep my turned-off mods off', null, S.settings.keepDisabled, v => setOpt('keepDisabled', v)),
      toggle('Keep mods I added', !S.settings.dropAdded ? (mine ? 'You have ' + plural(mine, 'mod') + ' of your own. ' : '') + 'Mods that are not part of NTNH are never replaced or removed by an update.' : 'The next update switches them off. They are not deleted, so you can switch them on again in Mods.', !S.settings.dropAdded, async v => { await setOpt('dropAdded', !v); draw(); }),
      toggle('Keep my config changes', null, S.settings.keepConfig, v => setOpt('keepConfig', v)),
      toggle('Show test versions', 'Pre-releases can break worlds.', S.settings.prereleases, async v => { await setOpt('prereleases', v); await loadReleases(); draw(); })),
    S.undo ? h('div.row', h('div', h('div.name', S.undo.label), h('div.sub', 'Done ' + ago(S.undo.at) + '.')), h('button.btn', { disabled: busy() || S.playing, onclick: tryit(async () => { if (await dialog('Undo "' + S.undo.label + '"?', h('p', 'The pack files go back to how they were before. If you already played a world on the newer version, make a copy of it first: newer blocks can disappear from it.'), [['Cancel', false], ['Undo', true, 'main']])) { const q = await backupFirst(true); if (q) await api('undo', q); } }) }, 'Undo')) : null,
    u && u.notes ? h('div', h('h2', 'What is new'), notes(u.notes)) : null,
    versions('All versions', l.filter(x => !x.beta && (!x.pre || S.settings.prereleases || isMine(x)))),
    versions('Beta versions', l.filter(x => x.beta && (S.settings.prereleases || isMine(x)))));
};

// ---- sharing ----
const PARTS = [
  ['mods', 'Mods', 'Which are on or off, versions you changed, mods you added', s => s.mods],
  ['config', 'Mod config', 'Every setting you changed from the pack', s => s.config && s.config.length],
  ['graphics', 'Graphics', 'Render distance, field of view, shader choice and all its settings', s => s.graphics],
  ['memory', 'Memory', 'How much RAM the game gets', s => s.ram],
  ['controls', 'Controls', 'Key binds and mouse', s => s.controls],
  ['sound', 'Sound', 'Volume sliders', s => s.sound],
  ['resourcePacks', 'Resource packs', 'Which ones are active', s => s.resourcePacks],
  ['servers', 'Servers', 'Your server list, including addresses', s => s.servers && s.servers.length]];
const PRE = { Everything: PARTS.map(p => p[0]), 'Mods and config': ['mods', 'config'], 'Game settings': ['graphics', 'memory', 'controls', 'sound', 'resourcePacks'] };
let sh = { parts: Object.fromEntries(PRE.Everything.map(k => [k, true])), name: null, made: null, sig: '' };
function partsList(s, box) {
  const have = PARTS.filter(p => p[3](s) && !(S.testing && p[0] === 'mods'));
  if (!box.parts) box.parts = Object.fromEntries(have.map(p => [p[0], true]));
  const grid = h('div.grid2', { style: 'margin:8px 0' }, have.map(p => toggle(p[1], summary(p[0], s) || p[2], box.parts[p[0]], v => box.parts[p[0]] = v)));
  // A mod is a program, so say which ones come along and from whom before anything is downloaded.
  const get = have.some(p => p[0] === 'mods') ? [...(s.mods.added || []), ...Object.values(s.mods.changed || {}).map(o => ({ ...o.source, path: o.path }))] : [];
  return get.length ? [grid, h('div', h('h3', 'Mods it downloads'), names(get.map(m => m.path.split('/').pop() + ' from ' + from(m.url))), h('p.dim', 'Only use a setup from someone you trust.'))] : grid;
}
function from(u) { const x = new URL(u), p = x.pathname.split('/'); return /github/.test(x.hostname) ? 'github.com/' + p[1] + '/' + p[2] : x.hostname === 'cdn.modrinth.com' ? 'Modrinth' : x.hostname.endsWith('forgecdn.net') ? 'CurseForge' : x.hostname; }
function summary(k, s) {
  if (k === 'mods') { const m = s.mods, a = (m.added || []).length, c = Object.keys(m.changed || {}).length; return [plural((m.off || []).length, 'mod') + ' off', a && a + ' added', c && plural(c, 'other version')].filter(Boolean).join(', '); }
  if (k === 'config') return plural(s.config.length, 'file') + ' with changes';
  if (k === 'memory') return gb(s.ram);
  if (k === 'servers') return s.servers.map(x => x.name).join(', ');
  if (k === 'graphics' && s.graphics.shader) return 'Shader: ' + s.graphics.shader;
}
const readSetup = tryit(async (b, f) => f(await api('share/open', b, true)));
function openers(f) {
  return [h('button.btn', { onclick: () => filePick('.ntnh', x => readSetup(x, f)) }, 'Open setup file'),
    h('button.btn', { onclick: async () => {
      const t = h('textarea', { rows: 5, placeholder: 'NTNH1:', 'aria-label': 'Setup code' });
      if (await dialog('Paste the setup code', t, [['Cancel', false], ['Open', true, 'main']]) && t.value.trim()) readSetup(t.value, f);
    } }, 'Paste a code')];
}
async function offer(s) {
  const box = {};
  const body = [h('p', 'Made for NTNH ' + s.pack + ' ' + ago(s.made) + '.' + (s.pack !== S.version ? ' You have ' + S.version + ', so update first if you want an exact match.' : '')), h('p.dim', 'Choose what to use. You can undo it afterwards.' + (S.testing ? ' Its mods are left out, because you are on the testing version.' : '')), partsList(s, box)];
  if (await dialog('Setup from ' + (s.name || 'a friend'), body, [['Cancel', false], ['Use this setup', true, 'main']])) await tryit(() => api('share/apply', { setup: s, parts: box.parts }))();
}
const make = tryit(async () => {
  const sig = JSON.stringify([sh.parts, sh.name]);
  if (sh.made && sh.sig === sig) return sh.made;
  const m = await api('share/make', { name: sh.name == null ? S.player : sh.name, parts: sh.parts });
  sh.made = m; sh.sig = sig; draw();
  return m;
});
const serverSteps = c => h('div.note', { style: 'margin-top:12px' },
  h('p', h('b', c.path.split(/[\\/]/).pop()), ' is in your Downloads. What to do with it:'),
  h('ol.steps', ['Stop the server.', 'Check that the server runs NTNH ' + c.version + ', the same as you.', 'Make a copy of the server\'s config folder, in case you want to go back.', 'Put the config folder from the zip into the server\'s main folder, the one with server.properties, and let it replace the files there. On a rented server, use your host\'s file manager.', 'Start the server.'].map(t => h('li', t))),
  h('p', 'It replaces the server\'s own settings. Players need the same config: send them your setup file from above.'),
  c.changed.length ? h('details', h('summary', plural(c.changed.length, 'file') + ' changed from a fresh NTNH'), names(c.changed)) : null,
  c.hidden.length ? h('div', h('p', 'Left out because they may hold a password or key:'), names(c.hidden)) : null);
pages.share = () => {
  const on = k => PRE[k].length === Object.values(sh.parts).filter(Boolean).length && PRE[k].every(x => sh.parts[x]);
  const any = Object.values(sh.parts).some(Boolean), m = sh.made;
  return plate('Share your setup', null, null,
    h('div.pick', Object.keys(PRE).map(k => h('button', { 'aria-pressed': String(on(k)), onclick: () => { for (const p in sh.parts) sh.parts[p] = PRE[k].includes(p); sh.made = null; draw(); } }, k))),
    h('div.grid2', PARTS.map(p => toggle(p[1], p[2], sh.parts[p[0]], v => { sh.parts[p[0]] = v; sh.made = null; draw(); }))),
    h('label', { style: 'display:block' }, h('span.dim', 'Your name on it'), h('br'), h('input', { id: 'shn', type: 'text', maxlength: 40, value: sh.name == null ? S.player || '' : sh.name, oninput: e => { sh.name = e.target.value; sh.made = null; }, style: 'width:min(320px,100%)' })),
    h('div.tools',
      h('button.btn.main', { disabled: !any, onclick: async () => { const m = await make(); if (m) tryit(async () => { await api('share/save', { name: sh.name == null ? S.player : sh.name, code: m.code }); toast('Saved to Downloads. Send that file to your friend.'); })(); } }, 'Save setup file'),
      h('button.btn', { disabled: !any, onclick: async () => { const m = await make(); if (!m) return; try { await navigator.clipboard.writeText(m.code); } catch { const t = h('textarea', { value: m.code }); document.body.append(t); t.select(); document.execCommand('copy'); t.remove(); } toast(m.code.length > 1900 ? 'Code copied. It is too long for one Discord message, so the file is easier.' : 'Code copied. Paste it to your friend.'); } }, 'Copy as code')),
    m ? h('div',
      m.private.length ? h('p.note', m.private.join(', ') + ' stays on this computer. It is a private build that may not be passed on, so it is always left out.') : null,
      m.home.length ? h('p.note', m.home.join(', ') + (m.home.length === 1 ? ' only works' : ' only work') + ' on your own network. Friends elsewhere need your public address instead.') : null,
      m.left.length ? h('div.note', h('p', 'No download page is known for these, so the setup only names them. Send the files yourself if you are allowed to:'), names(m.left)) : null,
      m.hidden.length ? h('div.note', h('p', 'Left out because they may hold a password or key:'), names(m.hidden)) : null) : null,
    h('div', h('h2', 'Copy config for server'), h('p.dim', { style: 'margin:4px 0 10px' }, 'Your config folder in a zip, for a server you run. Personal settings and private mods stay out.'),
      h('div.tools', h('button.btn', { disabled: !S.installed || shutNow(), onclick: tryit(async () => { sh.server = await api('share/server', {}); toast('Saved to Downloads.'); draw(); }) }, 'Copy config for server')), sh.server ? serverSteps(sh.server) : null),
    h('div', h('div.head', { style: 'padding:0 0 8px' }, h('h2', 'Screenshots'), shots && shots.length ? h('button.btn.small', { onclick: () => go('shots') }, 'See all ' + shots.length) : null),
      shots && shots.length ? h('div.shots', shots.slice(0, 3).map(shotCard)) : h('p.dim', 'None yet. Press F2 in the game to take one.')),
    h('div', h('h2', 'Use a setup from a friend'), h('div.tools', { style: 'margin-top:10px' }, openers(offer))));
};

// ---- screenshots, part of Share ----
let shots = null;
async function loadShots() { if (S.installed) shots = await api('shots'); }
const pic = (kind, x) => kind + '/' + encodeURIComponent(x.name) + '?' + Date.parse(x.at);
const shotCard = x => h('button.shot', { onclick: () => showShot(x), oncontextmenu: e => shotMenu(e, x), 'aria-label': 'Screenshot from ' + day2(x.at) }, h('img', { src: pic('thumb', x), loading: 'lazy', alt: '', draggable: 'false' }), h('span', ago(x.at)));
const copyShot = tryit(async x => {
  // The clipboard only takes PNG, which is what the game makes.
  const make = async () => { const b = await (await fetch(pic('shot', x))).blob(); if (b.type === 'image/png') return b; const c = document.createElement('canvas'), m = await createImageBitmap(b); c.width = m.width; c.height = m.height; c.getContext('2d').drawImage(m, 0, 0); return new Promise(r => c.toBlob(r, 'image/png')); };
  await navigator.clipboard.write([new ClipboardItem({ 'image/png': make() })]);
  toast('Copied.');
});
// The small menu under the right mouse button.
function closeMenu() { const m = $('#ctx'); if (m) m.remove(); }
function shotMenu(e, x) {
  e.preventDefault(); closeMenu();
  const item = (t, f) => h('button', { role: 'menuitem', onclick: () => { closeMenu(); f(); } }, t);
  const m = h('div', { id: 'ctx', role: 'menu' }, item('Copy', () => copyShot(x)), item('Open file', () => openShot(x)));
  ($('dialog[open]') || document.body).append(m); // a dialog lies above everything outside it
  m.style.left = Math.min(e.clientX, innerWidth - m.offsetWidth - 6) + 'px'; m.style.top = Math.min(e.clientY, innerHeight - m.offsetHeight - 6) + 'px';
  m.firstChild.focus({ focusVisible: false });
}
document.addEventListener('pointerdown', e => { if (!e.target.closest('#ctx')) closeMenu(); }, true);
document.addEventListener('keydown', e => { if (e.key === 'Escape' && $('#ctx')) { e.preventDefault(); e.stopPropagation(); closeMenu(); } }, true);
document.addEventListener('wheel', closeMenu, { passive: true });
addEventListener('blur', closeMenu);
const openShot = tryit(x => api('shot/open', { name: x.name }));
// New ones show up by themselves, also while the game runs.
async function watchShots() {
  if (page !== 'shots' && page !== 'share' || !shots) return;
  const key = l => l.map(x => x.name + x.at).join('|'), old = key(shots);
  await loadShots();
  if (key(shots) !== old) draw();
}
async function showShot(x) {
  for (;;) {
    const i = shots.findIndex(y => y.name === x.name); if (i < 0) return;
    const v = await dialog(day2(x.at), h('img.big', { src: pic('shot', x), alt: 'Screenshot', oncontextmenu: e => shotMenu(e, x) }), [['Open file', 'file', 'left'], [i > 0 ? 'Newer' : null, 'prev'], [i < shots.length - 1 ? 'Older' : null, 'next'], ['Copy', 'copy', 'main'], ['Close', 0]].filter(b => b[0]));
    if (v === 'prev') x = shots[i - 1] || x; else if (v === 'next') x = shots[i + 1] || x; else if (v === 'file') await openShot(x); else if (v === 'copy') await copyShot(x); else return;
  }
}
pages.shots = () => plate('Screenshots', shots ? shots.length ? plural(shots.length, 'screenshot') + '. Right-click one to copy it.' : 'None yet. Press F2 in the game to take one.' : null,
  [h('button.btn.small', { onclick: () => open('screenshots') }, 'Open folder'), h('button.btn.small', { onclick: () => go('share') }, 'Back to Share')],
  h('div.shots', (shots || []).map(shotCard)));

// ---- testing mode ----
let testing = null;
async function switched() { S = await api('state'); rel = places = mods = null; relErr = ''; frame(); draw(); await refresh(); if (page !== 'home') await loadPlaces(); if (S.testing || S.settings.checkUpdates) await loadReleases(); draw(); }
const testWarn = () => dialog('Turn on testing mode?', [h('p', 'Test versions run in a second copy of NTNH. It reuses the files you already have and downloads only what is different.'), h('p', 'They can crash or damage a world. That is why your regular worlds stay out of it, but you can copy one over in Worlds and servers.')], [['Cancel', false], ['Turn it on', true, 'main']]);
const setTesting = tryit(async on => {
  try {
    const had = testing && testing.have;
    if (on && !had && !await testWarn()) return;
    await api('testing', { on });
    if (on && !had) page = 'branches';
    await switched(); toast(on ? had ? 'Testing mode is on.' : 'Testing mode is on. Pick what you want to test.' : 'Back to your regular game.');
  } finally { draw(); }
});
let branches = null, brErr = '', brOpen = '';
async function loadBranches(force) { try { branches = await api('testing/branches' + (force ? '?force=1' : '')); brErr = ''; } catch (e) { brErr = e.message; } }
const testName = () => { const b = (branches || []).find(x => x.ref === S.testRef); return b ? b.name : S.testName || S.testRef.replace(/^[^/]*\//, ''); };
const nextText = 'Everything being added for the next release. It changes often and can have bugs.';
const upName = () => { const u = rel.list.find(x => x.tag === rel.update); return u && u.beta ? 'A newer ' + u.name + ' is out' : 'NTNH ' + rel.update + ' is out'; };
const isMine = x => x.beta ? S.beta : x.tag === S.version;
const useBranch = tryit(async b => {
  if (!S.testing) { if (!(testing && testing.have) && !await testWarn()) return; await api('testing', { on: true }); await switched(); }
  await api('testing/use', { ref: b.ref });
});
pages.branches = () => plate('Testing settings', S.version ? null : 'Pick what you want to test.', h('button.btn.small', { disabled: busy(), onclick: tryit(async () => { await loadBranches(true); draw(); if (brErr) throw new Error(brErr); }) }, 'Check again'),
  brErr ? h('p.note', brErr) : null,
  !branches && !brErr ? h('p.dim', 'Looking on GitHub') : null,
  h('div', (branches || []).map(b => {
    const open = brOpen === b.ref, mine = S.version && S.testRef === b.ref;
    return h('div.branch', h('button.row', { 'aria-expanded': String(open), onclick: () => { brOpen = open ? '' : b.ref; draw(); } }, h('div.name', b.ref, mine ? h('span.tag', 'in use') : null), h('div.sub', b.name)),
      open ? h('div.more', b.next ? h('p', nextText) : b.desc ? h('p.desc', b.desc) : h('p.dim', 'No description yet.'), h('p.dim', 'Changed ' + ago(b.at) + '.'),
        h('button.btn.main', { disabled: mine || busy() || S.playing || S.engine, onclick: () => useBranch(b) }, mine ? 'In use' : 'Use')) : null);
  })));

// ---- settings ----
const JAVAS = ['25', '21']; // the first is the default
const setJava = async q => { try { await api('java', q); } catch (e) { toast(e.message, true); } S = await api('state').catch(() => S); draw(); };
const argsBox = () => {
  const own = h('p.dim', { style: 'margin:6px 0 0;overflow-wrap:anywhere;user-select:text;-webkit-user-select:text' });
  const tell = () => { own.replaceChildren(S.settings.extraJavaArgs.trim() ? 'Used together with:' : 'Default:', ...S.javaArgs.split(' ').flatMap(x => [' ', h('span', { style: 'white-space:nowrap' }, x)])); };
  tell();
  return h('div', h('h2', 'Java arguments'), h('p.dim', { style: 'margin:4px 0 6px' }, 'Yours are added after the default ones. Leave this empty unless you know what you are adding.'),
    h('input', { id: 'ja', type: 'text', value: S.settings.extraJavaArgs, 'aria-label': 'Java arguments', style: 'width:100%', onchange: async e => { await setOpt('extraJavaArgs', e.target.value); S = await api('state').catch(() => S); tell(); } }), own);
};
const javaPath = (title, path, modern) => h('div', { style: 'margin-top:8px' }, h('div', title), h('div.tools', { style: 'margin-top:4px' },
  h('input', { type: 'text', value: path || '', placeholder: 'Downloaded by the launcher', 'aria-label': title, style: 'flex:1', disabled: busy() || S.playing, onchange: e => setJava({ modern, path: e.target.value }) }),
  h('button.btn.small', { disabled: busy() || S.playing, onclick: () => setJava({ modern, pick: true }) }, 'Pick a folder')));
let others = null, bring = { worlds: true, mods: true, settings: true, packs: true };
pages.settings = () => {
  const s = S.settings, max = Math.max(4096, Math.min(16384, Math.floor(S.totalRam * .75 / 512) * 512));
  const out = h('b.num', gb(s.ram));
  const tip = r => r < 4096 ? 'Low for this pack. Expect stutter.' : r > S.totalRam * .6 ? 'This leaves little for the rest of your computer.' : 'Good for this pack.';
  const hint = h('p.dim', tip(s.ram));
  return plate('Settings', null, null,
    h('div', h('h2', 'Memory for the game'), h('div', { style: 'display:flex;gap:16px;align-items:center;margin-top:6px' }, h('input', { type: 'range', min: 2048, max, step: 512, value: Math.min(s.ram, max), 'aria-label': 'Memory', oninput: e => { out.textContent = gb(+e.target.value); hint.textContent = tip(+e.target.value); }, onchange: e => setOpt('ram', +e.target.value) }), out), hint),
    S.testing ? null : toggle('Low-end PC mode', (S.totalRam < 9000 ? 'Recommended for this computer. ' : '') + 'Shorter view, simple graphics, no shaders, no clouds, few particles, 60 FPS limit and less memory. Turning it off puts your own settings back.', !!S.low, tryit(async v => { try { await api('lowend', { on: v }); toast(v ? 'Low-end PC mode is on.' : 'Your own settings are back.'); } finally { S = await api('state'); draw(); } }), busy() || S.playing || S.engine),
    toggle('Modern Java (LWJGL3ify)', 'Runs the game on a newer Java, which is usually smoother. Turn it off if the game does not start.', s.modern !== false, setModern, busy() || S.playing),
    boot.mac || boot.linux ? null : toggle('Borderless full screen', s.modern === false ? 'Needs Modern Java.' : 'Press F11 in the game to leave it.', !!S.borderless && s.modern !== false, tryit(async v => { try { await api('borderless', { on: v }); S.borderless = v; } finally { draw(); } }), busy() || S.playing || s.modern === false),
    h('div', h('h2', { style: 'margin-bottom:6px' }, 'When the game starts'), h('div.pick', [['minimize', 'Minimize launcher'], ['stay', 'Leave it open'], ['close', 'Close it']].map(([k, t]) => h('button', { 'aria-pressed': String(s.onLaunch === k), onclick: async () => { await setOpt('onLaunch', k); draw(); } }, t)))),
    h('div', h('h2', { style: 'margin-bottom:6px' }, 'Background picture changes every'), h('div.pick', [10, 20, 30, 60].map(n => h('button', { 'aria-pressed': String(s.slideSeconds === n), onclick: async () => { await setOpt('slideSeconds', n); slideAgain(); draw(); } }, n + ' seconds')))),
    toggle('Slow camera movement', null, !s.still, async v => { await setOpt('still', !v); const el = $('#bg').firstElementChild; el.getAnimations().forEach(x => x.cancel()); drift(el); }),
    toggle('Look for updates when the launcher opens', null, s.checkUpdates, v => setOpt('checkUpdates', v)),
    S.testing ? null : h('div', h('h2', 'Bring over an NTNH you already have'), h('p.dim', { style: 'margin:4px 0 10px' }, 'Copies from CurseForge, Prism or Modrinth.'),
      others === null ? h('div.tools', h('button.btn', { onclick: tryit(async () => { others = undefined; draw(); try { others = await api('others'); } catch (e) { others = null; draw(); throw e; } draw(); }) }, 'Find it')) : others === undefined ? h('p.dim', 'Looking') : [
        h('div.grid2', { style: 'margin-bottom:8px' }, [['worlds', 'Worlds and maps'], ['mods', 'My mods', 'What is on or off, and extra mods'], ['settings', 'Settings', 'Graphics, shader settings, keys, config, server list'], ['packs', 'Shader and resource packs']].map(([k, t, d]) => toggle(t, d, bring[k], v => bring[k] = v))),
        others.length ? others.map(o => h('div.row', h('div', h('div.name', o.name), h('div.sub', (o.version ? 'NTNH ' + o.version + ', ' : '') + plural(o.worlds, 'world') + ' (' + bytes(o.bytes) + ')'), h('div.sub', o.path)), h('button.btn.main', { disabled: busy(), onclick: tryit(() => api('bring', { path: o.path, parts: bring })) }, 'Bring over'))) : h('p.dim', 'None found in the usual places.'),
        h('form.tools', { onsubmit: e => { e.preventDefault(); tryit(async () => { others = others.concat(await api('others?path=' + encodeURIComponent($('#op').value))); draw(); })(); } }, h('input', { id: 'op', type: 'text', placeholder: 'Or paste its folder path', 'aria-label': 'Folder path', style: 'flex:1' }), h('button.btn', 'Look there'))]),
    S.testing ? null : h('div', h('h2', { style: 'margin-bottom:8px' }, 'Mod config'), h('button.btn', { onclick: () => { cMod = cHits = cRec = null; cQ = ''; cOnly = false; go('config'); } }, 'Change mod config settings')),
    h('div', h('h2', { style: 'margin-bottom:8px' }, 'Folders'), h('div.tools', [['game', 'Game'], ['mods', 'Mods'], ['shaderpacks', 'Shaders'], ['resourcepacks', 'Resource packs'], ['screenshots', 'Screenshots'], ['crash-reports', 'Crash reports'], ['log', 'Launcher log']].map(([k, t]) => h('button.btn.small', { onclick: () => open(k) }, t)))),
    s.modern === false ? null : h('div', h('h2', { style: 'margin-bottom:6px' }, 'Java version for LWJGL3ify'), h('div.pick', JAVAS.map(v => h('button', { 'aria-pressed': String(!s.modernPath && (s.modernJava || JAVAS[0]) === v), disabled: busy() || S.playing, onclick: () => setJava({ version: v }) }, 'Java ' + v))),
      s.modernPath ? h('p.dim', 'Your own Java below is used. Pick a version to go back to a downloaded one.') : null),
    h('div', h('h2', 'Your own Java'), h('p.dim', { style: 'margin:4px 0 6px' }, 'Leave these empty to use the Java that the launcher downloads.'),
      s.modern === false ? null : javaPath('For LWJGL3ify, Java 17 or newer', s.modernPath, true),
      javaPath(s.modern === false ? 'Java 8, runs the game' : 'Java 8, only starts the newer one', s.javaPath, false)),
    argsBox(),
    h('div', h('h2', { style: 'margin-bottom:8px' }, 'Testing'),
      toggle('Testing mode', S.testing ? S.version ? 'You are on test version ' + S.version + '.' : 'Nothing picked yet.' : 'Play test versions in a separate copy, with its own worlds.', !!S.testing, setTesting, busy() || S.playing || S.engine),
      testing && testing.have && !S.testing ? h('div.tools', { style: 'margin-top:8px' }, h('button.link', { disabled: busy() || S.playing || S.engine, onclick: tryit(async () => { if (await dialog('Delete the testing copy?', h('p', (testing.count ? 'This also deletes the ' + plural(testing.count, 'world') + ' in it. ' : '') + 'Your regular game is not touched. You can set up a new testing copy at any time.'), [['Cancel', false, 'main'], ['Delete it', true]])) await api('testing/delete', {}); }) }, 'Delete the testing copy')) : null),
    newsOf().length ? h('div', h('button.row.fold', { 'aria-expanded': String(newsOpen), onclick: () => { newsOpen = !newsOpen; draw(); } }, h('div.name', "What's new in the launcher " + S.launcher)),
      newsOpen ? h('div.folded', { style: 'padding:8px 14px' }, notes(newsOf()[0][1]), newsOf().length > 1 ? h('button.link', { onclick: allNews }, 'Older versions') : null) : null) : null,
    h('div', h('h2', 'Help'), h('div.tools', { style: 'margin-top:8px' }, h('button.btn.small', { onclick: () => open('url', 'https://discord.gg/wtNVzeE5QB') }, 'NTNH Discord'), h('button.btn.small', { onclick: () => open('url', 'https://ntnewhorizons.com/') }, 'NTNH website'), h('button.btn.small', { onclick: () => crashHelp() }, 'Crash helper'), h('button.btn.small', { onclick: () => open('url', 'https://github.com/NTNewHorizons/NTNH/issues') }, 'Report a pack bug'))),
    h('p.dim', 'NTNH Launcher ' + S.launcher + '. Nuclear Tech: New Horizons and its artwork are by Bufka2011 and the NTNH team. ' + S.engineName + ' (GPL-3.0) runs underneath and handles sign-in. LWJGL3ify is by eigenraven and the GTNH team. Not made or endorsed by Mojang or Microsoft. ', h('button.link', { onclick: tryit(async () => { const l = await api('licenses'); await dialog('Licenses', h('p', { style: 'white-space:pre-wrap;overflow-wrap:anywhere' }, l.text), [['Close', 0, 'main']]); }) }, 'Licenses')));
};

// ---- mod config ----
const configRefresh = async () => { if (cVeh && !vDraft) cVeh = await api('conf/vehicles').catch(() => null); if (cRec) { const e = rEdit; const x = await api('conf/recipes?path=' + encodeURIComponent(cRec.path)).catch(() => null); if (x) { rTake(x); rEdit = e; } else cRec = null; } await loadConf(); if (cMod) await cLoad(cMod.id).catch(() => { cMod = null; }); if (cHits) cFind(); };
let conf = null, cMod = null, cQ = '', cOnly = false, cHits = null, cT = 0, cFold = {};
async function loadConf() { if (S.installed) conf = await api('conf'); }
const cLoad = async id => { cMod = await api('conf/mod?id=' + encodeURIComponent(id)); };
const cTop = () => { const s = $('#page .scroll'); if (s) s.scrollTop = 0; };
const cGo = tryit(async id => { cQ = ''; cOnly = false; cHits = null; cRec = cVeh = vDraft = null; cT++; if (id) { await cLoad(id); cFold = {}; } else cMod = null; draw(); cTop(); });
const cFind = tryit(async () => {
  const q = cQ.trim(), n = ++cT;
  if (!q && !cOnly) { cHits = null; return draw(); }
  const r = await api('conf/search?q=' + encodeURIComponent(q) + (cMod ? '&mod=' + encodeURIComponent(cMod.id) : ''));
  if (n !== cT) return; // a newer search is on its way
  if (cOnly && q) r.hits = r.hits.filter(x => x.pack != null);
  cHits = r; draw();
});
let cWait;
let cAll = false;
const cType = v => { cQ = v; cAll = false; clearTimeout(cWait); cWait = setTimeout(cFind, 250); };
// Swaps one row in place, so typing and scrolling elsewhere are left alone.
async function cSet(p, it, value, row) {
  try {
    const n = await api('conf/set', { path: p, key: it.key, value });
    delete it.pack; Object.assign(it, n);
    loadConf().catch(() => {});
  } catch (e) { toast(e.message, true); }
  row.replaceWith(cRow(p, it));
}
function cRow(p, it) {
  const shut = busy(), id = { 'aria-label': it.name, disabled: shut };
  let row;
  const set = v => { if (v !== it.value) cSet(p, it, v, row); };
  const enter = e => { if (e.key === 'Enter') e.target.blur(); };
  const range = it.min && it.max ? it.min + ' to ' + it.max : it.min ? it.min + ' or more' : it.max ? it.max + ' or less' : '';
  const box = it.type === 'bool' ? h('input.sw.tf', { type: 'checkbox', role: 'switch', checked: it.value === 'true', ...id, onchange: e => set(String(e.target.checked)) })
    : it.options ? h('select', { ...id, onchange: e => set(e.target.value) }, it.options.map(o => h('option', { value: o, selected: o === it.value }, o)))
    : it.type === 'list' ? h('textarea', { ...id, value: it.value, rows: Math.min(8, Math.max(2, it.value.split('\n').length)), placeholder: 'One per line', onchange: e => set(e.target.value) })
    : h('input', { type: 'text', ...id, inputmode: it.type === 'int' || it.type === 'num' ? 'decimal' : null, value: it.value, onchange: e => set(e.target.value), onkeydown: enter });
  const was = it.pack == null ? null : it.type === 'bool' ? (it.pack === 'true' ? 'True' : 'False') : it.type === 'list' ? 'a different list' : it.pack === '' ? 'empty' : it.pack.length > 60 ? it.pack.slice(0, 60) + '...' : it.pack;
  return row = h('div.row.conf' + (it.type === 'list' || it.type === 'text' && !it.options && it.value.length > 24 || it.type === 'nums' ? '.long' : ''), h('div', { title: it.raw },
    h('div.name', it.name),
    it.note || range ? h('div.sub', it.note, range ? (it.note ? ' ' : '') + '(' + range + ')' : '') : null,
    was != null ? h('div.sub', h('span.tag', { style: 'margin:0' }, 'Changed'), ', the pack has ' + was + '. ', h('button.link', { disabled: shut, onclick: () => cSet(p, it, null, row) }, 'Use pack value')) : null),
    h('div.act', box));
}
const shutNow = busy; // the game may be open: a change waits for its next start
const textWord = () => shutNow() ? 'View as text' : 'Edit as text';
const cText = tryit(async (path, typed) => {
  const f = await api('conf/file?path=' + encodeURIComponent(path)), t = h('textarea.code', { rows: 20, spellcheck: false, 'aria-label': 'File text', value: typed ?? f.text, readonly: shutNow() });
  setTimeout(() => { t.focus(); t.setSelectionRange(0, 0); t.scrollTop = 0; });
  if (shutNow()) return dialog(f.name, [h('p.dim', 'You can look, but not change it while the launcher is busy.'), t], [['Close', false, 'main']]);
  if (!await dialog(f.name, t, [['Cancel', false], ['Save', true, 'main']]) || t.value === f.text) return;
  try { await api('conf/text', { path, text: t.value }); } catch (e) { toast(e.message, true); return cText(path, t.value); }
  toast('Saved.'); refresh();
});
const cReset = tryit(async f => {
  if (!await dialog('Put this file back?', h('p', f.title + ' goes back to how NTNH ships it. Every change in it is lost.'), [['Cancel', false], ['Put it back', true, 'main']])) return;
  await api('conf/text', { path: f.path }); toast('Back to the pack version.'); refresh();
});
const cBack = tryit(async f => {
  if (!await dialog('Back to the original?', h('p', 'The game goes back to HBM\'s own ' + f.title + ' list, and your changes to it are undone. Your file is kept in the launcher\'s "removed" folder.'), [['Cancel', false], ['Use the original', true, 'main']])) return;
  await api('conf/switch', { path: f.path, on: false }); if (cRec) await rOpen(f.path); refresh();
});
const isRec = f => /^config\/hbmRecipes\//.test(f.path);
const cBy = (l, f) => { const m = new Map(); for (const x of l) { const k = f(x); m.has(k) ? m.get(k).push(x) : m.set(k, [x]); } return [...m.values()]; };
const cShow = f => h('button.link', { onclick: () => open('file', f.path), title: 'Opens the folder with this file selected' }, 'Show in folder');
const cTools = f => h('div.act', cShow(f), h('button.link', { onclick: () => cText(f.path) }, textWord()),
  f.changed && f.pack ? h('button.link', { disabled: busy(), onclick: () => cReset(f) }, 'Reset') : null);
function cSec(key, title, sub, rows, many) {
  const on = cFold[key] ?? !many, box = h('div.folded', { hidden: !on });
  let full = false;
  const fill = () => { if (!full) { full = true; box.append(...rows()); } };
  if (on) fill();
  const b = h('button.row.fold', { 'aria-expanded': String(on), onclick: () => { const o = box.hidden; if (o) fill(); box.hidden = !o; cFold[key] = o; b.setAttribute('aria-expanded', String(o)); } }, h('div', h('div.name', title), sub ? h('div.sub', sub) : null));
  return [b, box];
}
function cMods() {
  const g = cMod, real = g.files.filter(f => !f.example), ex = g.files.filter(f => f.example || f.twin), out = [];
  const many = real.reduce((n, f) => n + f.items.length, 0) > 30;
  for (const f of real.filter(f => f.things)) out.push(h('div.cfile', h('div', h('h2', 'Recipes'), h('div.sub', null)), cTools(f)),
    h('button.row.pickrow', { onclick: vOpen }, h('div', h('div.name', 'Vehicle and part recipes', f.changed ? h('span.tag', f.changed + ' changed') : null), h('div.sub', plural(f.things, 'recipe')))));
  const own = real.filter(f => !f.twin && !isRec(f) && !f.things), jump = [...own.map(f => f.title), ex.length ? 'Recipes' : null].filter(Boolean);
  if (many && jump.length > 2) out.push(h('div.jump', h('span.dim', 'Jump to'), jump.map(t => h('button.link', { onclick: () => [...document.querySelectorAll('.cfile h2')].find(x => x.textContent === t).scrollIntoView() }, t))));
  for (const f of own) {
    out.push(h('div.cfile', h('div', h('h2', f.title), h('div.sub', f.hint ? f.hint + '. ' : '', f.title === f.name ? null : h('span', 'File: ' + f.name))), cTools(f)));
    if (!f.items.length) { out.push(h('p.dim', 'A list without simple settings. Change it with Edit as text or in the folder.')); continue; }
    const secs = cBy(f.items, it => it.section || '');
    if (/hbmMachines/.test(f.path)) secs.sort((a, b) => a[0].section.localeCompare(b[0].section));
    for (const s of secs) {
      const n = s.filter(it => it.pack != null).length;
      out.push(...cSec(f.path + s[0].section, [s[0].section || (secs.length > 1 ? 'General' : 'Settings'), n && f.changed ? h('span.tag', n + ' changed') : null], [plural(s.length, 'setting'), s[0].about ? '. ' + s[0].about : ''].join(''), () => s.map(it => cRow(f.path, it)), many));
    }
  }
  if (ex.length) {
    const names = new Map(); // a changed file and HBM's example are one row
    for (const f of ex) { const k = f.path.replace('/_hbm', '/hbm'); if (!names.has(k) || f.twin) names.set(k, f); }
    const l = [...names.values()].sort((a, b) => a.title.localeCompare(b.title));
    const mine = f => f.twin || f.changed ? h('span.tag', 'Changed by you') : null;
    const recs = [...l, ...real.filter(f => !f.twin)].filter(isRec).filter(f => f.recipes).sort((a, b) => a.title.localeCompare(b.title)), oth = l.filter(f => !isRec(f));
    out.push(h('div.cfile', h('div', h('h2', 'Recipes'), h('div.sub', 'What goes into each machine and what comes out. Pick a machine to see or change its recipes.'))),
      h('div.recgrid', recs.map(f => h('button.row.pickrow', { onclick: () => rOpen(f.path) }, h('div', h('div.name', f.title, mine(f)), h('div.sub', plural(f.recipes, 'recipe')))))),
      oth.length ? [h('div.cfile', h('div', h('h2', 'Protection and effects'), h('div.sub', 'Long lists without a page of their own yet. Edit as text makes a changed list for you.'))),
        oth.map(f => h('div.row', h('div', h('div.name', f.title, mine(f))), h('div.act', cShow(f), h('button.link', { onclick: () => cText(f.path) }, textWord()), f.twin ? h('button.link', { disabled: shutNow(), onclick: () => cBack(f) }, 'Undo my changes') : null)))] : null);
  }
  return out.flat(3);
}
// Mods that go by what was typed: the name first, then what their files are called. Spaces do not matter.
function cNamed(q) {
  const flat = s => s.toLowerCase().replace(/[^\p{L}\p{N}]/gu, ''), words = q.toLowerCase().split(/\s+/).map(flat).filter(Boolean), all = words.join('');
  if (!all) return [];
  const rank = x => { const n = flat(x.name), low = x.name.toLowerCase(); return n === all ? 0 : n.startsWith(all) ? 1 : low.split(/[^\p{L}\p{N}]+/u).some(w => w.startsWith(words[0])) && words.every(w => n.includes(w)) ? 2 : words.every(w => n.includes(w)) ? 3 : flat(x.id).includes(all) || x.files.some(f => flat(f.path.replace(/^config\//, '').split('/')[0].replace(/\.\w+$/, '')).includes(all)) ? 4 : 9; };
  return (conf || []).filter(x => !cOnly || x.changed).map((x, i) => [rank(x), i, x]).filter(r => r[0] < (all.length < 3 ? 3 : 9)).sort((a, b) => a[0] - b[0] || a[1] - b[1]).map(r => r[2]);
}
const cModRow = x => h('button.row.pickrow', { onclick: () => cGo(x.id) }, h('div', h('div.name', x.name, x.changed ? h('span.tag', x.changed + ' changed') : null), h('div.sub', (x.count ? plural(x.count, 'setting') : 'Text only') + (x.files.length > 1 ? ' in ' + x.files.length + ' files' : ''))));
pages.config = () => {
  if (cVeh) return vPage();
  if (cRec) return rPage();
  const find = h('div.tools', h('input', { id: 'cq', type: 'search', placeholder: cMod ? 'Search in ' + cMod.name : 'Find a mod or setting', 'aria-label': 'Find a mod or setting', value: cQ, style: 'flex:1 1 220px', oninput: e => cType(e.target.value) }),
    h('div.pick', [[false, 'All'], [true, 'Changed']].map(([k, t]) => h('button', { 'aria-pressed': String(cOnly === k), onclick: () => { cOnly = k; cFind(); draw(); } }, t))));
  const tools = [h('button.btn.small', { onclick: () => cMod ? open('file', cMod.files[0].path) : open('config') }, 'Open config folder'),
    cMod ? h('button.btn.small', { onclick: () => cGo('') }, 'All mods') : h('button.btn.small', { onclick: () => go('settings') }, 'Back')];
  const server = cMod && cMod.files.some(f => /^config\/hbm/.test(f.path)) ? h('p.note', 'On a server, the server has its own copy of these. World rules such as radiation or explosions only follow yours in singleplayer.') : null;
  if (cHits) {
    const n = cHits.hits.length, named = cMod ? [] : cNamed(cQ), secs = cBy(cHits.hits, x => x.path + '|' + (x.section || ''));
    const files = cMod && !cOnly ? cMod.files.filter(f => !f.items.length && !(f.example && cMod.files.some(x => x.twin && x.path === f.path.replace('/_hbm', '/hbm'))) && (!isRec(f) || f.recipes) && cQ.toLowerCase().split(/\s+/).every(w => (f.things ? 'vehicle and part ' : '').concat(f.title).toLowerCase().includes(w))) : [];
    return plate(cMod ? cMod.name : 'Mod config', cOnly && !cQ.trim() ? 'Every setting that differs from the pack.' : cHits.more ? (named.length ? plural(named.length, 'mod') + ' and the ' : '') + n + ' closest ' + (named.length ? 'settings' : 'matches') + '. Add a word to narrow it down.' : (named.length ? plural(named.length, 'mod') + ' and ' : '') + plural(n, 'setting') + ' found.', tools, find,
      named.length ? h('div', h('div.cfile', h('h2', 'Mods')), (cAll ? named : named.slice(0, 6)).map(cModRow), named.length > 6 && !cAll ? h('button.link', { onclick: () => { cAll = true; draw(); } }, 'Show all ' + named.length + ' mods') : null) : null, named.length && n ? h('div.cfile', h('h2', 'Settings')) : null,
      files.length ? h('div', h('div.cfile', h('h2', 'Recipes and lists')), files.map(f => f.things ? h('button.row.pickrow', { onclick: vOpen }, h('div', h('div.name', 'Vehicle and part recipes'), h('div.sub', plural(f.things, 'recipe')))) : isRec(f) ? h('button.row.pickrow', { onclick: () => rOpen(f.path) }, h('div', h('div.name', f.title), h('div.sub', plural(f.recipes || 0, 'recipe')))) : h('div.row', h('div', h('div.name', f.title), h('div.sub', f.name)), h('div.act', cShow(f), h('button.link', { onclick: () => cText(f.path) }, textWord()))))) : null,
      secs.map(s => h('div', h('div.cfile', h('div', h('h2', s[0].section || s[0].file), h('div.sub', [...new Set([cMod ? null : s[0].mod, s[0].section ? s[0].file : null])].filter(Boolean).join(', '), s[0].about ? h('div', s[0].about) : null))), s.map(x => cRow(x.path, x)))),
      n || files.length || named.length ? null : h('p.dim', cOnly ? 'Nothing here differs from the pack.' : cMod ? 'Nothing in ' + cMod.name + ' matches that.' : 'No mod or setting matches that.'));
  }
  if (cMod) return plate(cMod.name, S.playing ? null : 'Changes count from the next time you start the game.', tools, find, server, h('div', cMods()));
  return plate('Mod config', conf ? null : 'Reading the config files', tools, find,
    S.review ? h('div.note.recnote', h('span', 'An update changed something that you changed too.'), h('button.link', { disabled: S.playing, onclick: askReviews }, 'Look at it')) : null,
    h('div', (conf || []).map((x, i, l) => [x.other && !(i && l[i - 1].other) ? h('h3', { style: 'margin:16px 0 6px' }, 'Not matched to an installed mod') : null, cModRow(x)])));
};
window.addEventListener('focus', () => { if (page === 'config' && !cRec && !cVeh && !/INPUT|TEXTAREA|SELECT/.test(document.activeElement.tagName) && !$('dialog[open]')) refresh(); }); // files may have been edited outside

// ---- Immersive Vehicles recipes ----
// A recipe is a common part, plus an extra part for each version of the thing, such as the dye of its colour.
let vPlan = null; // what NTNHify would do
let cVeh = null, vQ = '', vKind = '', vMax = 60, vEdit = null, vDraft = null, vUndo = [];
const vKey = it => it.pack + ':' + it.sys, vPart = it => ({ common: it.common, extra: Object.fromEntries(it.variants.map(v => [v.sub, v.extra])) });
const vLoadPlan = async () => { vPlan = await api('conf/vehicles/ntnh').catch(() => null); };
const vOpen = tryit(async () => { cVeh = await api('conf/vehicles'); await vLoadPlan(); vQ = ''; vKind = ''; vMax = 60; vEdit = vDraft = null; vUndo = []; draw(); cTop(); });
const vSend = tryit(async (it, to, keep) => {
  const was = keep ? structuredClone(vPart(it)) : null, r = await api('conf/vehicle', { pack: it.pack, sys: it.sys, ...to });
  if (keep) vUndo.push([vKey(it), was, it.name]);
  cVeh = r; vEdit = vDraft = null; await vLoadPlan(); draw(); return true;
});
// Many recipes at once, with one Undo for all of them.
const vMany = tryit(async (items, label, parts) => {
  const by = new Map(cVeh.items.map(x => [vKey(x), x])), was = items.map(r => { const it = by.get(r.pack + ':' + r.sys); return { pack: it.pack, sys: it.sys, ...structuredClone(vPart(it)) }; });
  const hadParts = !!(vPlan && vPlan.done.length);
  cVeh = await api('conf/vehicles/set', { items, parts });
  if (label) vUndo.push([null, was, label, parts == null ? undefined : hadParts]);
  vEdit = vDraft = null; await vLoadPlan(); draw(); return true;
});
const vBack = async () => {
  if (vDraft && vDraft.steps.length) { vDraft.x = vDraft.steps.pop(); return draw(); }
  const u = vUndo.pop(); if (!u) return;
  const it = u[0] && cVeh.items.find(x => vKey(x) === u[0]);
  if (!u[0]) { if (!await vMany(u[1], '', u[3])) return vUndo.push(u); return toast('Undone: ' + u[2] + '.'); }
  if (it && !await vSend(it, u[1])) return vUndo.push(u);
  toast('Undone: ' + u[2] + ' is back to how it was.');
};
const vCut = s => { const i = s.lastIndexOf(':'); return [s.slice(0, i), s.slice(i + 1)]; };
const vName = id => cVeh.names[id] || id;
// The item's own picture, once the game has drawn them. The room for it stays when there is none for this one.
const ipic = (kind, id) => S.icons ? h('span.ipic', h('img', { src: 'icon?v=' + S.icons + '&kind=' + kind + '&id=' + encodeURIComponent(id), alt: '', loading: 'lazy', onerror: e => e.target.remove() })) : null;
// Asks for an item. Gives back what the recipe file calls it.
const vAsk = async title => { const p = await askThing(title, '', cVeh.exact); if (p) cVeh.names[p.id] = p.name; return p && p.id; };
// kind: i for single items, f for fluids, m for molten materials, nothing for items and groups of alike ones.
function askThing(title, kind, exact) {
  const hint = { f: 'Find a fluid', m: 'Find a material' }[kind] || 'Find an item';
  let n = 0, wait, got = null;
  const list = h('div'), say = t => list.replaceChildren(h('p.dim', t));
  const start = kind === 'f' ? 'Type part of a name, such as water or oxygen.' : kind === 'm' ? 'Type part of a name, such as steel or copper.' : exact ? 'Type part of a name, such as steel plate or diamond.' : 'Only HBM items have names here until you start the game once with this launcher. For anything else, type its full ID, such as minecraft:diamond.';
  const take = p => { got = p; $('#dlg').close(); };
  const find = async q => {
    const m = ++n; if (!q) return say(start);
    const l = await api('conf/ingredient?kind=' + kind + '&q=' + encodeURIComponent(q)).catch(() => []); if (m !== n) return;
    if (!l.some(x => x.id === q) && /^[^:\s"\\]+:[^:\s"\\]+(:\d{1,5})?$/.test(q) && !exact && kind !== 'f' && kind !== 'm') l.push({ id: q, name: q, mod: 'Exactly as typed' });
    if (!l.length) return say('Nothing is called that.');
    list.replaceChildren(...l.map(p => h('button.row.pickrow', { title: p.id, onclick: () => take(p) }, ipic(kind, p.id), h('div', h('div.name', p.name), h('div.sub', p.mod, /^oredict:/.test(p.id) || p.id === p.name ? null : ', ' + p.id)))));
  };
  const box = h('input', { type: 'search', placeholder: hint, 'aria-label': hint, style: 'width:100%', oninput: e => { clearTimeout(wait); const q = e.target.value.trim(); wait = setTimeout(() => find(q), 200); }, onkeydown: e => { if (e.key === 'Enter') { e.preventDefault(); const b = list.querySelector('button'); if (b) b.click(); } } });
  say(start); setTimeout(() => box.focus());
  return dialog(title, [box, list], [['Cancel', null]]).then(() => got);
}
// Lets the player pick one of the things that the recipes use.
function askUsed(title) {
  const uses = new Map(); // by name: packs spell the same thing in more than one way
  for (const it of cVeh.items) for (const id of new Set([...it.common, ...it.variants.flatMap(v => v.extra)].flat().map(s => vCut(s)[0]))) {
    const n = vName(id); if (!uses.has(n)) uses.set(n, { name: n, ids: new Set(), of: new Set() }); uses.get(n).ids.add(id); uses.get(n).of.add(it);
  }
  const all = [...uses.values()].sort((a, b) => b.of.size - a.of.size || a.name.localeCompare(b.name)), list = h('div'); let got = null;
  const show = q => { const w = q.toLowerCase().split(/\s+/).filter(Boolean), l = all.filter(x => w.every(y => x.name.toLowerCase().includes(y)));
    list.replaceChildren(...(l.length ? l.slice(0, 60).map(x => h('button.row.pickrow', { onclick: () => { got = x; $('#dlg').close(); } }, ipic('', [...x.ids][0]), h('div', h('div.name', x.name), h('div.sub', 'In ' + plural(x.of.size, 'recipe'))))) : [h('p.dim', 'No recipe here uses that.')])); };
  const box = h('input', { type: 'search', placeholder: 'Find an ingredient', 'aria-label': 'Find an ingredient', style: 'width:100%', oninput: e => show(e.target.value), onkeydown: e => { if (e.key === 'Enter') { e.preventDefault(); const b = list.querySelector('button'); if (b) b.click(); } } });
  show(''); setTimeout(() => box.focus());
  return dialog(title, [box, list], [['Cancel', null]]).then(() => got);
}
const vSwapAll = tryit(async () => {
  const from = await askUsed('Swap what everywhere?'); if (!from) return;
  const to = await vAsk('Use what instead of ' + from.name + '?'); if (!to || from.ids.has(to)) return;
  const self = it => to.replace(/^[^:]+:/, '').split(':')[0] === it.pack + '.' + it.sys, l = [...from.of].filter(it => !self(it)); // nothing is made from itself
  if (!l.length) return toast('Nothing uses that.', true);
  const rate = h('input', { type: 'text', inputmode: 'decimal', value: '1', 'aria-label': 'How many for each one', style: 'width:84px' });
  for (;;) {
    if (!await dialog('Swap ' + from.name + ' everywhere?', [h('p', 'This changes ' + plural(l.length, 'recipe') + '. One Undo takes it all back.'),
      h('div.recline', h('span', 'Every 1'), ipic('', [...from.ids][0]), h('b', from.name), h('span', 'becomes'), rate, ipic('', to), h('b', vName(to))),
      h('ul.cols', l.slice(0, 10).map(it => h('li', it.name)), l.length > 10 ? h('li.dim', 'and ' + (l.length - 10) + ' more') : null)], [['Cancel', false], ['Swap', true, 'main']])) return;
    const k = +rate.value.trim().replace(',', '.'); if (!(k > 0 && k <= 1000)) { toast('Type a number above 0, such as 1 or 0.5.', true); continue; }
    const fix = r => { const out = []; for (const s of r) { let [id, n] = vCut(s); if (from.ids.has(id)) { id = to; n = String(Math.max(1, Math.ceil(n * k - 1e-9))); } const i = out.findIndex(x => vCut(x)[0] === id); if (i >= 0) out[i] = id + ':' + (+vCut(out[i])[1] + +n); else out.push(id + ':' + n); } return out; };
    if (await vMany(l.map(it => ({ pack: it.pack, sys: it.sys, common: it.common.map(fix), extra: Object.fromEntries(it.variants.map(v => [v.sub, v.extra.map(fix)])) })), from.name + ' is back in ' + plural(l.length, 'recipe'))) toast(plural(l.length, 'recipe') + ' changed.');
    return;
  }
});
const vNtnh = tryit(async () => {
  await vLoadPlan(); const p = vPlan; if (!p) return toast('The recipes could not be read.', true);
  if (!p.todo.length) {
    if (await dialog('Put IV\'s own recipes back?', h('p', plural(p.done.length, 'recipe') + ' will go back to how the vehicle packs made ' + (p.done.length === 1 ? 'it' : 'them') + '. Recipes you changed yourself stay as they are.'), [['Cancel', false], ['Put back', true, 'main']]) && await vMany(p.done.map(r => ({ pack: r.pack, sys: r.sys })), 'NTNH\'s recipes are back', false)) toast('IV\'s own recipes are back.');
    return;
  }
  if (await dialog('NTNHify IV crafting recipes?', [h('p', p.old ? plural(p.todo.length, 'recipe') + ' will be brought up to date.' : plural(p.todo.length, 'recipe') + ' will use NTNH materials.'),
    h('ul', h('li', 'Cars and most parts: steel, rubber and copper wire'), h('li', 'Planes and helicopters: aluminium and integrated circuits'), h('li', 'Tanks and guns: weapon steel'), h('li', 'Engines: steel and tungsten'), h('li', 'Instruments: 1 glass pane, 1 cathode ray tube and 1 steel plate'), h('li', 'Springs: 1 steel ingot'), h('li', 'Spark plugs: 1 steel ingot, 1 copper wire and 1 nether quartz'), h('li', 'Ammo: lead, gunmetal casings and TNT')),
    p.own ? h('p.dim', plural(p.own, 'recipe') + ' you changed yourself will stay as ' + (p.own === 1 ? 'it is.' : 'they are.')) : null], [['Cancel', false], ['NTNHify', true, 'main']])
    && await vMany(p.todo, p.old ? 'the recipes are how they were' : 'IV\'s own recipes are back', true)) toast(plural(p.todo.length, 'recipe') + ' NTNHified.');
});
function vForm(it) {
  if (!vDraft || vDraft.key !== vKey(it)) vDraft = { key: vKey(it), x: structuredClone(vPart(it)), steps: [] };
  const d = vDraft, x = d.x, dead = shutNow(), box = h('div.recform');
  const change = f => { const before = structuredClone(x); f(); d.steps.push(before); const show = () => { if (vDraft === d) draw(); }; if (pressing) addEventListener('pointerup', () => setTimeout(show), { once: true }); else show(); };
  const line = (l, i) => { const [id, n] = vCut(l[i]);
    return h('div.recline', h('input', { type: 'text', inputmode: 'numeric', value: n, 'aria-label': 'Amount of ' + vName(id), disabled: dead, style: 'width:72px', onchange: e => {
      const t = e.target.value.trim().replace(/,/g, ''); if (!/^[1-9]\d{0,5}$/.test(t)) { toast('Type a whole number, 1 or more.', true); e.target.value = n; return; } if (t !== n) change(() => l[i] = id + ':' + t); } }),
      h('span.dim.unit', 'x'), ipic('', id), h('span.what', { title: id }, vName(id)),
      dead ? null : [h('button.link', { onclick: async () => { const to = await vAsk('Use what instead of ' + vName(id) + '?'); if (to && vDraft === d) change(() => l[i] = to + ':' + n); } }, 'Swap'), h('button.link', { onclick: () => change(() => l.splice(i, 1)) }, 'Remove')]); };
  const add = (l, to) => dead ? null : h('button.link', { onclick: async () => { const id = await vAsk('Add what to ' + to + '?'); if (id && vDraft === d) change(() => l.push(id + ':1')); } }, 'Add an ingredient');
  const many = it.variants.length > 1;
  for (let r = 0; r < x.common.length; r++) {
    const all = x.common[r];
    box.append(h('div', { style: 'margin-bottom:14px' }, h('h3', (x.common.length > 1 ? 'Way ' + (r + 1) + ' to make it' : 'Goes in') + (many ? ', for every version' : '')), all.map((_, i) => line(all, i)),
      !many && it.variants[0] ? x.extra[it.variants[0].sub][r].map((_, i) => line(x.extra[it.variants[0].sub][r], i)) : null, add(all, it.name)));
    if (many) box.append(h('div', { style: 'margin-bottom:14px' }, h('h3', 'On top of that, for each version'), h('div.recpart', it.variants.map(v => { const l = x.extra[v.sub][r];
      return h('div', h('div.name', v.name), l.map((_, i) => line(l, i)), l.length ? null : h('p.dim', 'Nothing extra.'), add(l, v.name)); }))));
  }
  box.append(dead ? h('p.dim', 'The launcher is busy. Wait a moment to change this recipe.')
    : h('div.tools', h('button.btn.small.main', { onclick: async () => { if (JSON.stringify(x) === JSON.stringify(vPart(it))) { vEdit = vDraft = null; return draw(); } if (await vSend(it, x, true)) toast('Saved.'); } }, 'Save'),
      h('button.btn.small', { onclick: () => { vEdit = vDraft = null; draw(); } }, 'Cancel'),
      it.changed ? h('button.link', { style: 'margin-left:auto', onclick: async () => { if (await vSend(it, {}, true)) toast(it.name + ' is back to the pack\'s recipe.'); } }, 'Use the pack\'s recipe') : null));
  return box;
}
function vPage() {
  const words = vQ.toLowerCase().split(/\s+/).filter(Boolean), dead = shutNow(), kinds = [...new Set(cVeh.items.map(x => x.kind))], changed = cVeh.items.filter(x => x.changed).length;
  const text = it => it.low ||= [it.name, it.sys, it.packName, ...it.variants.map(v => v.name), ...[...it.common, ...it.variants.flatMap(v => v.extra)].flat().map(s => vName(vCut(s)[0]))].join(' ').toLowerCase();
  const l = cVeh.items.filter(it => (vKind === 'Changed' ? it.changed : !vKind || it.kind === vKind) && words.every(w => text(it).includes(w)));
  const row = it => { const on = vEdit === vKey(it), extra = it.variants.length > 1 ? it.variants.length + ' versions' : '';
    return h('div', h('button.row.fold', { 'aria-expanded': String(on), onclick: () => { vEdit = on ? null : vKey(it); vDraft = null; draw(); } }, ipic('', it.pack + ':' + it.sys + (it.variants[0] ? it.variants[0].sub : '')), h('div', h('div.name', it.name, it.changed ? h('span.tag', 'Changed') : null), h('div.sub', [it.packName, extra].filter(Boolean).join(', ')))), on ? vForm(it) : null); };
  const back = h('button.btn.small', { disabled: dead || !(vUndo.length || vDraft && vDraft.steps.length), title: 'Takes back your last change (Ctrl+Z)', onclick: vBack }, 'Undo');
  return plate('Vehicle and part recipes', null, [back, h('button.btn.small', { onclick: () => { cVeh = vDraft = null; refresh(); } }, 'Back')],
    h('div.tools', vPlan && vPlan.todo.length + vPlan.done.length ? h('button.btn' + (vPlan.todo.length ? '.main' : ''), { disabled: dead, onclick: vNtnh }, vPlan.old ? 'Update NTNHified recipes' : vPlan.todo.length ? 'NTNHify IV crafting recipes' : 'Undo NTNHify') : null,
      h('button.btn', { disabled: dead, onclick: vSwapAll }, 'Swap everywhere')),
    h('div.tools', h('input', { id: 'vq', type: 'search', placeholder: 'Find by name or ingredient, such as mustang', 'aria-label': 'Find a recipe', value: vQ, style: 'flex:1 1 220px', oninput: e => { vQ = e.target.value; vMax = 60; vEdit = vDraft = null; draw(); } }),
      h('select', { 'aria-label': 'What to show', onchange: e => { vKind = e.target.value; vMax = 60; vEdit = vDraft = null; draw(); } }, [['', 'Everything'], ...(changed ? [['Changed', 'Changed by you']] : []), ...kinds.map(k => [k, k])].map(([v, t]) => h('option', { value: v, selected: v === vKind }, t)))),
    h('p.note', 'On a server, the server needs the same recipe file. Yours counts in singleplayer.'),
    cVeh.dump ? h('p.note', 'Immersive Vehicles is set to write its own recipe list at every start, which would wipe yours. Saving a recipe here switches that off.') : null,
    h('div', cBy(l.slice(0, vMax), it => it.kind).map(g => [h('h3', { style: 'margin:16px 0 6px' }, g[0].kind), g.map(row)])), l.length > vMax ? h('button.btn', { onclick: () => { vMax += 200; draw(); } }, 'Show more (' + (l.length - vMax) + ' left)') : null,
    l.length ? null : h('p.dim', 'Nothing here is called that or uses that.'));
}

// ---- an update changed what the player changed too ----
let seenReview = '';
const askReviews = tryit(async () => {
  for (const r of await api('conf/reviews')) if (!await askReview(r)) break; // the rest waits on the Mod config page
  S = await api('state'); seenReview = S.review || ''; refresh();
});
// The recipe code below reads names from the open list, so this lends it another one for a moment.
const vWith = (r, f) => { const o = cRec; cRec = r; try { return f(); } finally { cRec = o; } };
const vSay = (r, s) => {
  if (s == null) return null;
  if (!/^config\/hbmRecipes\//.test(r.path)) { const t = s.replace(/^\x1e/, '').replace(/\x1e/g, ', '); return t.length > 160 ? t.slice(0, 160) + '...' : t || 'empty'; }
  return vWith(r, () => {
    const x = JSON.parse(s), list = l => l.filter(o => o.s.v[0] !== 'NONE').map(o => rSay(o.s)).join(' + ');
    return rSubs(x).map(y => { const p = rParts(y); return [list(p.in), list(p.out)].filter(Boolean).join(' makes ') + p.set.filter(([k, v]) => isN(v) || typeof v === 'boolean').map(([k, v]) => '. ' + (RWORD[k] || [titleWord(k)])[0] + ' ' + (isN(v) ? num(v) + (RWORD[k] && RWORD[k][1] ? ' ' + RWORD[k][1](num(v)) : '') : v ? 'yes' : 'no')).join(''); }).join('; ');
  });
};
const vHead = (r, c) => /^config\/hbmRecipes\//.test(r.path) ? vWith(r, () => { const x = JSON.parse(c.mine || c.new || c.was), y = rRow(x, 0); return y.title; }) : c.where;
async function askReview(r) {
  const cars = r.path === 'vehicles.json', who = r.hbm ? 'HBM' : cars ? 'The vehicle pack' : 'NTNH', count = k => r.changes.filter(c => c.kind === k), both = count('both'), line = c => h('li', vHead(r, c), cars ? ': ' + (c.new || c.was) : null);
  const some = (t, l) => l.length ? h('div', h('h3', t), h('ul.cols', l.slice(0, 8).map(line), l.length > 8 ? h('li.dim', 'and ' + (l.length - 8) + ' more') : null)) : null;
  for (;;) {
    const v = await dialog(r.title + ': yours and the update', [
      h('p', 'You changed ' + (cars ? 'vehicle recipes' : r.title) + ', and so did the update.'),
      some('New in the update', count('new')), some('Changed by the update', count('changed')), some('Taken out by the update', count('gone')),
      some('Changed by you and by the update', both), both.length ? h('p.dim', 'Merging keeps your version of ' + (both.length === 1 ? 'this one' : 'these') + '.') : null],
      [['Keep only mine', 'mine', 'left'], ['Choose myself', 'pick'], ['Merge', 'merge', 'main']]);
    if (!v) return false;
    let take = {};
    if (v === 'mine' && !await dialog('Leave the update out?', [h('p', r.title + (cars ? ' stay exactly as you had them' : ' stays exactly as you had it') + ', without what the update changed.'), h('p.note', 'Careful: ' + who + ' made these changes for the new version. Without them, ' + (r.hbm ? 'this machine' : cars ? 'these vehicles' : 'whatever uses this file') + ' may not work right: recipes can be missing or impossible to make, and the game can become unstable.')], [['Back', 0, 'main'], ['Keep only mine', 1]])) continue;
    if (v === 'pick' && !(take = await pickReview(r))) continue;
    try { await api('conf/review', { path: r.path, sum: r.sum, how: v, take }); } catch (e) { toast(e.message, true); return false; }
    toast(v === 'mine' ? r.title + (cars ? ' stay as you had them.' : ' stays as you had it.') : r.title + (cars ? ' are merged.' : ' is merged.'));
    return true;
  }
}
async function pickReview(r) {
  const take = Object.fromEntries(r.changes.map(c => [c.id, c.take]));
  const WORD = { new: ['Leave out', 'Add it'], gone: ['Keep it', 'Take it out'], changed: ['Keep the old one', 'Use the new one'], both: ['Use mine', 'Use the update\'s'] };
  const row = c => {
    const pick = h('div.pick'), fill = () => pick.replaceChildren(...WORD[c.kind].map((t, i) => h('button', { 'aria-pressed': String(take[c.id] === !!i), onclick: () => { take[c.id] = !!i; fill(); } }, t))); fill();
    const say = (t, s) => h('div.sub', h('b', t + ': '), s == null ? 'not there' : vSay(r, s));
    return h('div.row', h('div', h('div.name', vHead(r, c)), c.kind === 'new' ? say('New', c.new) : c.kind === 'gone' ? say('Was', c.was) : c.kind === 'changed' ? [say('Before', c.was), say('Now', c.new)] : [say('Yours', c.mine), say('Update', c.new)]), h('div.act', pick));
  };
  const part = (t, k) => { const l = r.changes.filter(c => c.kind === k); return l.length ? h('div', h('h3', { style: 'margin:10px 0 6px' }, t), l.map(row)) : null; };
  return await dialog(r.title, [part('Changed by you and by the update', 'both'), part('New in the update', 'new'), part('Changed by the update', 'changed'), part('Taken out by the update', 'gone')], [['Back', 0], ['Save', 1, 'main']]) ? take : null;
}

// ---- HBM recipes ----
let pressing = false;
addEventListener('pointerdown', () => pressing = true, true); for (const e of ['pointerup', 'pointercancel']) addEventListener(e, () => pressing = false, true); addEventListener('blur', () => pressing = false);
let cRec = null, rQ = '', rMax = 60, rEdit = null, rUndo = [], rDraft = null, rLast = -1; // rLast stays in view after saving, also when the search no longer fits it
const rOpen = tryit(async p => { const r = await api('conf/recipes?path=' + encodeURIComponent(p)); if (!cRec || cRec.title !== r.title) { rQ = ''; rUndo = []; } rMax = 60; rLast = -1; rEdit = rDraft = null; rTake(r); draw(); cTop(); });
const rTake = r => { cRec = r; r.changed = new Set(r.changed); r.rows = r.recipes.map((x, i) => rRow(x, i)); r.gone = r.gone.map(g => ({ ...g, row: rRow(g.recipe, 0) })); r.shape = rShape([...r.recipes, ...r.gone.map(g => g.recipe), ...Object.values(r.was)].filter(x => Object.keys(x).length)); rTell([...r.rows, ...r.gone.map(g => g.row)].filter(x => !x.none)); };
const isN = v => typeof v === 'string' && v[0] === '\u0001', num = v => isN(v) ? v.slice(1) : '', mk = v => '\u0001' + v;
const TAGS = { item: 'i', nbt: 'i', dict: 'o', dictframe: 'o' };
// A stack in one of HBM's spellings: ["item",id,n,kind] ["dict",name,n] [id,n,kind,chance] ["WATER",mB,pressure] ["Steel",units]
function rStack(v) {
  if (!Array.isArray(v) || typeof v[0] !== 'string' || isN(v[0])) return null;
  const t = TAGS[v[0]];
  if (t) return typeof v[1] === 'string' && !isN(v[1]) ? { v, k: t, at: 1, n: 2, m: t === 'i' ? 3 : 0 } : null;
  if (v[0] === 'single' || v[0] === 'multi') return null;
  if (v[0].includes(':')) { const c = v.length > 1 && isN(v.at(-1)) && v.at(-1).includes('.') ? v.length - 1 : 0; return { v, k: 'i', at: 0, n: c === 1 ? 0 : 1, m: c === 2 ? 0 : 2, c }; }
  if (v.length > 1 && !isN(v[1])) return null;
  return { v, k: v[0] === v[0].toUpperCase() ? 'f' : 'm', at: 0, n: 1, m: 0 };
}
const rMeta = s => s.m && isN(s.v[s.m]) && s.m !== s.c ? num(s.v[s.m]) : '0';
const rAmt = s => s.n && isN(s.v[s.n]) && s.n !== s.c ? num(s.v[s.n]) : s.k === 'f' ? '' : '1';
const nameOf = (k, id, meta) => cRec.names[k + '\t' + id + (k === 'i' ? '\t' + meta : '')] || id;
const rName = s => nameOf(s.k, s.v[s.at], rMeta(s));
const rPic = s => ipic(s.k, s.k === 'o' ? 'oredict:' + s.v[s.at] : s.k === 'i' ? s.v[s.at] + ':' + rMeta(s) : s.v[s.at]);
const pct = c => +(c * 100).toFixed(2) + '%';
function rSay(s, chance) {
  const n = rAmt(s), c = chance ?? (s.c ? num(s.v[s.c]) : '');
  return (s.k === 'f' ? (n ? (+n).toLocaleString('en-US') + ' mB ' : '') : s.k === 'm' ? n + ' units ' : n !== '1' ? n + ' ' : '') + rName(s) + (c && +c < 1 ? ' (' + pct(+c) + ')' : '');
}
const OUTFLUID = /ArcFurnace|Combination/;
const rSide = k => /^(output(?!Temp|Flux)|byproduct|solid$|solidOutput|fluidOutput)/.test(k) || k === 'fluid' && OUTFLUID.test(cRec.path) ? 'out' : 'in';
const RHIDE = /^(name|icon|named|nameWrapper|autoSwitchGroup|r|g|b|overlay|recipeKey|set|recipes)$/;
const RWORD = {
  duration: ['Time', v => 'ticks, ' + +(v / 20).toFixed(2) + ' s'], power: ['Power use', () => 'HE per tick'], consumption: ['Power use', () => 'HE per tick'], consumptionPerTick: ['Power use', () => 'HE per tick'],
  frequency: ['Time between pours', v => 'ticks, ' + +(v / 20).toFixed(2) + ' s'], ignitionTemp: ['Heat needed to start', () => 'TU'], outputTemp: ['Heat made', () => 'TU'], outputFlux: ['Neutron flux made'], flux: ['Neutron flux needed'], momentum: ['Momentum needed'],
  tierLower: ['Lowest anvil tier'], tierUpper: ['Highest anvil tier', v => +v < 0 ? 'no limit' : ''], productivity: ['Bonus output', v => pct(+v)], steam: ['Steam use', () => 'mB per tick'], fusionOnly: ['Fusion reactor only'], hidden: ['Hidden in the recipe book'], stamp: ['Stamp'],
  blueprintpool: ['Blueprint group'], extra: ['Condition'], outputAmount: ['Amount made', () => 'mB'], antimatter: ['Antimatter made', () => 'mB'], heat: ['Heat needed', () => 'TU'], pollutionType: ['Pollution'], pollutionAmount: ['Pollution amount'], radiationAmount: ['Radiation'],
};
// Lists everything a recipe takes and makes. alt marks "one of these".
function rParts(o) {
  const res = { in: [], out: [], set: [] };
  const add = (k, v, box, at, list) => {
    const side = rSide(k), s = rStack(v);
    if (s) return res[side].push({ s, k, box, at, list });
    if (!Array.isArray(v)) return;
    if (v[0] === 'single') { const t = rStack(v[1]); if (t) res[side].push({ s: t, k, box, at, list, wrap: v }); return; }
    if (v[0] === 'multi') { v.slice(1).forEach((x, i) => { const t = rStack(x[0]); if (t) res[side].push({ s: t, k, box: v, at: i + 1, list: v.length > 2 ? v : null, alt: x, first: i === 0 }); }); return; }
    v.forEach((x, i) => { if (Array.isArray(x)) add(k, x, v, i, v); });
  };
  for (const [k, v] of Object.entries(o)) {
    if (k === 'recipes' || RHIDE.test(k)) continue;
    if (Array.isArray(v)) add(k, v, o, k, null);
    else if (typeof v === 'string' && !isN(v) && /^[A-Z0-9_]+$/.test(v) && /^(input|outputType)/.test(k)) res[rSide(k)].push({ s: { v: [v], k: 'f', at: 0, n: 0, m: 0, bare: true }, k, box: o, at: k });
    else res.set.push([k, v]);
  }
  return res;
}
// What each field of this machine's recipes can hold, learned from the recipes themselves: how many, of what kind, in which spelling.
function rShape(l) {
  const lv = [{ n: 0, f: {} }, { n: 0, f: {} }]; // the recipe itself, and the recipes inside one
  const see = (o, at) => { lv[at].n++; for (const [k, v] of Object.entries(o)) {
    if (!Array.isArray(v) || k === 'recipes' || RHIDE.test(k)) continue;
    const f = lv[at].f[k] ??= { with: 0, max: 0, list: false, shaped: false, empty: false, i: 0, o: 0, f: 0, m: 0, tagged: 0, chance: 0, single: 0 };
    f.with++;
    const one = rStack(v), all = one ? [v] : v; if (!one) f.list = true;
    f.max = Math.max(f.max, all.length); if (!all.length) f.empty = true;
    for (const e of all) { if (e === null) { f.shaped = true; continue; } const w = Array.isArray(e) && e[0] === 'single' ? e[1] : Array.isArray(e) && e[0] === 'multi' ? null : e, s = rStack(w); if (!s) continue; f[s.k]++; if (w !== e) f.single++; if (TAGS[w[0]]) f.tagged++; if (s.c) f.chance++; }
  } };
  for (const x of l) { const subs = rSubs(x); see(x, 0); if (subs[0] !== x) subs.forEach(y => see(y, 1)); }
  return lv;
}
const rKind = f => f.f + f.m ? f.f >= f.m ? 'f' : 'm' : f.tagged ? '' : 'i';
// Writes a picked thing the way this machine's list spells it.
function rSpell(p, kind, tagged, n, chance) {
  if (kind === 'f' || kind === 'm') { cRec.names[kind + '\t' + p.id] = p.name; return [p.id, mk(n)]; }
  if (p.id.startsWith('oredict:')) { const o = p.id.slice(8); cRec.names['o\t' + o] = p.name.replace(" (any mod's)", ''); return ['dict', o, mk(n)]; }
  const [mod, id, meta = '0'] = p.id.split(':'), full = mod + ':' + id;
  cRec.names['i\t' + full + '\t' + meta] = p.name;
  return [...(tagged ? ['item'] : []), full, mk(n), mk(meta), ...(chance ? [chance] : [])];
}
// What a recipe is called: what it makes, or what goes in when a machine takes one thing apart.
function rTitle(x, own, l) {
  const end = s => /(production|plasma|recipe)$/i.test(s) ? s : s + ' recipe';
  if (own) return end(own);
  const p = rParts(x), real = p.out.filter(o => o.s.v[0] !== 'NONE' && (!o.alt || o.first)), outs = [...new Set(real.map(o => rName(o.s)))];
  if (outs.length !== 1) {
    const items = p.in.filter(o => o.s.k === 'i' || o.s.k === 'o'), names = [...new Set(items.map(o => rName(o.s)))], main = names.length === 1 ? items[0] : p.in.find(o => o.k === 'input');
    if (main) return end(rName(main.s));
  }
  return end(outs[0] || (p.in[0] ? rName(p.in[0].s) : 'Unnamed'));
}
const rSubs = x => Array.isArray(x.recipes) ? x.recipes : [x];
function rRow(x, i) {
  const has = (p, side) => { const l = new Map(); for (const q of p[side]) { if (q.s.v[0] === 'NONE') continue; const c = q.alt ? null : q.wrap && isN(q.wrap[2]) ? num(q.wrap[2]) : undefined; const key = q.s.k + rName(q.s) + c + (q.s.c ? num(q.s.v[q.s.c]) : ''); const old = l.get(key); if (old && !q.alt) old.n += +rAmt(q.s) || 0; else l.set(key + (q.alt ? l.size : ''), { q, c, n: +rAmt(q.s) || 0, one: old }); }
    const alts = [...l.values()].filter(y => y.q.alt), rest = [...l.values()].filter(y => !y.q.alt).map(y => { const s = y.q.s; if (!s.n || !y.n) return rSay(s, y.c); const v = [...s.v]; v[s.n] = mk(String(y.n)); return rSay({ ...s, v }, y.c); });
    const sum = alts.reduce((n, y) => n + (+num(y.q.alt[2]) || 1), 0);
    if (alts.length) rest.push((alts.length > 1 ? 'one of: ' : '') + alts.map(y => rSay(y.q.s) + (alts.length > 1 ? ' (' + pct((+num(y.q.alt[2]) || 1) / sum) + ')' : '')).join(', '));
    return rest.join(' + '); };
  const subs = rSubs(x), outer = subs[0] === x ? null : rParts(x), l = subs.map(y => { const p = rParts(y); return { in: has(p, 'in'), out: outer && outer.out.length ? (num(y.outputAmount) ? (+num(y.outputAmount)).toLocaleString('en-US') + ' mB ' : '') + rName(outer.out[0].s) : has(p, 'out') }; });
  const own = typeof x.name === 'string' && cRec.names['r\t' + x.name] || (x.recipeKey ? titleWord(x.recipeKey) : '');
  const raw = JSON.stringify(x), title = rTitle(x, own, l);
  const ps = rParts(x), shown = [...ps.out, ...(l.length ? rParts(subs[0]).out : []), ...ps.in].find(o => o.s.v[0] !== 'NONE');
  return { i, x, title, pic: shown && shown.s, from: l[0].in, low: (title + ' ' + own + ' ' + l.map(y => y.in + ' ' + y.out).join(' ') + ' ' + raw).toLowerCase(), last: raw.includes('bedrock_ore'), none: !Object.keys(x).length };
}
const titleWord = s => s.replace(/([a-z])([A-Z])/g, '$1 $2').replace(/^./, c => c.toUpperCase());
const rSend = tryit(async (i, was, now, keep) => {
  const r = await api('conf/recipe', { path: cRec.path, i, was, now });
  if (keep) rUndo.push([i, was, now, rRow(was || now, 0).title]);
  rLast = was && now ? i : -1; rEdit = rDraft = null; rTake(r); draw(); return true;
});
const rBack = async () => {
  if (rDraft && rDraft.steps.length) { rDraft.x = rDraft.steps.pop(); return draw(); }
  const u = rUndo.pop(); if (!u) return;
  if (!await rSend(u[0], u[2], u[1])) return rUndo.push(u);
  toast(!u[2] ? 'Restored: ' + u[3] + '.' : !u[1] ? 'Undone: ' + u[3] + ' is deleted again.' : 'Undone: ' + u[3] + ' is back to how it was.'); draw();
};
document.addEventListener('keydown', e => { if (e.key === 'z' && (e.ctrlKey || e.metaKey) && page === 'config' && (cRec || cVeh) && !shutNow() && !/INPUT|TEXTAREA/.test(e.target.tagName)) { e.preventDefault(); cVeh ? vBack() : rBack(); } });
// Recipes of the same name get what sets them apart: another ingredient, another result, or other amounts.
function rTell(rows) {
  const same = new Map(); for (const r of rows) same.has(r.title) ? same.get(r.title).push(r) : same.set(r.title, [r]);
  for (const l of same.values()) {
    if (l.length < 2) continue;
    const facts = r => { const p = rSubs(r.x).map(rParts), side = k => p.flatMap(y => y[k]).filter(o => o.s.v[0] !== 'NONE'), t = p[0].set.filter(([k]) => /^(duration|power|consumption)$/.test(k)).map(([k, v]) => k === 'duration' ? +(num(v) / 20).toFixed(2) + ' s' : (+num(v)).toLocaleString('en-US') + ' HE per tick');
      return [side('in').map(o => rName(o.s)), side('out').map(o => rName(o.s)), side('in').map(o => rSay(o.s)), side('out').map(o => rSay(o.s)), t]; };
    const all = l.map(facts); let first = null;
    for (let k = 0; k < 5; k++) {
      const n = new Map(); for (const f of all) for (const t of new Set(f[k])) n.set(t, (n.get(t) || 0) + 1);
      const tags = all.map(f => { const own = [...new Set(f[k])].filter(t => n.get(t) < l.length).sort((a, b) => n.get(a) - n.get(b)); return own.length ? n.get(own[0]) === 1 ? own[0] : own.slice(0, 2).join(' + ') : ''; });
      if (new Set(tags).size === l.length) { first = tags; break; }
    }
    l.forEach((r, i) => { if (first) r.tell = first[i]; else r.long = true; });
  }
}
function rForm(row) {
  if (!rDraft || rDraft.i !== row.i) rDraft = { i: row.i, x: structuredClone(row.x), steps: [] };
  const was = row.x, x = rDraft.x, dead = shutNow(), box = h('div.recform');
  let before = structuredClone(x); // every change can be taken back one by one
  const again = () => { const d = rDraft; d.steps.push(before); before = structuredClone(x); const show = () => { if (rDraft === d) draw(); }; if (pressing) addEventListener('pointerup', () => setTimeout(show), { once: true }); else show(); }; // never redraw under a click
  const numBox = (v, set, label, w) => h('input', { type: 'text', inputmode: 'decimal', value: num(v), 'aria-label': label, disabled: dead, style: 'width:' + (w || 84) + 'px', onchange: e => {
    const t = e.target.value.trim().replace(/,/g, ''), whole = !num(v).includes('.');
    if (!(whole ? /^-?\d{1,18}$/ : /^-?\d{1,15}(\.\d{1,15})?$/).test(t)) { toast(whole ? 'Type a whole number.' : 'Type a number, such as 0.5.', true); e.target.value = num(v); return; }
    set(mk(whole || t.includes('.') ? t : t + '.0')); again(); } });
  const line = (y, at) => p => {
    const { s } = p, v = s.v, n = rAmt(s), f = cRec.shape[at].f[p.k], opt = f && (f.with < cRec.shape[at].n);
    const swap = async () => {
      const d = rDraft, tagged = !!TAGS[v[0]], kind = s.k === 'f' || s.k === 'm' ? f ? rKind(f) : s.k : tagged ? '' : 'i';
      const to = await askThing('Use what instead of ' + rName(s) + '?', kind, cRec.exact); if (!to || rDraft !== d) return;
      if (s.bare) { rSpell(to, kind, false, '0'); p.box[p.at] = to.id; }
      else if (kind === 'f' || kind === 'm') v[0] = rSpell(to, kind, false, '0')[0];
      else v.splice(0, v.length, ...rSpell(to, kind, tagged, n, s.c ? v[s.c] : null));
      again();
    };
    const side = rParts(y)[rSide(p.k)].filter(q => !q.alt || q.first).length, inList = p.list && !p.list.includes(null);
    const drop = dead || s.bare ? null : inList && (p.list.length > (p.alt ? 2 : 1) || f && f.empty && !p.alt && side > 1) ? () => p.list.splice(p.list.indexOf(p.alt || p.wrap || v), 1) : opt && !p.alt && side > 1 && !(p.list && !inList) ? () => delete y[p.k] : null;
    const setN = m => { if (+num(m) < 1 && s.k !== 'f') { toast('That has to be 1 or more.', true); return; } if (s.c === 1) { v.splice(1, 0, m); } else v[s.n || 1] = m; };
    const total = p.alt ? p.box.slice(1).reduce((a, y) => a + +num(y[2]), 0) : 0, chance = p.alt && p.list ? null : s.c ? [v[s.c], z => v[s.c] = z] : p.wrap && isN(p.wrap[2]) ? [p.wrap[2], z => p.wrap[2] = z] : null;
    return h('div.recline', p.alt && p.list ? h('span.dim.or', p.first ? 'One of' : 'or') : null, s.bare ? null : numBox(mk(n || '0'), setN, 'Amount'), h('span.dim.unit', s.bare ? '100 mB' : s.k === 'f' ? 'mB' : s.k === 'm' ? 'units' : 'x'),
      rPic(s), h('span.what', { title: v[s.at] }, rName(s)), s.k === 'o' ? h('span.dim', 'or the same from other mods') : s.k === 'm' && +n ? h('span.dim', +(n / 72).toFixed(2) + ' ingots') : null,
      s.k === 'f' && isN(v[2]) && +num(v[2]) ? h('span.dim', num(v[2]) + ' PU pressure') : null,
      chance ? [numBox(chance[0], chance[1], 'Chance', 64), h('span.dim', pct(+num(chance[0])) + ' chance')] : null, p.alt && p.list ? [numBox(p.alt[2], z => p.alt[2] = z, 'Weight', 64), h('span.dim', pct(+num(p.alt[2]) / total) + ' chance')] : null,
      dead ? null : h('button.link', { onclick: swap }, 'Swap'), drop ? h('button.link', { onclick: () => { drop(); again(); } }, 'Remove') : null);
  };
  // A machine only has so many slots: a list grows no longer than the longest one HBM has for it.
  const more = (y, at, side) => {
    if (dead) return null;
    const l = Object.entries(cRec.shape[at].f).filter(([k, f]) => rSide(k) === side && !f.shaped && f.i + f.o + f.f + f.m && (f.list ? (y[k] || []).length < f.max : !(k in y)));
    const word = f => ({ f: 'Add a fluid', m: 'Add a material' })[rKind(f)] || 'Add an item', words = l.map(([, f]) => word(f));
    return l.length ? h('div.tools.recadd', l.map(([k, f], i) => h('button.link', { onclick: async () => {
      const d = rDraft, kind = rKind(f), p = await askThing(word(f), kind, cRec.exact); if (!p || rDraft !== d) return;
      const s = rSpell(p, kind, f.tagged > 0, { f: '1000', m: '72' }[kind] || '1', f.chance ? mk('1.0') : null), e = f.single ? ['single', s] : s;
      if (f.list) (y[k] ??= []).push(e); else y[k] = e;
      again();
    } }, words.filter(w => w === words[i]).length > 1 ? words[i] + ' (' + titleWord(k).toLowerCase().replace(/(\d+)$/, ' $1') + ')' : words[i]))) : null;
  };
  const part = (y, outer, at = 0) => {
    const p = rParts(y);
    const set = ([k, v]) => { const w = RWORD[k] || [titleWord(k)]; return h('div.recline', h('span.lab', w[0]), v === true || v === false ? h('input.sw.tf', { type: 'checkbox', role: 'switch', checked: v, 'aria-label': w[0], disabled: dead, onchange: e => { y[k] = e.target.checked; again(); } })
      : isN(v) ? [numBox(v, z => y[k] = z, w[0], 110), w[1] ? h('span.dim', w[1](num(v))) : null] : h('span', String(v).includes('.') ? v : titleWord(String(v).toLowerCase().replace(/_/g, ' ')))); };
    return h('div.recpart', p.in.length || !outer ? h('div', h('h3', 'Goes in'), p.in.map(line(y, at)), more(y, at, 'in')) : null, p.out.length || !outer ? h('div', h('h3', 'Comes out'), p.out.map(line(y, at)), more(y, at, 'out')) : null, p.set.length ? h('div', h('h3', 'Details'), p.set.map(set)) : null);
  };
  const body = () => { const subs = rSubs(x), nested = subs[0] !== x; return [nested ? part(x, true) : null, ...subs.map(y => part(y, false, nested ? 1 : 0)),
    dead ? h('p.dim', 'The launcher is busy. Wait a moment to change this recipe.')
      : h('div.tools', h('button.btn.small.main', { onclick: async () => { if (JSON.stringify(x) === JSON.stringify(was)) { rEdit = rDraft = null; return draw(); } if (await rSend(row.i, was, x, true)) { toast('Saved.'); draw(); } } }, 'Save'), h('button.btn.small', { onclick: () => { rEdit = rDraft = null; draw(); } }, 'Cancel'),
        cRec.was[row.i] ? h('button.link', { onclick: async () => { if (await rSend(row.i, was, cRec.was[row.i], true)) { toast('Back to HBM\'s version.'); draw(); } } }, 'Use HBM\'s version') : null,
        h('button.link', { style: 'margin-left:auto', onclick: async () => { if (await rSend(row.i, was, null, true)) { toast('Deleted: ' + row.title + '. Press Undo to bring it back.'); draw(); } } }, 'Delete this recipe'))].filter(Boolean); };
  box.append(...body());
  return box;
}
function rPage() {
  const words = rQ.toLowerCase().split(/\s+/).filter(Boolean), dead = shutNow();
  const l = cRec.rows.filter(r => !r.none && (r.i === rLast || words.every(w => r.low.includes(w)))).sort((a, b) => a.last - b.last || a.i - b.i), n = cRec.rows.filter(r => !r.none).length;
  const f = { path: cRec.path, title: cRec.title };
  const list = h('div', l.slice(0, rMax).map(r => { const on = rEdit === r.i;
    return h('div', h('button.row.fold', { 'aria-expanded': String(on), onclick: () => { rEdit = on ? null : r.i; rDraft = null; draw(); } }, r.pic ? rPic(r.pic) : null, h('div', h('div.name', r.title, r.tell ? h('span.tell', ' (' + r.tell + ')') : null, cRec.changed.has(r.i) ? h('span.tag', 'Changed') : null),
      r.long && r.from ? h('div.sub', 'from ' + r.from) : null)), on ? rForm(r) : null); }));
  const gone = cRec.gone.map(g => [g, g.row]).filter(([, r]) => words.every(w => r.low.includes(w)));
  const back = h('button.btn.small', { id: 'rundo', disabled: dead || !(rUndo.length || rDraft && rDraft.steps.length), title: 'Takes back your last change (Ctrl+Z)', onclick: rBack }, 'Undo');
  return plate(cRec.title, plural(n, 'recipe'), [back, h('button.btn.small', { onclick: () => { cRec = rDraft = null; refresh(); } }, 'Back')],
    h('div.tools', h('input', { id: 'rq', type: 'search', placeholder: 'Find by item, such as thorium', 'aria-label': 'Find a recipe', value: rQ, style: 'flex:1 1 220px', oninput: e => { rQ = e.target.value; rMax = 60; rLast = -1; rEdit = rDraft = null; draw(); } })),
    cRec.back ? h('div.note.recnote', h('span', 'You changed this list, so the game uses yours. When an update changes HBM\'s list, the launcher asks if you want the two put together.'), h('button.link', { disabled: dead, onclick: () => cBack(f) }, 'Undo all my changes')) : null,
    list, l.length > rMax ? h('button.btn', { onclick: () => { rMax += 200; draw(); } }, 'Show more (' + (l.length - rMax) + ' left)') : null, l.length || gone.length ? null : h('p.dim', 'No recipe here uses that.'),
    gone.length ? h('div', h('div.cfile', h('div', h('h2', 'Deleted by you'), h('div.sub', 'These stay here until you restore them.'))), gone.map(([g, r]) => h('div.row', h('div', h('div.name', r.title, r.tell ? h('span.tell', ' (' + r.tell + ')') : null), r.long && r.from ? h('div.sub', 'from ' + r.from) : null),
      h('div.act', h('button.link', { disabled: dead, onclick: async () => { if (await rSend(g.at, null, g.recipe, true)) { toast('Restored: ' + r.title + '.'); draw(); } } }, 'Restore'))))) : null,
    h('div.tools', h('span.dim', 'Prefer the file?'), cShow(f), h('button.link', { onclick: () => cText(cRec.path) }, textWord())));
}

// ---- backgrounds ----
let order = [], at = 0, slideT;
// The slow camera of NTNH's own menu, from its menu mod: the picture grows by sqrt(1 + 0.02t)
// and tilts a sixth of a degree a second. In the game every fifth picture holds still; here it pans.
let move = Math.floor(Math.random() * 5);
function drift(el) {
  if (S.settings && S.settings.still) return;
  const v = move++ % 5, secs = ((S.settings || {}).slideSeconds || 20) + 2 * FADE / 1000, steps = 24, frames = [];
  const side = v % 2 ? 1 : -1, rad = Math.PI / 180;
  for (let i = 0; i <= steps; i++) {
    const t = secs * i / steps;
    if (v === 4) { frames.push({ transform: `translateX(${(-3 + 6 * i / steps).toFixed(3)}%) scale(1.08)` }); continue; }
    const deg = t / 6, grow = Math.sqrt(1 + .02 * (v > 1 ? secs - t : t)) + (v > 1 ? .2 : 0);
    // never let a tilted corner show, also not in a very wide window
    const cover = Math.cos(deg * rad) + 2.4 * Math.sin(deg * rad) + .002;
    frames.push({ transform: `rotate(${(side * deg).toFixed(4)}deg) scale(${Math.max(grow, cover).toFixed(5)})` });
  }
  el.animate(frames, { duration: secs * 1000, fill: 'forwards' });
}
const FADE = 2600;
// The new picture fades in on top while the old one stays put, so the screen never dips dark.
let fading = false;
async function slide(first) {
  if (!order.length || fading) return;
  fading = true;
  const u = 'bg/' + encodeURIComponent(order[at++ % order.length]);
  try {
    const im = new Image();
    im.src = u;
    await im.decode(); // ready to draw before the fade starts, or the first frames stutter
    const box = $('#bg'), old = box.firstElementChild, next = box.lastElementChild;
    next.style.backgroundImage = 'url("' + u + '")';
    drift(next);
    if (!first) {
      const f = next.animate([{ opacity: 0 }, { opacity: 1 }], { duration: FADE, easing: 'ease-in-out', fill: 'forwards' });
      await f.finished;
      next.style.opacity = 1;
      f.cancel();
    }
    next.style.opacity = 1;
    old.style.opacity = 0;
    old.getAnimations().forEach(x => x.cancel());
    box.append(old); // the old layer goes on top, invisible, ready for the next picture
  } catch { /* skip a picture that does not load */ }
  fading = false;
}
function slideAgain() { clearInterval(slideT); slideT = setInterval(() => document.hidden || slide(), ((S.settings || {}).slideSeconds || 20) * 1000); }
document.addEventListener('dragover', e => e.preventDefault());
document.addEventListener('drop', e => {
  e.preventDefault();
  const f = e.dataTransfer.files[0];
  if (!f) return;
  if (/\.ntnh$/i.test(f.name)) readSetup(f, s => { if (S.installed) offer(s); else { inst.setup = s; inst.parts = null; draw(); } });
  else if (/\.jar$/i.test(f.name) && S.installed) S.testing ? toast('You cannot change the status of your mods when on a testing version.', true) : addFile(f);
});
document.addEventListener('contextmenu', e => { if (!/INPUT|TEXTAREA/.test(e.target.tagName)) e.preventDefault(); });

(async () => {
  try {
    [boot, S] = await Promise.all([api('boot'), api('state')]);
  } catch (e) { return toast(e.message, true); }
  if (S.task && S.task.finished) seenTask = S.task.id;
  if (S.note) seenNote = S.note.id;
  if (boot.setup && !S.installed) inst.setup = boot.setup;
  order = boot.backgrounds.sort(() => Math.random() - .5);
  slide(true); slideAgain();
  if (boot.isNew) { newsUntil = Date.now() + 15 * 60000; setTimeout(() => page === 'home' && draw(), 15 * 60000 + 500); }
  frame(); draw(); job();
  setTimeout(poll, 400);
  if (S.settings.checkUpdates) checkSelf();
  if (S.installed) {
    await tryit(loadPlaces)(); draw();
    if (S.settings.checkUpdates) { await loadReleases(); draw(); }
    if (boot.setup) offer(boot.setup);
  }
})();
