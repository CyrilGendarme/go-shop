// go-shop admin: product editor, collections and site build. Loaded after
// admin.js (uses its helpers: api, $, $$, esc, dialog, toast, run, routes, go).
'use strict';

const KINDS = { category: ['Categories', 'categories'], collection: ['Collections', 'collections'], tag: ['Tags', 'tags'] };
const imgSrc = (u) => (u && u.startsWith('/') ? API + '/site/file?u=' + encodeURIComponent(u) : u || '');
const langs = () => (SITE && SITE.languages) || ME.languages || ['en'];
const defLang = () => langs()[0];
const tr = (m, l = defLang()) => (m ? m[l] || m['*'] || Object.values(m)[0] || '' : '');
let SITE = null; // {dir, languages, build}

function editorOff() {
  view.innerHTML = `<h1>Products</h1><div class="notice">Product editing is off on this server. Run the shop server next to the Hugo site (its <code>public</code> folder is the site's) or set <code>SHOP_SITE_DIR</code> to the site folder. A server that only gets the built site can publish through GitHub: set <code>SHOP_GIT_REPO</code>. Install <code>hugo</code> on the server (or set <code>SHOP_BUILD_CMD</code>) so changes are published automatically.</div>`;
}
async function site() {
  if (!ME.editor) return null;
  SITE = await api('/site');
  showBuild(SITE.build);
  return SITE;
}

/* ---------------- build status ---------------- */
const late = (b) => Date.now() - new Date(b.commit_at) > 15 * 60e3;
// The state of a site published through GitHub: [text, class].
function gitState(b) {
  if (b.error) return [b.ready ? 'not published' : 'GitHub not connected', 'bad'];
  if (!b.ready) return ['fetching files…', 'busy'];
  if (b.running || b.pending) return ['saving…', 'busy'];
  if (b.live) return ['up to date', 'ok'];
  if (!b.tracked) return ['saved', 'ok'];
  return late(b) ? ['deploy late or failed', 'bad'] : ['going live…', 'busy'];
}
const waiting = (b) => b.running || b.pending || (b.mode === 'git' && !b.error && (!b.ready || (b.tracked && !b.live && !late(b))));
function showBuild(b) {
  const el = $('#build'); if (!el || !b) return;
  el.hidden = false;
  el.className = 'build';
  if (b.mode === 'git') {
    const [text, cls] = gitState(b); el.textContent = 'Site: ' + text; el.classList.add(cls);
  } else if (!b.enabled) { el.textContent = b.changes && b.changes.length ? 'Site: rebuild needed' : 'Site: no automatic build'; el.classList.add('warn'); }
  else if (b.running || b.pending) { el.textContent = 'Publishing…'; el.classList.add('busy'); }
  else if (b.error) { el.textContent = 'Site: build failed'; el.classList.add('bad'); }
  else if (b.finished && !String(b.finished).startsWith('0001')) { el.textContent = 'Site: up to date'; el.classList.add('ok'); }
  else { el.textContent = 'Site'; }
}
async function watchBuild() {
  clearTimeout(watchBuild.t);
  try {
    const s = await api('/site/status'); showBuild(s.build);
    if (waiting(s.build)) { watchBuild.t = setTimeout(watchBuild, s.build.mode === 'git' ? 4000 : 1500); return; }
    if (watchBuild.was && s.build.mode === 'git' && !s.build.live) toast(s.build.error ? 'Saved here, but not sent to GitHub yet: open "Site" in the menu.' : s.build.tracked ? 'The deploy is late or failed: open "Site" in the menu.' : 'Saved. Live in a few minutes.', !!s.build.error || s.build.tracked);
    else if (watchBuild.was && s.build.error) toast('The site build failed: open "Site" in the menu for the log.', true);
    else if (watchBuild.was) toast('Published');
    watchBuild.was = false;
  } catch { if (watchBuild.was) watchBuild.t = setTimeout(watchBuild, 5000); /* signed out, or the server restarts after a deploy */ }
}
const changed = () => { watchBuild.was = true; setTimeout(watchBuild, 300); };

routes.publish = async () => {
  const s = await site(); if (!s) return editorOff();
  const b = s.build;
  if (b.mode === 'git') {
    const [text, cls] = gitState(b);
    view.innerHTML = `<h1>Site</h1>
    <div class="grid g2"><div class="card"><h2>Publishing</h2><dl class="kv"><dt>State</dt><dd><span class="${cls === 'bad' ? 'error' : ''}">${esc(text)}</span></dd>
    <dt>Last change</dt><dd>${b.commit ? `${esc(date(b.commit_at))} <code>${esc(b.commit.slice(0, 7))}</code>` : '—'}</dd>
    <dt>Waiting</dt><dd>${(b.changes || []).map(esc).join('<br>') || '—'}</dd></dl>
    <p class="row mt"><button class="btn primary" id="rebuild">Publish now</button>${b.actions_url ? `<a class="btn" href="${esc(b.actions_url)}" target="_blank" rel="noopener">Deploys on GitHub ↗</a>` : ''}</p></div>
    <div class="card"><h2>How it works</h2><p class="muted">Every change in Products and Collections is saved to the site's GitHub repository. GitHub then builds the site and puts it online, which takes a few minutes. You can keep working meanwhile. Uploaded images are sent with the next saved product or collection.</p></div></div>
    ${b.error ? `<div class="card mt"><h2>Error</h2><p class="muted">Your changes are kept on the server and sent again automatically.</p><pre>${esc(b.error)}</pre></div>` : ''}`;
    $('#rebuild').addEventListener('click', run(async () => { await api('/site/build', { body: {} }); changed(); setTimeout(() => routes.publish(), 2500); }));
    return;
  }
  view.innerHTML = `<h1>Site</h1>
  <div class="grid g2"><div class="card"><h2>Publishing</h2><dl class="kv"><dt>Site folder</dt><dd><code>${esc(s.dir)}</code></dd><dt>Catalog file</dt><dd><code>${esc(s.shop_yaml)}</code></dd>
  <dt>Build command</dt><dd>${b.enabled ? `<code>${esc(b.command)}</code>` : '<span class="error">none: install hugo on the server or set SHOP_BUILD_CMD</span>'}</dd>
  <dt>Last build</dt><dd>${b.finished && !b.finished.startsWith('0001') ? esc(date(b.finished)) + ' ' + (b.ok ? badge('ok') : badge('failed')) : '—'}</dd>
  <dt>Waiting</dt><dd>${(b.changes || []).map(esc).join('<br>') || '—'}</dd></dl>
  <p class="row mt"><button class="btn primary" id="rebuild" ${b.enabled ? '' : 'disabled'}>Rebuild now</button></p></div>
  <div class="card"><h2>How it works</h2><p class="muted">Every change in Products and Collections is written to the site's files (content pages and shop.yaml) and the site is rebuilt a moment later, so the shop shows it within seconds. Deleted products go to the trash folder in the shop data folder. With <code>SHOP_CONTENT_GIT=1</code> each publish is also committed in the site's git repository.</p></div></div>
  ${b.output ? `<div class="card mt"><h2>Build log</h2><pre>${esc(b.output)}</pre></div>` : ''}`;
  $('#rebuild')?.addEventListener('click', run(async () => { await api('/site/build', { body: {} }); changed(); setTimeout(() => routes.publish(), 2500); }));
};

/* ---------------- product list ---------------- */
const catFilter = { q: '', term: '', status: '' };
routes.catalog = async () => {
  if (!(await site())) return editorOff();
  const [list, terms] = await Promise.all([api('/site/products'), api('/site/terms')]);
  const termName = (kind, id) => { const t = (terms[kind] || []).find((x) => x.id === id); return t ? tr(t.title) || id : id; };
  const opts = Object.entries(KINDS).map(([k, [label]]) => `<optgroup label="${label}">${(terms[k] || []).map((t) => `<option value="${k}:${esc(t.id)}" ${catFilter.term === k + ':' + t.id ? 'selected' : ''}>${esc(tr(t.title) || t.id)}</option>`).join('')}</optgroup>`).join('');
  view.innerHTML = `<div class="row between"><h1>Products</h1><div class="row"><a class="btn" href="#collections">Collections</a><a class="btn primary" href="#product/new">New product</a></div></div>
  <form class="filters" id="f"><label>Search <input name="q" value="${esc(catFilter.q)}" placeholder="name or SKU"></label>
  <label>In <select name="term"><option value="">all</option>${opts}</select></label>
  <label>Status <select name="status"><option value="">all</option><option value="live" ${catFilter.status === 'live' ? 'selected' : ''}>published</option><option value="draft" ${catFilter.status === 'draft' ? 'selected' : ''}>draft</option><option value="untr" ${catFilter.status === 'untr' ? 'selected' : ''}>missing a translation</option></select></label>
  <span class="spacer"></span><span class="muted" id="count"></span></form>
  <div class="table-wrap"><table><thead><tr><th></th><th>Product</th><th class="n">Price</th><th>Categories &amp; collections</th><th>Languages</th><th></th></tr></thead><tbody id="rows"></tbody></table></div>`;
  const render = () => {
    const f = new FormData($('#f')); Object.assign(catFilter, { q: (f.get('q') || '').toLowerCase(), term: f.get('term'), status: f.get('status') });
    const shown = list.filter((p) => {
      const name = Object.values(p.langs).map((t) => t.title).join(' ') + ' ' + p.sku;
      if (catFilter.q && !name.toLowerCase().includes(catFilter.q)) return false;
      if (catFilter.term) { const [k, id] = catFilter.term.split(':'); if (!(p[KINDS[k][1]] || []).includes(id)) return false; }
      if (catFilter.status === 'live' && p.draft) return false;
      if (catFilter.status === 'draft' && !p.draft) return false;
      if (catFilter.status === 'untr' && langs().every((l) => p.langs[l])) return false;
      return true;
    });
    $('#count').textContent = shown.length + ' / ' + list.length;
    $('#rows').innerHTML = shown.map((p) => {
      const t = p.langs[defLang()] || Object.values(p.langs)[0] || {};
      const chips = [...p.categories.map((c) => termName('category', c)), ...p.collections.map((c) => '★ ' + termName('collection', c)), ...p.tags.map((c) => '#' + termName('tag', c))];
      return `<tr class="click" data-key="${esc(p.key)}"><td>${p.images[0] ? `<img class="thumb" src="${esc(imgSrc(p.images[0]))}" alt="" loading="lazy">` : '<span class="thumb"></span>'}</td>
      <td><b>${esc(t.title)}</b> ${p.draft ? badge('draft') : ''}<br><small>${esc(p.sku)}${p.options.length ? ' · ' + p.options.map((o) => esc(o.name)).join(', ') : ''}</small></td>
      <td class="n">${esc(money(Math.round(p.price * 100)))}${p.compare_at ? `<br><small><s>${esc(money(Math.round(p.compare_at * 100)))}</s></small>` : ''}</td>
      <td>${chips.map((c) => `<span class="tagchip">${esc(c)}</span>`).join(' ') || '<span class="muted">—</span>'}</td>
      <td>${langs().map((l) => `<span class="lang ${p.langs[l] ? '' : 'missing'}" title="${p.langs[l] ? esc(p.langs[l].path) : 'not translated'}">${esc(l)}</span>`).join('')}</td>
      <td class="n"><button class="btn small" data-dup="${esc(p.key)}">Duplicate</button></td></tr>`;
    }).join('') || '<tr><td colspan="6" class="empty">No products.</td></tr>';
    $$('tr[data-key]', view).forEach((r) => r.addEventListener('click', (e) => { if (!e.target.closest('button')) go('product/' + encodeURIComponent(r.dataset.key)); }));
    $$('[data-dup]', view).forEach((b) => b.addEventListener('click', run(async () => {
      const p = list.find((x) => x.key === b.dataset.dup);
      const f = await dialog('Duplicate ' + p.sku, `<p class="muted">The copy is saved as a draft with its own SKU and page addresses.</p><label>New SKU <input name="sku" required pattern="[A-Za-z0-9][A-Za-z0-9._-]*" value="${esc(p.sku)}-2"></label>`, 'Duplicate');
      if (!f) return;
      const d = await api('/site/products/' + encodeURIComponent(p.key) + '/duplicate', { body: { sku: f.get('sku') } });
      changed(); toast('Duplicated'); go('product/' + encodeURIComponent(d.key));
    })));
  };
  $('#f').addEventListener('input', render); $('#f').addEventListener('submit', (e) => e.preventDefault()); render();
};

/* ---------------- product editor ---------------- */
function combos(options) {
  let out = [{}];
  for (const o of options) {
    const vals = o.values.filter(Boolean); if (!o.name || !vals.length) continue;
    out = out.flatMap((c) => vals.map((v) => ({ ...c, [o.name]: v })));
  }
  return options.some((o) => o.name && o.values.filter(Boolean).length) ? out : [];
}
const comboKey = (m) => Object.keys(m).sort().map((k) => k + '=' + m[k]).join('|');
const splitList = (v) => String(v || '').split(',').map((x) => x.trim()).filter(Boolean);

routes.product = async (key) => {
  if (!(await site())) return editorOff();
  const isNew = !key || key === 'new';
  const [p0, terms, ship] = await Promise.all([isNew ? null : api('/site/products/' + encodeURIComponent(key)), api('/site/terms'), api('/site/delivery')]);
  const P = p0 || { sku: '', price: 0, images: [], options: [], variants: [], categories: [], collections: [], tags: [], draft: true, langs: {} };
  for (const l of langs()) P.langs[l] = P.langs[l] || { title: '', slug: '', description: '', body: '', missing: true };
  let tab = defLang();
  let dirty = false;

  const langTab = (l) => {
    const t = P.langs[l];
    return `<div class="form"><div class="form cols"><label>Title <input data-l="title" value="${esc(t.title)}" ${l === defLang() ? 'required' : ''} placeholder="${t.missing ? 'Leave empty to skip this language' : ''}"></label>
      <label>Address (slug) <input data-l="slug" value="${esc(t.slug)}" placeholder="from the title" pattern="[\\p{Ll}\\p{Lo}0-9][\\p{Ll}\\p{Lo}0-9._\\-]*"></label></div>
      <label>Short description <small>(search engines and product cards)</small><textarea data-l="description" rows="2">${esc(t.description)}</textarea></label>
      <div id="bodytext" class="rt"></div>
      ${t.path ? `<p class="muted">File: <code>${esc(t.path)}</code>${t.url ? ` · address <code>${esc(t.url)}</code>` : ''}</p>` : '<p class="muted">New page in this language.</p>'}
      ${l !== defLang() && P.options.length ? `<h3>Options in this language</h3>${P.options.map((o, i) => {
        const x = (o.tr || {})[l] || { name: '', values: [] };
        return `<div class="form cols"><label>${esc(o.name)} → <input data-otr="${i}" data-f="name" value="${esc(x.name)}" placeholder="${esc(o.name)}"></label><label>Values (${esc(o.values.join(', '))}) <input data-otr="${i}" data-f="values" value="${esc((x.values || []).join(', '))}" placeholder="${esc(o.values.join(', '))}"></label></div>`;
      }).join('')}` : ''}</div>`;
  };
  const mountText = () => { const t = P.langs[tab]; RT.mount($('#bodytext'), t.body || '', { path: t.path || '', lang: tab, upload, onchange: (v) => { t.body = v; dirty = true; } }); };
  const showTab = () => { rerender('#langtab', langTab(tab)); mountText(); };
  const upload = async (files) => {
    const fd = new FormData(); for (const f of files) fd.append('file', f);
    toast('Uploading…');
    const r = await fetch(API + '/site/media', { method: 'POST', body: fd, credentials: 'same-origin', headers: { 'X-Shop-Admin': '1' } });
    const out = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(out.error || r.statusText);
    toast(out.length + ' image(s) added'); if (SITE?.build?.mode !== 'git') changed();
    return out.map((m) => m.url);
  };
  const termBox = (kind) => {
    const field = KINDS[kind][1];
    const list = terms[kind] || [];
    return `<fieldset class="terms"><legend>${KINDS[kind][0]}</legend>${list.map((t) => `<label class="check"><input type="checkbox" data-term="${kind}" value="${esc(t.id)}" ${P[field].includes(t.id) ? 'checked' : ''}> ${esc(tr(t.title) || t.id)}${t.parent ? ` <small>in ${esc(t.parent)}</small>` : ''}</label>`).join('') || '<p class="muted">None yet.</p>'}
      <button type="button" class="btn small" data-newterm="${kind}">+ New</button></fieldset>`;
  };
  const variantRows = () => {
    const list = combos(P.options);
    if (!list.length) return '<p class="muted">Add options (size, colour…) to sell variants.</p>';
    const byKey = Object.fromEntries(P.variants.map((v) => [comboKey(v.options || {}), v]));
    return `<div class="table-wrap"><table><thead><tr><th>Variant</th><th class="n">Price</th><th>Image</th><th>Available</th></tr></thead><tbody>${list.map((c) => {
      const v = byKey[comboKey(c)] || {};
      return `<tr data-combo="${esc(JSON.stringify(c))}"><td>${esc(Object.values(c).join(' / '))}</td>
      <td class="n"><input data-v="price" inputmode="decimal" size="7" value="${v.price != null ? v.price : ''}" placeholder="${esc(P.price)}"></td>
      <td><select data-v="image"><option value="">—</option>${P.images.map((u, i) => `<option value="${esc(u)}" ${v.image === u ? 'selected' : ''}>image ${i + 1}</option>`).join('')}</select></td>
      <td><label class="check"><input type="checkbox" data-v="on" ${v.disabled ? '' : 'checked'}> on sale</label></td></tr>`;
    }).join('')}</tbody></table></div>
    ${P.variants.filter((v) => Object.keys(v.options || {}).length < P.options.length).length ? '<p class="muted">Rules for several variants at once (written in the page) are kept.</p>' : ''}`;
  };
  const imagesHTML = () => `<div class="imgs">${P.images.map((u, i) => `<figure><img src="${esc(imgSrc(u))}" alt="" loading="lazy"><figcaption>${i === 0 ? '<b>main</b>' : i + 1}
    <span><button type="button" class="btn small" data-img="left" data-i="${i}" ${i ? '' : 'disabled'} aria-label="Move left">←</button><button type="button" class="btn small" data-img="right" data-i="${i}" ${i < P.images.length - 1 ? '' : 'disabled'} aria-label="Move right">→</button><button type="button" class="btn small danger" data-img="del" data-i="${i}" aria-label="Remove">✕</button></span></figcaption></figure>`).join('')}
    <div class="addimg"><label class="btn">Upload…<input type="file" id="upload" accept="image/*" multiple hidden></label><button type="button" class="btn" id="library">From library</button><button type="button" class="btn" id="byurl">By address</button></div></div>`;
  const optionsHTML = () => `${P.options.map((o, i) => `<div class="form cols opt"><label>Option <input data-o="${i}" data-f="name" value="${esc(o.name)}" placeholder="Size"></label>
    <label>Values, comma separated <input data-o="${i}" data-f="values" value="${esc(o.values.join(', '))}" placeholder="S, M, L"></label><button type="button" class="btn small danger" data-odel="${i}">Remove</button></div>`).join('')}
    <button type="button" class="btn small" id="addopt">+ Add an option</button>`;

  const t0 = P.langs[defLang()];
  view.innerHTML = `<p><a href="#catalog">← Products</a></p>
  <form id="pf" class="stack" novalidate>
  <div class="row between"><h1>${isNew ? 'New product' : esc(t0.title || P.sku)}</h1><div class="row">
    ${!isNew && P.langs[defLang()].url ? `<a class="btn" href="${esc(P.langs[defLang()].url)}" target="_blank" rel="noopener">View ↗</a>` : ''}
    ${isNew ? '' : '<button type="button" class="btn danger" id="del">Delete</button>'}<button class="btn primary" type="submit">${isNew ? 'Create' : 'Save'}</button></div></div>
  <div class="editor">
    <div class="stack">
      <div class="card"><div class="tabs" role="tablist">${langs().map((l) => `<button type="button" role="tab" class="tab ${l === tab ? 'on' : ''} ${P.langs[l].missing && !P.langs[l].title ? 'missing' : ''}" data-tab="${l}">${esc(l.toUpperCase())}</button>`).join('')}</div><div id="langtab">${langTab(tab)}</div></div>
      <div class="card"><h2>Images</h2><div id="images">${imagesHTML()}</div></div>
      <div class="card"><h2>Options and variants</h2><div id="options">${optionsHTML()}</div><div id="variants" class="mt">${variantRows()}</div></div>
    </div>
    <div class="stack">
      <div class="card"><h2>Status</h2><label class="check"><input type="checkbox" name="live" ${P.draft ? '' : 'checked'}> Published (visible in the shop)</label></div>
      <div class="card"><h2>Price</h2><div class="form"><label>SKU <input name="sku" value="${esc(P.sku)}" required pattern="[A-Za-z0-9][A-Za-z0-9._-]*" ${isNew ? '' : 'title="Changing it breaks carts that hold this product"'}></label>
        <div class="form cols"><label>Price <input name="price" inputmode="decimal" required value="${P.price || ''}"></label><label>Before (struck through) <input name="compare_at" inputmode="decimal" value="${P.compare_at || ''}" placeholder="lowest price of the last 30 days"></label></div>
        <div class="form cols"><label>Extra delivery per unit <input name="shipping" inputmode="decimal" value="${P.shipping || ''}"></label><label>Position <input name="weight" type="number" min="0" value="${P.weight || ''}" placeholder="1 = first"></label></div></div></div>
      <div class="card"><h2>Delivery</h2><div class="form"><label>Delivery price <select name="delivery_profile">${profileOptions(ship, P.delivery_profile)}</select></label>
        <p class="muted" id="profile-prices"></p><p><a href="#delivery">Edit the delivery prices</a></p></div></div>
      <div class="card"><h2>Collections</h2><div id="terms">${Object.keys(KINDS).map(termBox).join('')}</div></div>
      ${isNew ? '' : `<div class="card"><h2>Stock</h2><p class="muted">Stock is counted on the <a href="#products">Stock &amp; suppliers</a> page.</p></div>`}
    </div>
  </div></form>`;

  const form = $('#pf');
  const rerender = (sel, html) => { $(sel).innerHTML = html; };
  mountText();
  const showProfile = () => { $('#profile-prices').textContent = profileSummary(ship, form.elements.delivery_profile.value); };
  form.elements.delivery_profile.addEventListener('change', showProfile); showProfile();
  const readVariants = () => {
    const rows = $$('#variants tr[data-combo]');
    if (!rows.length) return;
    const keep = P.variants.filter((v) => Object.keys(v.options || {}).length < P.options.length && Object.keys(v.options || {}).length);
    const next = rows.map((r) => {
      const c = JSON.parse(r.dataset.combo); const price = $('[data-v=price]', r).value.trim();
      return { options: c, price: price === '' ? null : parseFloat(price.replace(',', '.')), image: $('[data-v=image]', r).value, disabled: !$('[data-v=on]', r).checked };
    }).filter((v) => v.price != null || v.image || v.disabled);
    P.variants = [...keep, ...next];
  };
  form.addEventListener('input', (e) => {
    dirty = true;
    const el = e.target;
    if (el.dataset.l) { P.langs[tab][el.dataset.l] = el.value; if (el.dataset.l === 'title') $(`[data-tab="${tab}"]`).classList.toggle('missing', !el.value && P.langs[tab].missing); }
    if (el.dataset.o != null) {
      const o = P.options[+el.dataset.o]; const before = o.name;
      if (el.dataset.f === 'name') { o.name = el.value; P.variants.forEach((v) => { if (v.options && before in v.options) { v.options[o.name] = v.options[before]; delete v.options[before]; } }); } else o.values = splitList(el.value);
      clearTimeout(rerender.t); rerender.t = setTimeout(() => { readVariants(); rerender('#variants', variantRows()); }, 400);
    }
    if (el.dataset.otr != null) {
      const o = P.options[+el.dataset.otr]; o.tr = o.tr || {}; const x = o.tr[tab] = o.tr[tab] || { name: '', values: [] };
      if (el.dataset.f === 'name') x.name = el.value; else x.values = splitList(el.value);
    }
    if (el.dataset.v) readVariants();
    if (el.dataset.term) { const f = KINDS[el.dataset.term][1]; P[f] = $$(`[data-term="${el.dataset.term}"]:checked`).map((c) => c.value); }
  });
  form.addEventListener('click', run(async (e) => {
    const b = e.target.closest('button'); if (!b) return;
    if (b.dataset.tab) { tab = b.dataset.tab; $$('[data-tab]').forEach((x) => x.classList.toggle('on', x === b)); showTab(); return; }
    if (b.dataset.img) {
      const i = +b.dataset.i; const a = P.images;
      if (b.dataset.img === 'del') a.splice(i, 1); else { const j = b.dataset.img === 'left' ? i - 1 : i + 1; [a[i], a[j]] = [a[j], a[i]]; }
      dirty = true; rerender('#images', imagesHTML()); readVariants(); rerender('#variants', variantRows()); return;
    }
    if (b.id === 'addopt') { readVariants(); P.options.push({ name: '', values: [] }); rerender('#options', optionsHTML()); $$('#options [data-f=name]').pop().focus(); return; }
    if (b.dataset.odel != null) { const o = P.options.splice(+b.dataset.odel, 1)[0]; P.variants.forEach((v) => { if (v.options) delete v.options[o.name]; }); P.variants = P.variants.filter((v) => v.options && Object.keys(v.options).length); rerender('#options', optionsHTML()); rerender('#variants', variantRows()); return; }
    if (b.id === 'byurl') {
      const f = await dialog('Add an image', '<label>Image address <input name="u" required placeholder="/images/… or https://…"></label>', 'Add');
      if (f) { P.images.push(f.get('u').trim()); dirty = true; rerender('#images', imagesHTML()); rerender('#variants', variantRows()); }
      return;
    }
    if (b.id === 'library') {
      const media = await api('/site/media');
      const f = await dialog('Image library', media.length ? `<div class="lib">${media.map((m) => `<label><input type="checkbox" name="u" value="${esc(m.url)}"><img src="${esc(imgSrc(m.url))}" alt="" loading="lazy"></label>`).join('')}</div>` : '<p class="muted">No uploaded image yet.</p>', 'Add selected');
      if (f) { P.images.push(...f.getAll('u')); dirty = true; rerender('#images', imagesHTML()); rerender('#variants', variantRows()); }
      return;
    }
    if (b.dataset.newterm) {
      const kind = b.dataset.newterm;
      const t = await termDialog(kind, null, terms);
      if (!t) return;
      terms[kind] = (await api('/site/terms'))[kind];
      P[KINDS[kind][1]].push(t.id); dirty = true; rerender('#terms', Object.keys(KINDS).map(termBox).join('')); changed();
      return;
    }
    if (b.id === 'del') {
      if (!(await confirmBox(`Delete "${t0.title || P.sku}" in every language? Its pages move to the trash folder.`, 'Delete'))) return;
      await api('/site/products/' + encodeURIComponent(P.key), { method: 'DELETE' }); dirty = false; changed(); toast('Deleted'); go('catalog');
    }
  }));
  $('#images').addEventListener('change', run(async (e) => {
    if (e.target.id !== 'upload' || !e.target.files.length) return;
    P.images.push(...await upload(e.target.files)); dirty = true; rerender('#images', imagesHTML()); rerender('#variants', variantRows());
  }));
  form.addEventListener('submit', run(async (e) => {
    e.preventDefault();
    readVariants();
    const f = new FormData(form);
    const num = (v) => (String(v || '').trim() === '' ? 0 : parseFloat(String(v).replace(',', '.')));
    if (!P.langs[defLang()].title.trim()) { tab = defLang(); $(`[data-tab="${tab}"]`).click(); throw new Error('Give the product a title in ' + defLang().toUpperCase()); }
    const body = { ...P, sku: f.get('sku').trim(), price: num(f.get('price')), compare_at: num(f.get('compare_at')), shipping: num(f.get('shipping')), delivery_profile: f.get('delivery_profile') || '', weight: parseInt(f.get('weight') || '0', 10) || 0, draft: !f.get('live'),
      options: P.options.filter((o) => o.name && o.values.length), langs: Object.fromEntries(Object.entries(P.langs).filter(([, t]) => t.title.trim())) };
    if (body.compare_at && body.compare_at <= body.price) throw new Error('The "before" price must be higher than the price.');
    const out = isNew ? await api('/site/products', { body }) : await api('/site/products/' + encodeURIComponent(P.key), { method: 'PUT', body });
    dirty = false; changed(); toast('Saved. Publishing…');
    if (isNew) go('product/' + encodeURIComponent(out.key)); else routes.product(out.key);
  }));
  window.onbeforeunload = () => (dirty ? true : undefined);
  window.addEventListener('hashchange', () => { window.onbeforeunload = null; }, { once: true });
};

/* ---------------- collections ---------------- */
async function termDialog(kind, t, terms) {
  t = t || { id: '', title: {}, slug: {}, description: {}, image: '', parent: '' };
  const per = (field, label, area) => langs().map((l) => `<label>${label} ${esc(l.toUpperCase())} ${area ? `<textarea name="${field}_${l}" rows="2">${esc(tr(t[field], l))}</textarea>` : `<input name="${field}_${l}" value="${esc(tr(t[field], l))}">`}</label>`).join('');
  const f = await dialog((t.id ? 'Edit ' : 'New ') + kind, `
    <div class="form cols">${per('title', 'Name')}</div>
    <details ${t.id ? '' : 'open'}><summary>Address, description, image</summary><div class="form mt">
    <label>Id <input name="id" value="${esc(t.id)}" placeholder="from the name" pattern="[a-z0-9][a-z0-9_\\-]*"> <small>used in product pages; renaming updates them</small></label>
    <div class="form cols">${per('slug', 'Address')}</div>${per('description', 'Description', true)}
    <label>Image <input name="image" value="${esc(t.image)}" placeholder="/images/…"></label>
    ${kind === 'category' ? `<label>Inside <select name="parent"><option value="">— top level —</option>${(terms.category || []).filter((c) => c.id !== t.id).map((c) => `<option value="${esc(c.id)}" ${c.id === t.parent ? 'selected' : ''}>${esc(tr(c.title) || c.id)}</option>`).join('')}</select></label>` : ''}
    </div></details>`, t.id ? 'Save' : 'Create');
  if (!f) return null;
  const pick = (field) => Object.fromEntries(langs().map((l) => [l, (f.get(field + '_' + l) || '').trim()]));
  const term = { id: (f.get('id') || '').trim(), title: pick('title'), slug: pick('slug'), description: pick('description'), image: (f.get('image') || '').trim(), parent: f.get('parent') || '' };
  if (!term.id) term.id = slug(term.title[defLang()] || Object.values(term.title).find(Boolean) || '');
  await api('/site/terms/' + kind, { body: { old_id: t.id, term } });
  toast('Saved');
  return term;
}
const slug = (s) => s.toLowerCase().normalize('NFD').replace(/[̀-ͯ]/g, '').replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');

routes.collections = async (kind = 'collection') => {
  if (!(await site())) return editorOff();
  if (!KINDS[kind]) kind = 'collection';
  const [terms, products] = await Promise.all([api('/site/terms'), api('/site/products')]);
  const list = terms[kind] || [];
  const pname = (p) => (p.langs[defLang()] || Object.values(p.langs)[0] || {}).title || p.sku;
  const depth = (t) => { let d = 0, x = t; while (x && x.parent && d < 5) { x = list.find((y) => y.id === x.parent); d++; } return d; };
  view.innerHTML = `<div class="row between"><h1>Collections</h1><div class="row"><a class="btn" href="#catalog">Products</a><button class="btn primary" id="new">New ${kind}</button></div></div>
  <div class="chips">${Object.entries(KINDS).map(([k, [label]]) => `<a class="chip ${k === kind ? 'on' : ''}" href="#collections/${k}">${label} <small>${(terms[k] || []).length}</small></a>`).join('')}</div>
  <p class="muted">${kind === 'category' ? 'Categories organise the shop menu and can be nested.' : kind === 'collection' ? 'Collections group products for a season, a theme or a promotion; each one has its own page.' : 'Tags are light labels (gift idea, handmade…) with their own page.'} Each has a page in every language. The order here is the order on the site.</p>
  <div class="table-wrap"><table><thead><tr><th>Name</th><th>Id</th><th class="n">Products</th><th></th></tr></thead><tbody>
  ${list.map((t, i) => `<tr><td>${'<span class="indent"></span>'.repeat(depth(t))}<b>${esc(tr(t.title) || t.id)}</b>${!t.title || !Object.keys(t.title).length ? ' <span class="badge draft">not in shop.yaml</span>' : ''}<br><small>${langs().filter((l) => t.title && (t.title[l] || t.title['*'])).map((l) => l).join(' ') || ''}</small></td>
    <td><code>${esc(t.id)}</code></td><td class="n">${t.count}</td>
    <td class="n"><button class="btn small" data-up="${i}" ${i ? '' : 'disabled'} aria-label="Move up">↑</button><button class="btn small" data-down="${i}" ${i < list.length - 1 ? '' : 'disabled'} aria-label="Move down">↓</button>
    <button class="btn small" data-members="${i}">Products</button> <button class="btn small" data-edit="${i}">Edit</button> <button class="btn small danger" data-del="${i}">Delete</button></td></tr>`).join('') || `<tr><td colspan="4" class="empty">No ${KINDS[kind][1]} yet.</td></tr>`}
  </tbody></table></div>`;
  const again = () => routes.collections(kind);
  $('#new').addEventListener('click', run(async () => { if (await termDialog(kind, null, terms)) { changed(); again(); } }));
  $$('[data-edit]', view).forEach((b) => b.addEventListener('click', run(async () => { if (await termDialog(kind, list[b.dataset.edit], terms)) { changed(); again(); } })));
  $$('[data-del]', view).forEach((b) => b.addEventListener('click', run(async () => {
    const t = list[b.dataset.del];
    if (!(await confirmBox(`Delete "${tr(t.title) || t.id}"? It is removed from ${t.count} product(s); the products stay.`, 'Delete'))) return;
    await api('/site/terms/' + kind + '/' + encodeURIComponent(t.id), { method: 'DELETE' }); changed(); toast('Deleted'); again();
  })));
  const move = (i, d) => run(async () => {
    const ids = list.map((t) => t.id); [ids[i], ids[i + d]] = [ids[i + d], ids[i]];
    await api('/site/terms/' + kind + '/order', { method: 'PUT', body: { ids } }); changed(); again();
  });
  $$('[data-up]', view).forEach((b) => b.addEventListener('click', move(+b.dataset.up, -1)));
  $$('[data-down]', view).forEach((b) => b.addEventListener('click', move(+b.dataset.down, 1)));
  $$('[data-members]', view).forEach((b) => b.addEventListener('click', run(async () => {
    const t = list[b.dataset.members];
    const f = await dialog('Products in ' + (tr(t.title) || t.id), `<label>Filter <input id="mf" placeholder="name or SKU"></label>
      <div class="members">${products.map((p) => `<label class="check" data-name="${esc((pname(p) + ' ' + p.sku).toLowerCase())}"><input type="checkbox" name="k" value="${esc(p.key)}" ${t.products.includes(p.key) ? 'checked' : ''}>${p.images[0] ? `<img class="thumb" src="${esc(imgSrc(p.images[0]))}" alt="" loading="lazy">` : ''} ${esc(pname(p))} <small>${esc(p.sku)}</small>${p.draft ? ' ' + badge('draft') : ''}</label>`).join('')}</div>`, 'Save');
    if (!f) return;
    const r = await api('/site/terms/' + kind + '/' + encodeURIComponent(t.id) + '/products', { method: 'PUT', body: { keys: f.getAll('k') } });
    if (r.changed) changed(); toast(r.changed ? 'Saved' : 'No change'); again();
  })));
};
document.addEventListener('input', (e) => {
  if (e.target.id !== 'mf') return;
  const q = e.target.value.toLowerCase();
  $$('.members label').forEach((l) => { l.hidden = !!q && !l.dataset.name.includes(q); });
});
