// Runs inside the launcher's Modrinth and CurseForge window. Any Download or Install button on a mod fetches its
// newest 1.7.10 Forge file from the mod's own file list, with no question about versions, platforms or apps.
(() => {
  if (window.top !== window || window.ntnhSay) return;
  const host = location.hostname;
  const S = /(^|\.)curseforge\.com$/.test(host) ? {
    mod: /^(\/minecraft\/(?:mc-mods|mc-addons)\/[^/]+)/, search: /^\/minecraft\/search/,
    list: '/files/all?page=1&pageSize=20&version=1.7.10', isList: p => /\/files(\/all)?\/?$/.test(p), set: q => q.get('version') === '1.7.10',
    file: 'a[href*="/download/"]', isFile: a => a.origin === location.origin && /\/download\/\d+$/.test(a.pathname),
    app: p => /^\/minecraft\/[^/]+\/[^/]+\/install(\/|$)/.test(p),
    page: p => /\/files\/\d+/.test(p), right: () => /1\.7\.10/.test((document.querySelector('.file-meta-versions') || {}).textContent),
    chosen: p => { const m = p.match(/^(.*)\/files\/(\d+)/); return m[1] + '/download/' + m[2]; },
    wait: p => (p.match(/\/download\/(\d+)/) || [])[1],
  } : host === 'modrinth.com' ? {
    mod: /^(\/(?:mod|plugin|datapack|project)\/[^/]+)/, search: /^\/discover\//,
    list: '/versions?g=1.7.10&l=forge', isList: p => /\/versions\/?$/.test(p), set: q => q.get('g') === '1.7.10',
    file: 'a[href*="cdn.modrinth.com/data/"]', isFile: a => a.hostname === 'cdn.modrinth.com' && /\.jar$/i.test(a.pathname),
    app: () => false,
    page: p => /\/version\//.test(p), right: () => [...document.querySelectorAll('main *')].some(x => !x.children.length && x.textContent.trim() === '1.7.10'),
    chosen: () => { const a = [...document.querySelectorAll('a[href*="cdn.modrinth.com/data/"]')].find(S.isFile); return a && a.href; },
    wait: () => null,
  } : null;
  const mem = (k, v) => { try { if (v === undefined) return sessionStorage.getItem('ntnh.' + k); v === null ? sessionStorage.removeItem('ntnh.' + k) : sessionStorage.setItem('ntnh.' + k, v); } catch { } return null; };
  const go = u => location.assign(u);
  // the bar at the bottom: Back, and how a download went
  let bar, say, back;
  const button = (text, f) => {
    const b = document.createElement('button');
    b.type = 'button'; b.textContent = text; b.onclick = f;
    b.style.cssText = 'flex:none;padding:8px 16px;background:#ff8c00;color:#1d1814;border:0;border-radius:0;font:inherit;cursor:pointer';
    return b;
  };
  const show = () => {
    if (!document.body) return;
    if (!bar) {
      bar = document.createElement('div');
      bar.style.cssText = 'position:fixed;left:0;right:0;bottom:0;z-index:2147483647;display:flex;gap:16px;align-items:center;min-height:56px;box-sizing:border-box;padding:8px 16px;background:#1d1814;color:#f3e9dc;border-top:3px solid #ff8c00;font:600 16px/1.35 "Segoe UI",sans-serif';
      say = document.createElement('span');
      say.setAttribute('role', 'status'); say.style.cssText = 'flex:1';
      back = button('Back', () => history.back());
      bar.append(back, say);
      document.body.style.paddingBottom = '56px';
    }
    const can = window.navigation ? navigation.canGoBack : history.length > 1;
    if (back.disabled === can) { back.disabled = !can; back.style.opacity = can ? 1 : .4; back.style.cursor = can ? 'pointer' : 'default'; }
    if (bar.parentNode !== document.body) document.body.append(bar);
    for (const x of [.1, .5, .9]) for (let e of document.elementsFromPoint(innerWidth * x, innerHeight - 30)) { // what a site pins to the bottom goes above the bar
      if (bar.contains(e)) continue;
      while (e && e !== document.body && getComputedStyle(e).position !== 'fixed') e = e.parentElement;
      if (e && e !== document.body && e !== document.documentElement && !e.dataset.ntnh && e.offsetHeight < innerHeight * .6) { e.dataset.ntnh = 1; e.style.marginBottom = '56px'; }
    }
  };
  window.ntnhSay = (text, done) => {
    show();
    if (!bar) return;
    say.textContent = text;
    while (say.nextSibling) say.nextSibling.remove();
    const s = mem('search');
    if (done && s && S && !S.search.test(location.pathname)) bar.append(button('Back to the search', () => go(s)));
  };
  const ready = f => document.readyState === 'loading' ? addEventListener('DOMContentLoaded', f) : f();
  if (!S) return ready(() => setInterval(show, 300));
  // whether the file behind a download link is for 1.7.10, by the line it stands in or the page about it
  const fits = a => {
    if (S.page(location.pathname) && a.closest('main,.file-details') && !a.closest('aside,dialog')) return S.right();
    let row = a;
    while (row && row !== document.body && !/\d\.\d+/.test(row.textContent)) row = row.parentElement;
    return !!row && row !== document.body && row.textContent.includes('1.7.10');
  };
  const take = (a, how) => { const id = S.wait(a.pathname); if (id) mem('ok', id); else ntnhSay('Downloading.'); how && how.call(location, a.href); };
  const pick = (p, how) => { const m = p.match(S.mod)[1]; mem('pick', m); (how || location.assign).call(location, m + S.list); };
  const get = p => {
    const here = location.pathname, u = p.startsWith(here.match(S.mod)?.[1] + '/') || p === here ? S.page(here) && S.right() && S.chosen(here) : null;
    u ? take(new URL(u, location.href), location.assign) : pick(p);
  };
  addEventListener('click', e => {
    const a = e.target.closest && e.target.closest('a[href],button');
    if (!a || bar && bar.contains(a)) return;
    let p = '';
    if (a.tagName === 'A') {
      if (a.protocol === 'curseforge:' || a.protocol === 'modrinth:') p = location.pathname;
      else if (S.isFile(a)) { if (fits(a)) return take(a); p = location.pathname; if (S.mod.test(p)) { e.preventDefault(); e.stopImmediatePropagation(); return pick(p); } }
      else if (a.origin !== location.origin || !S.mod.test(a.pathname)) return;
      else if (S.app(a.pathname)) p = a.pathname;
      else if (S.isList(a.pathname) && !S.set(new URLSearchParams(a.search))) { // the file list opens on 1.7.10
        e.preventDefault(); e.stopImmediatePropagation();
        return go(a.pathname.match(S.mod)[1] + S.list);
      }
    } else if (/^(download|install\b.*)$/i.test(a.textContent.trim())) p = location.pathname;
    if (!S.mod.test(p)) return;
    e.preventDefault(); e.stopImmediatePropagation();
    get(p);
  }, true);
  let seen = '';
  const look = () => {
    const p = location.pathname;
    if (S.search.test(p)) mem('search', location.href);
    if (p === seen) return;
    seen = p;
    if (S.mod.test(p) && S.app(p)) return pick(p, location.replace);
    if (S.wait(p)) return S.wait(p) !== mem('ok') ? pick(p, location.replace) : ntnhSay('The download starts by itself in a few seconds. Any other Download button on this page is an ad.');
    const want = mem('pick');
    if (!want) return;
    if (!p.startsWith(want + '/') || !S.isList(p)) return mem('pick', null);
    ntnhSay('Finding the 1.7.10 file.');
    const t0 = Date.now();
    const find = () => {
      for (const a of document.querySelectorAll(S.file)) {
        if (!S.isFile(a)) continue;
        if (!fits(a)) continue;
        mem('pick', null);
        return take(a, location.replace); // so Back leads to the mod, not to its file list
      }
      if (Date.now() - t0 < 10000) return setTimeout(find, 200);
      mem('pick', null);
      ntnhSay('This mod has no file for 1.7.10.', true);
    };
    find();
  };
  ready(() => { look(); setInterval(() => { show(); look(); }, 150); });
})();
