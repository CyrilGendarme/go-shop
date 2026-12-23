// go-shop admin: delivery. The delivery methods hold the shop's standard prices and the
// amount from which delivery is free, the countries are where the shop delivers. A price
// list (profile) holds prices per country for the products linked to it.
// Loaded after admin.js and catalog.js (uses their helpers).
'use strict';

const countryName = (cc) => { try { return new Intl.DisplayNames(undefined, { type: 'region' }).of(cc) || cc; } catch { return cc; } };
const amountText = (v) => (v ? money(Math.round(v * 100)) : 'free');
// The countries the shop pages have a translated name for (hugo/data/goshop_countries.yaml).
const COUNTRIES = 'AT BE BG CA CH CY CZ DE DK EE ES FI FR GB GR HR HU IE IT LT LU LV MC MT NL NO PL PT RO SE SI SK US'.split(' ');
const byName = (codes) => codes.map((cc) => [cc, countryName(cc)]).sort((a, b) => a[1].localeCompare(b[1]));
const priceField = (f) => (k, label) => {
  const s = String(f.get(k) || '').trim().replace(',', '.');
  if (s === '') return undefined;
  if (!/^\d+(\.\d{1,2})?$/.test(s)) throw new Error(`${label}: "${f.get(k)}" is not a price`);
  return parseFloat(s);
};
const textFields = (f, name) => Object.fromEntries(langs().map((l) => [l, (f.get(`${name}_${l}`) || '').trim()]).filter(([, v]) => v));
const guardForm = (form) => { // warns before leaving with unsaved changes
  let dirty = false;
  form.addEventListener('input', () => { dirty = true; });
  window.onbeforeunload = () => (dirty ? true : undefined);
  window.addEventListener('hashchange', () => { window.onbeforeunload = null; }, { once: true });
  return () => { dirty = false; };
};
const standardText = (d) => {
  const m = d.methods.filter((x) => !x.pickup).sort((a, b) => a.price - b.price)[0];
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

routes.delivery = async (id, sub) => {
  if (!(await site())) return editorOff();
  const [d, products] = await Promise.all([api('/site/delivery'), api('/site/products')]);
  if (id === 'method' && sub) return editMethod(d, sub === 'new' ? null : d.methods.find((m) => m.id === sub));
  if (id) return editProfile(d, id === 'new' ? null : d.profiles.find((p) => p.id === id));
  const pname = (p) => (p.langs[defLang()] || Object.values(p.langs)[0] || {}).title || p.sku;
  const linked = d.profiles.reduce((n, p) => n + p.products.length, 0);
  const limited = (m) => (m.countries?.length ? (m.countries.length > 4 ? `${m.countries.length} countries` : m.countries.map(countryName).join(', ')) : 'every delivery country');
  view.innerHTML = `<h1>Delivery</h1>
  <div class="row between"><h2>Delivery methods and standard prices</h2><a class="btn" href="#delivery/method/new">New delivery method</a></div>
  <p class="muted">What the customer pays when a product has no price list of its own. Set here the cart total from which delivery is free.</p>
  <div class="table-wrap"><table><thead><tr><th>Name</th><th class="n">Price</th><th>Free delivery</th><th>Where</th><th></th></tr></thead><tbody>
  ${d.methods.map((m, i) => `<tr><td><b>${esc(tr(m.title) || m.id)}</b>${tr(m.description) ? `<br><small>${esc(tr(m.description))}</small>` : ''}</td><td class="n">${esc(amountText(m.price))}${m.per_item ? `<br><small>+ ${esc(amountText(m.per_item))} per extra item</small>` : ''}</td>
    <td>${!m.price ? 'always' : m.free_from ? `from ${esc(amountText(m.free_from))}` : 'never'}</td><td>${m.pickup ? 'pickup, ' : ''}${esc(limited(m))}</td>
    <td class="n"><a class="btn small" href="#delivery/method/${encodeURIComponent(m.id)}">Edit</a> <button class="btn small danger" data-del-method="${i}">Delete</button></td></tr>`).join('') || '<tr><td colspan="5" class="muted">No delivery method yet.</td></tr>'}
  </tbody></table></div>
  <div class="row between mt"><h2>Delivery countries (${d.countries.length})</h2><button class="btn" id="countries">Change</button></div>
  <p class="muted">${esc(byName(d.countries).map((x) => x[1]).join(', '))}</p>
  <div class="row between mt"><h2>Price lists per country</h2><a class="btn" href="#delivery/new">New price list</a></div>
  <p class="muted">Make one list per kind of parcel (T-shirt, large print…), with a price per country, then link your products to it. When a cart mixes several lists, the customer pays the highest price once.</p>
  <div class="table-wrap"><table><thead><tr><th>Name</th><th>Prices</th><th class="n">Products</th><th></th></tr></thead><tbody>
  ${d.profiles.map((p, i) => `<tr><td><b>${esc(tr(p.title) || p.id)}</b><br><small><code>${esc(p.id)}</code></small></td><td>${esc(profileSummary(d, p.id))}${p.free_from != null ? `<br><small>${p.free_from ? `free from ${esc(amountText(p.free_from))}` : 'never free'}</small>` : ''}${p.per_item ? `<br><small>+ ${esc(amountText(p.per_item))} per extra item</small>` : ''}${d.syncs[p.id]?.error ? '<br><small class="error">the daily update failed, see Edit</small>' : d.syncs[p.id]?.auto ? '<br><small>updated every day</small>' : ''}</td><td class="n">${p.products.length}</td>
    <td class="n"><button class="btn small" data-members="${i}">Products</button> <a class="btn small" href="#delivery/${encodeURIComponent(p.id)}">Edit</a> <button class="btn small danger" data-del="${i}">Delete</button></td></tr>`).join('')}
  <tr><td><b>Standard</b><br><small>products without a list</small></td><td>${esc(standardText(d))}</td><td class="n">${Math.max(0, products.length - linked)}</td><td></td></tr>
  </tbody></table></div>`;
  $('#countries').addEventListener('click', run(async () => {
    const f = await dialog('Delivery countries', `<div class="members">${byName([...new Set([...COUNTRIES, ...d.countries])]).map(([cc, name]) => `<label class="check"><input type="checkbox" name="cc" value="${esc(cc)}" ${d.countries.includes(cc) ? 'checked' : ''}> ${esc(name)}</label>`).join('')}</div>`, 'Save');
    if (!f) return;
    await api('/site/delivery/countries', { method: 'PUT', body: { countries: f.getAll('cc') } }); changed(); toast('Saved. Publishing…'); routes.delivery();
  }));
  $$('[data-del-method]', view).forEach((b) => b.addEventListener('click', run(async () => {
    const m = d.methods[b.dataset.delMethod];
    if (!(await confirmBox(`Delete the delivery method "${tr(m.title) || m.id}"?`, 'Delete'))) return;
    await api('/site/delivery/methods/' + encodeURIComponent(m.id), { method: 'DELETE' }); changed(); toast('Deleted'); routes.delivery();
  })));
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

function editMethod(d, m) {
  const isNew = !m;
  m = m || { id: '', title: {}, description: {}, price: 0 };
  const val = (v) => (v ? String(v) : '');
  const def = defLang();
  const others = langs().filter((l) => l !== def);
  const only = m.countries || [];
  const text = (l) => `<label>Name (${esc(l.toUpperCase())}) <input name="title_${esc(l)}" value="${esc(l === def ? tr(m.title) : m.title[l] || '')}" ${l === def ? 'required placeholder="Standard delivery"' : ''}></label>
    <label>Note (${esc(l.toUpperCase())}) <input name="description_${esc(l)}" value="${esc(l === def ? tr(m.description || {}) : m.description?.[l] || '')}" ${l === def ? 'placeholder="2 to 3 working days"' : ''}></label>`;
  view.innerHTML = `<p><a href="#delivery">← Delivery</a></p>
  <form id="mf" class="stack" novalidate>
  <div class="row between"><h1>${isNew ? 'New delivery method' : esc(tr(m.title) || m.id)}</h1><button class="btn primary" type="submit">${isNew ? 'Create' : 'Save'}</button></div>
  <div class="card"><h2>Price (${esc(ME.currency || 'EUR')})</h2><div class="form cols">
    <label>Price <input name="price" inputmode="decimal" value="${isNew ? '' : esc(String(m.price))}" required> <small>0 = always free</small></label>
    <label>Free from this cart total <input name="free_from" inputmode="decimal" value="${val(m.free_from)}" placeholder="never free"> <small>products only, before any coupon</small></label>
    <label>Per extra item <input name="per_item" inputmode="decimal" value="${val(m.per_item)}" placeholder="0"> <small>added for each further item</small></label></div>
    <p class="muted">A price list per country replaces this price for its products. It also follows the free delivery amount above, unless it has its own.</p></div>
  <div class="card"><h2>Name</h2><div class="form cols">${text(def)}</div>
    ${others.length ? `<details><summary>Other languages</summary><div class="form cols mt">${others.map(text).join('')}</div></details>` : ''}</div>
  <div class="card"><h2>Where</h2><div class="form"><label class="check"><input type="checkbox" name="pickup" ${m.pickup ? 'checked' : ''}> Pickup: the customer collects the order, no address asked</label></div>
    <details ${only.length ? 'open' : ''}><summary>Only for some countries</summary><p class="muted">Nothing ticked = every delivery country.</p>
    <div class="form cols prices">${byName(d.countries).map(([cc, name]) => `<label class="check"><input type="checkbox" name="cc" value="${esc(cc)}" ${only.includes(cc) ? 'checked' : ''}> ${esc(name)}</label>`).join('')}</div></details></div>
  </form>`;
  const form = $('#mf');
  const saved = guardForm(form);
  form.addEventListener('submit', run(async (e) => {
    e.preventDefault();
    const f = new FormData(form);
    const num = priceField(f);
    const title = textFields(f, 'title');
    if (!title[def]) throw new Error('Give it a name');
    const price = num('price', 'Price');
    if (price === undefined) throw new Error('Give a price, or 0 for free delivery');
    const method = { id: m.id, title, description: textFields(f, 'description'), price, free_from: num('free_from', 'Free from') || 0, per_item: num('per_item', 'Per extra item') || 0, countries: f.getAll('cc'), pickup: !!f.get('pickup') };
    await api('/site/delivery/methods', { body: { old_id: m.id, method } });
    saved(); changed(); toast('Saved. Publishing…'); go('delivery');
  }));
}

/* ---------------- prices from a shipping platform ---------------- */
function platformCard(d, p) {
  const y = d.syncs[p.id];
  if (!d.platform) return `<div class="card"><h2>Prices from a carrier</h2><p class="muted">Connect Sendcloud on the <a href="#suppliers">Suppliers</a> page to fill this list with the prices of bpost, DHL and others.</p></div>`;
  const v = y || { grams: 0, vat: 21, extra_cents: 0, round_cents: 10, carrier: '', auto: false };
  const round = [[0, 'to the cent'], [10, 'up to €0.10'], [50, 'up to €0.50'], [100, 'up to €1.00']];
  return `<div class="card" id="platform"><h2>Prices from ${esc(d.platform)}</h2>
    ${y?.error ? `<p class="notice bad">The last update failed: ${esc(y.error)}</p>` : ''}
    <div class="form cols"><label>Parcel weight (kg) <input name="s_kg" inputmode="decimal" value="${v.grams ? v.grams / 1000 : ''}" placeholder="0.5"> <small>with the packaging</small></label>
    <label>Carrier <select name="s_carrier"><option value="">The cheapest</option>${v.carrier ? `<option value="${esc(v.carrier)}" selected>${esc(v.carrier)}</option>` : ''}</select> <small>get the prices once to see your carriers</small></label>
    <label>Add VAT (%) <input name="s_vat" inputmode="decimal" value="${v.vat}"> <small>0 if ${esc(d.platform)} already includes it</small></label>
    <label>Add per parcel <input name="s_extra" inputmode="decimal" value="${v.extra_cents ? v.extra_cents / 100 : ''}" placeholder="0"> <small>packaging, your time</small></label>
    <label>Round <select name="s_round">${round.map(([c, t]) => `<option value="${c}" ${c === v.round_cents ? 'selected' : ''}>${t.replace('€', esc((ME.currency || 'EUR') + ' '))}</option>`).join('')}</select></label></div>
    <div class="row mt"><button class="btn" type="button" id="get-rates">Get the prices</button>
    <label class="check"><input type="checkbox" name="s_auto" ${v.auto ? 'checked' : ''}> Update these prices every day</label></div>
    <p class="muted" id="rates-note">${y && y.auto ? `Last check: ${esc(day(y.checked))}. ` : ''}The prices are filled in below for you to check, and published only when you save. Countries set to 0 stay free.</p>
    <p class="muted">The daily update changes only the countries that have a price in the list. It stops and emails you if a price moves by more than half.</p></div>`;
}

// syncSettings reads the platform card; null when no weight is given.
function syncSettings(form) {
  const f = new FormData(form);
  const num = (k) => priceField(f)(k, { s_vat: 'VAT', s_extra: 'Add per parcel' }[k]) || 0;
  const kg = String(f.get('s_kg') || '').trim().replace(',', '.');
  if (kg === '') {
    if (f.get('s_auto')) throw new Error('Give the parcel weight for the daily update');
    return null;
  }
  if (!/^\d+(\.\d{1,3})?$/.test(kg) || parseFloat(kg) <= 0) throw new Error(`Parcel weight: "${kg}" is not a weight in kg`);
  return { grams: Math.round(parseFloat(kg) * 1000), carrier: f.get('s_carrier') || '', vat: num('s_vat'), extra_cents: Math.round(num('s_extra') * 100), round_cents: Number(f.get('s_round')), auto: !!f.get('s_auto') };
}

function bindPlatform(form, list, after) {
  const button = $('#get-rates');
  button.addEventListener('click', run(async () => {
    const sync = syncSettings(form);
    if (!sync) throw new Error('Give the parcel weight first');
    const note = $('#rates-note');
    button.disabled = true; note.textContent = 'Asking for the prices…';
    let r;
    try { r = await api('/site/delivery/rates', { body: sync }); } catch (e) { note.textContent = e.message; throw e; } finally { button.disabled = false; }
    const sel = form.elements.s_carrier;
    sel.replaceChildren(new Option('The cheapest', ''), ...r.carriers.map(([code, name]) => new Option(name, code)));
    if (sync.carrier && !r.carriers.some(([c]) => c === sync.carrier)) sel.append(new Option(sync.carrier, sync.carrier));
    sel.value = sync.carrier;
    let filled = 0; const free = [];
    for (const [cc, name] of list) {
      const input = form.elements['price_' + cc];
      if (!(cc in r.prices)) continue;
      if (input.value.trim() !== '' && Number(input.value.replace(',', '.')) === 0) { free.push(name); continue; }
      input.value = r.prices[cc].toFixed(2); filled++;
      const q = r.rates[cc];
      input.title = `${q.carrier_name}, ${q.option}: ${money(q.cents, q.currency)}${q.hours ? `, about ${Math.ceil(q.hours / 24)} days` : ''}`;
    }
    form.dispatchEvent(new Event('input')); after();
    const names = r.missing.map(countryName);
    note.textContent = `${filled} prices filled in, not saved yet.${free.length ? ` Kept free: ${free.join(', ')}.` : ''}${names.length ? ` No offer for ${names.join(', ')}: their price did not change.` : ''} Hold the mouse over a price to see the carrier.`;
  }));
}

function editProfile(d, p) {
  const isNew = !p;
  p = p || { id: '', title: {}, prices: {}, products: [] };
  const list = byName([...d.countries, ...Object.keys(p.prices).filter((cc) => cc !== '*' && !d.countries.includes(cc))]);
  const val = (v) => (v == null ? '' : String(v));
  const others = langs().filter((l) => l !== defLang());
  view.innerHTML = `<p><a href="#delivery">← Delivery</a></p>
  <form id="df" class="stack" novalidate>
  <div class="row between"><h1>${isNew ? 'New price list' : esc(tr(p.title) || p.id)}</h1><button class="btn primary" type="submit">${isNew ? 'Create' : 'Save'}</button></div>
  <div class="card"><div class="form cols"><label>Name (${esc(defLang().toUpperCase())}) <input name="title_${esc(defLang())}" value="${esc(tr(p.title))}" required placeholder="T-shirt, large print…"></label>
    <label>Free from this cart total <input name="free_from" inputmode="decimal" value="${val(p.free_from)}" placeholder="as the standard delivery"> <small>0 = never free</small></label>
    <label>Per extra item <input name="per_item" inputmode="decimal" value="${val(p.per_item)}" placeholder="as the standard delivery"> <small>added for each further item</small></label></div>
    <p class="muted">The name is shown on the shipping page.</p>
    ${others.length ? `<details><summary>Name in the other languages</summary><div class="form cols mt">${others.map((l) => `<label>${esc(l.toUpperCase())} <input name="title_${esc(l)}" value="${esc(p.title[l] || '')}"></label>`).join('')}</div></details>` : ''}</div>
  ${platformCard(d, p)}
  <div class="card"><h2>Price per country (${esc(ME.currency || 'EUR')})</h2>
    <div class="form cols"><label><b>All other countries</b> <input name="price_*" inputmode="decimal" value="${val(p.prices['*'])}" placeholder="not delivered"></label></div>
    <p class="muted">Used for each country left empty below. Leave it empty too if this product must not be sent to the countries without a price. 0 = free delivery.</p>
    <div class="form cols prices">${list.map(([cc, name]) => `<label>${esc(name)}${d.countries.includes(cc) ? '' : ' <small>(not a delivery country)</small>'} <input name="price_${esc(cc)}" data-price inputmode="decimal" value="${val(p.prices[cc])}"></label>`).join('')}</div></div>
  </form>`;
  const form = $('#df');
  const saved = guardForm(form);
  if (d.platform) bindPlatform(form, list, () => hint());
  const hint = () => { const v = form.elements['price_*'].value.trim(); $$('[data-price]', form).forEach((i) => { i.placeholder = v || 'not delivered'; }); };
  form.elements['price_*'].addEventListener('input', hint); hint();
  form.addEventListener('submit', run(async (e) => {
    e.preventDefault();
    const f = new FormData(form);
    const num = priceField(f);
    const title = textFields(f, 'title');
    if (!title[defLang()]) throw new Error('Give it a name');
    const prices = {};
    for (const [cc, name] of [['*', 'All other countries'], ...list]) { const v = num('price_' + cc, name); if (v !== undefined) prices[cc] = v; }
    const sync = d.platform ? syncSettings(form) : d.syncs[p.id] || null;
    const profile = { id: p.id, title, prices, free_from: num('free_from', 'Free from'), per_item: num('per_item', 'Per extra item') };
    await api('/site/delivery', { body: { old_id: p.id, profile, sync } });
    saved(); changed(); toast('Saved. Publishing…'); go('delivery');
  }));
}
