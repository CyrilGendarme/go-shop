// go-shop admin: delivery prices per country. A delivery profile holds the prices, each
// product is linked to one (or to none: the shop's standard delivery price).
// Loaded after admin.js and catalog.js (uses their helpers).
'use strict';

const countryName = (cc) => { try { return new Intl.DisplayNames(undefined, { type: 'region' }).of(cc) || cc; } catch { return cc; } };
const amountText = (v) => (v ? money(Math.round(v * 100)) : 'free');
const standardText = (d) => {
  const m = [...d.methods].sort((a, b) => a.price - b.price)[0];
  return m ? `${tr(m.title) || m.id}, ${amountText(m.price)}${m.price && m.free_from ? `, free from ${amountText(m.free_from)}` : ''}` : 'free';
};
const profileOptions = (d, id) => `<option value="">Standard (${esc(standardText(d))})</option>`
  + d.profiles.map((p) => `<option value="${esc(p.id)}" ${p.id === id ? 'selected' : ''}>${esc(tr(p.title) || p.id)}</option>`).join('')
  + (id && !d.profiles.some((p) => p.id === id) ? `<option value="${esc(id)}" selected>${esc(id)} (deleted)</option>` : '');

// "Belgium €5.00 · France, Germany €8.00 · other countries €15.00"
function profileSummary(d, id) {
  const p = d.profiles.find((x) => x.id === id);
  if (!p) return id ? 'This delivery price no longer exists: the standard price is used.' : 'Same price in every delivery country.';
  const by = new Map();
  const none = [];
  for (const cc of d.countries) {
    if (cc in p.prices) by.set(p.prices[cc], [...(by.get(p.prices[cc]) || []), countryName(cc)]);
    else if (!('*' in p.prices)) none.push(countryName(cc));
  }
  const short = (l) => (l.length > 4 ? `${l.slice(0, 3).join(', ')} and ${l.length - 3} more` : l.join(', '));
  const out = [...by].map(([v, l]) => `${short(l)}: ${amountText(v)}`);
  if ('*' in p.prices) out.push(`${out.length ? 'other countries' : 'all countries'}: ${amountText(p.prices['*'])}`);
  if (none.length) out.push(`not delivered to ${short(none)}`);
  return out.join(' · ');
}

routes.delivery = async (id) => {
  if (!(await site())) return editorOff();
  const [d, products] = await Promise.all([api('/site/delivery'), api('/site/products')]);
  if (id) return editProfile(d, id === 'new' ? null : d.profiles.find((p) => p.id === id));
  const pname = (p) => (p.langs[defLang()] || Object.values(p.langs)[0] || {}).title || p.sku;
  const linked = d.profiles.reduce((n, p) => n + p.products.length, 0);
  view.innerHTML = `<div class="row between"><h1>Delivery prices</h1><a class="btn primary" href="#delivery/new">New delivery price</a></div>
  <p class="muted">Make one delivery price list per kind of parcel (T-shirt, large print…), with a price per country, then link your products to it. When a cart mixes several lists, the customer pays the highest price once.</p>
  <div class="table-wrap"><table><thead><tr><th>Name</th><th>Prices</th><th class="n">Products</th><th></th></tr></thead><tbody>
  ${d.profiles.map((p, i) => `<tr><td><b>${esc(tr(p.title) || p.id)}</b><br><small><code>${esc(p.id)}</code></small></td><td>${esc(profileSummary(d, p.id))}${p.free_from ? `<br><small>free from ${esc(amountText(p.free_from))}</small>` : ''}${p.per_item ? `<br><small>+ ${esc(amountText(p.per_item))} per extra item</small>` : ''}</td><td class="n">${p.products.length}</td>
    <td class="n"><button class="btn small" data-members="${i}">Products</button> <a class="btn small" href="#delivery/${encodeURIComponent(p.id)}">Edit</a> <button class="btn small danger" data-del="${i}">Delete</button></td></tr>`).join('')}
  <tr><td><b>Standard</b><br><small>products without a list</small></td><td>${esc(standardText(d))}</td><td class="n">${Math.max(0, products.length - linked)}</td><td></td></tr>
  </tbody></table></div>
  <p class="muted">The standard price and the ${d.countries.length} delivery countries are set in <code>shop.yaml</code> (shipping).</p>`;
  $$('[data-del]', view).forEach((b) => b.addEventListener('click', run(async () => {
    const p = d.profiles[b.dataset.del];
    if (!(await confirmBox(`Delete "${tr(p.title) || p.id}"? Its ${p.products.length} product(s) go back to the standard delivery price.`, 'Delete'))) return;
    await api('/site/delivery/' + encodeURIComponent(p.id), { method: 'DELETE' }); changed(); toast('Deleted'); routes.delivery();
  })));
  $$('[data-members]', view).forEach((b) => b.addEventListener('click', run(async () => {
    const p = d.profiles[b.dataset.members];
    const other = (key) => d.profiles.find((x) => x !== p && x.products.includes(key));
    const f = await dialog('Products with ' + (tr(p.title) || p.id), `<label>Filter <input id="mf" placeholder="name or SKU"></label>
      <div class="members">${products.map((x) => `<label class="check" data-name="${esc((pname(x) + ' ' + x.sku).toLowerCase())}"><input type="checkbox" name="k" value="${esc(x.key)}" ${p.products.includes(x.key) ? 'checked' : ''}>${x.images[0] ? `<img class="thumb" src="${esc(imgSrc(x.images[0]))}" alt="" loading="lazy">` : ''} ${esc(pname(x))} <small>${esc(x.sku)}${other(x.key) ? ' · now ' + esc(tr(other(x.key).title) || other(x.key).id) : ''}</small></label>`).join('')}</div>`, 'Save');
    if (!f) return;
    const r = await api('/site/delivery/' + encodeURIComponent(p.id) + '/products', { method: 'PUT', body: { keys: f.getAll('k') } });
    if (r.changed) changed(); toast(r.changed ? 'Saved' : 'No change'); routes.delivery();
  })));
};

function editProfile(d, p) {
  const isNew = !p;
  p = p || { id: '', title: {}, prices: {}, products: [] };
  const list = [...d.countries, ...Object.keys(p.prices).filter((cc) => cc !== '*' && !d.countries.includes(cc))]
    .map((cc) => [cc, countryName(cc)]).sort((a, b) => a[1].localeCompare(b[1]));
  const val = (v) => (v == null ? '' : String(v));
  const others = langs().filter((l) => l !== defLang());
  view.innerHTML = `<p><a href="#delivery">← Delivery prices</a></p>
  <form id="df" class="stack" novalidate>
  <div class="row between"><h1>${isNew ? 'New delivery price' : esc(tr(p.title) || p.id)}</h1><button class="btn primary" type="submit">${isNew ? 'Create' : 'Save'}</button></div>
  <div class="card"><div class="form cols"><label>Name (${esc(defLang().toUpperCase())}) <input name="title_${esc(defLang())}" value="${esc(tr(p.title))}" required placeholder="T-shirt, large print…"></label>
    <label>Free from this cart total <input name="free_from" inputmode="decimal" value="${val(p.free_from)}" placeholder="as the standard delivery"> <small>0 = never free</small></label>
    <label>Per extra item <input name="per_item" inputmode="decimal" value="${val(p.per_item)}" placeholder="as the standard delivery"> <small>added for each further item</small></label></div>
    <p class="muted">The name is shown on the shipping page.</p>
    ${others.length ? `<details><summary>Name in the other languages</summary><div class="form cols mt">${others.map((l) => `<label>${esc(l.toUpperCase())} <input name="title_${esc(l)}" value="${esc(p.title[l] || '')}"></label>`).join('')}</div></details>` : ''}</div>
  <div class="card"><h2>Price per country (${esc(ME.currency || 'EUR')})</h2>
    <div class="form cols"><label><b>All other countries</b> <input name="price_*" inputmode="decimal" value="${val(p.prices['*'])}" placeholder="not delivered"></label></div>
    <p class="muted">Used for each country left empty below. Leave it empty too if this product must not be sent to the countries without a price. 0 = free delivery.</p>
    <div class="form cols prices">${list.map(([cc, name]) => `<label>${esc(name)}${d.countries.includes(cc) ? '' : ' <small>(not a delivery country)</small>'} <input name="price_${esc(cc)}" data-price inputmode="decimal" value="${val(p.prices[cc])}"></label>`).join('')}</div></div>
  </form>`;
  const form = $('#df');
  let dirty = false;
  const hint = () => { const v = form.elements['price_*'].value.trim(); $$('[data-price]', form).forEach((i) => { i.placeholder = v || 'not delivered'; }); };
  form.elements['price_*'].addEventListener('input', hint); hint();
  form.addEventListener('input', () => { dirty = true; });
  form.addEventListener('submit', run(async (e) => {
    e.preventDefault();
    const f = new FormData(form);
    const num = (k, label) => {
      const s = String(f.get(k) || '').trim().replace(',', '.');
      if (s === '') return undefined;
      if (!/^\d+(\.\d{1,2})?$/.test(s)) throw new Error(`${label}: "${f.get(k)}" is not a price`);
      return parseFloat(s);
    };
    const title = Object.fromEntries(langs().map((l) => [l, (f.get('title_' + l) || '').trim()]).filter(([, v]) => v));
    if (!title[defLang()]) throw new Error('Give it a name');
    const prices = {};
    for (const [cc, name] of [['*', 'All other countries'], ...list]) { const v = num('price_' + cc, name); if (v !== undefined) prices[cc] = v; }
    const profile = { id: p.id, title, prices, free_from: num('free_from', 'Free from'), per_item: num('per_item', 'Per extra item') };
    await api('/site/delivery', { body: { old_id: p.id, profile } });
    dirty = false; changed(); toast('Saved. Publishing…'); go('delivery');
  }));
  window.onbeforeunload = () => (dirty ? true : undefined);
  window.addEventListener('hashchange', () => { window.onbeforeunload = null; }, { once: true });
}
