// Suppliers page: API connections (AliExpress, print on demand, custom APIs, parcel
// tracking), and the links between the shop's products and the suppliers' products.
// The forms are drawn from the field list the server sends for each service.
'use strict';

const connURL = (id, rest = '') => '/suppliers/connections/' + encodeURIComponent(id) + rest;
const GROUPS = [['supplier', 'Dropshipping'], ['pod', 'Print on demand'], ['custom', 'Custom API'], ['shipping', 'Shipping prices'], ['tracking', 'Parcel tracking']];
const kindOf = (d, id) => (d.connections.find((c) => c.id === id) || { kind: id }).kind;

routes.suppliers = async () => {
  const [st, maps, d] = await Promise.all([api('/settings'), api('/suppliers/mappings'), api('/suppliers/connections')]);
  const tok = st.aliexpress.token || {}; const aeOn = !!tok.access_token;
  const linked = (id) => maps.filter((m) => m.supplier === id).length;
  const card = (k, c) => {
    const server = !c && (d.server || []).includes(k.id);
    const state = c ? (c.enabled ? badge('on').replace('badge on', 'badge ok') : badge('off')) : server ? '<span class="badge ok">set on the server</span>' : '<span class="muted">not connected</span>';
    const id = c ? c.id : k.id; const can = c || server;
    return `<div class="card" data-id="${esc(id)}" data-kind="${esc(k.id)}"><div class="row between"><h2>${esc(c ? c.name : k.name)}</h2>${state}</div>
      <p class="muted">${esc(k.about)}</p>
      ${k.id === 'aliexpress' && can ? `<p>${aeOn ? `Account <b>${esc(tok.account || 'connected')}</b>${tok.expires_at ? ', valid until ' + esc(day(tok.expires_at)) : ''}` : '<span class="error">Buyer account not connected yet.</span>'}</p>` : ''}
      ${can && !['tracking', 'shipping'].includes(k.group) ? `<p><small>${linked(id)} linked products</small></p>` : ''}
      <div class="row"><button class="btn small ${can ? '' : 'primary'}" data-do="edit">${c ? 'Settings' : 'Set up'}</button>
      ${k.id === 'aliexpress' && can ? `<button class="btn small ${aeOn ? '' : 'primary'}" data-do="account">${aeOn ? 'Reconnect account' : 'Connect account'}</button>${aeOn ? '<button class="btn small" data-do="disconnect">Disconnect account</button>' : ''}` : ''}
      ${can ? '<button class="btn small" data-do="test">Test</button>' : ''}
      ${can && k.products ? `<a class="btn small" href="#link/${encodeURIComponent(id)}">Link products</a>` : ''}
      ${c && k.webhook ? '<button class="btn small" data-do="webhook">Webhook</button>' : ''}
      ${c ? '<button class="btn small danger" data-do="remove">Remove</button>' : ''}</div></div>`;
  };
  const section = ([g, title]) => {
    const cards = d.kinds.filter((k) => k.group === g).flatMap((k) => {
      const mine = d.connections.filter((c) => c.kind === k.id);
      return k.many ? [...mine.map((c) => card(k, c)), card(k, null)] : [card(k, mine[0])];
    });
    return `<h2 class="mt">${title}</h2><div class="grid g3">${cards.join('')}</div>`;
  };
  const name = (id) => (d.connections.find((c) => c.id === id) || d.kinds.find((k) => k.id === id) || { name: id }).name;
  view.innerHTML = `<div class="row between"><h1>Suppliers</h1><div class="row"><button class="btn" id="sync">Check orders now</button><button class="btn" id="track">Check parcels now</button></div></div>
  <p class="notice">When an order is paid, its linked products are ordered at their supplier ${st.auto_fulfil ? 'automatically' : 'when you press “Order at supplier” on the order'}, with the customer's address. Orders and parcels are checked every ${esc(st.supplier_sync.replace(/(\d+[hm])(0m)?0s$/, '$1'))}, and tracking numbers are emailed to the customer. Products without a link are shipped by you.</p>
  ${GROUPS.map(section).join('')}
  <h2 class="mt">Linked products</h2>
  <div class="table-wrap">${maps.length ? `<table><thead><tr><th>Shop SKU</th><th>Supplier</th><th>Product</th><th>Variant</th><th>Shipping</th><th class="n">Cost</th></tr></thead><tbody>
  ${maps.map((m) => `<tr><td>${esc(m.sku)}</td><td>${esc(name(m.supplier))}</td><td>${m.supplier === 'aliexpress' ? `<a href="https://www.aliexpress.com/item/${esc(m.product_id)}.html" target="_blank" rel="noopener">${esc(m.product_id)}</a>` : esc(m.product_id)}</td><td><small>${esc(m.sku_attr || m.print_file)}</small></td><td>${esc(m.shipping)}</td><td class="n">${m.cost_cents ? esc(money(m.cost_cents, m.currency || 'USD')) : ''}</td></tr>`).join('')}</tbody></table>` : '<p class="empty">No linked product yet: use “Link products” on a supplier, or “Supplier” on a line of Stock &amp; suppliers.</p>'}</div>`;

  const acts = {
    edit: async (id, k, c) => { if (await editConnection(k, c)) routes.suppliers(); },
    account: async () => { const r = await api('/suppliers/aliexpress/connect'); location.href = r.url; },
    disconnect: async () => { if (await confirmBox('Disconnect the AliExpress account?', 'Disconnect')) { await api('/suppliers/aliexpress/disconnect', { body: {} }); routes.suppliers(); } },
    test: async (id) => { toast('Testing…'); const r = await api(connURL(id, '/test'), { body: {} }); toast(r.message || 'Connected'); },
    webhook: async (id, k) => {
      const r = await api(connURL(id, '/webhook'), { body: {} });
      await dialog('Webhook of ' + k.name, `<p class="muted">Optional: with this address, ${esc(k.name)} tells the shop about news right away. Add it there as a webhook for: ${esc(k.webhook)}. It holds a key, so keep it private.</p><label>Address <textarea readonly rows="3">${esc(r.url)}</textarea></label>`, 'Close');
    },
    remove: async (id, k, c) => {
      if (!await confirmBox(`Remove ${c.name} and its keys from this shop?`, 'Remove')) return;
      const r = await api(connURL(id), { method: 'DELETE' }); ME.suppliers = r.suppliers || ME.suppliers; toast('Removed'); routes.suppliers();
    },
  };
  $$('[data-do]', view).forEach((b) => b.addEventListener('click', run(async () => {
    const box = b.closest('[data-id]'); const k = d.kinds.find((x) => x.id === box.dataset.kind);
    b.disabled = true;
    try { await acts[b.dataset.do](box.dataset.id, k, d.connections.find((c) => c.id === box.dataset.id)); } finally { b.disabled = false; }
  })));
  $('#sync').addEventListener('click', run(async () => { const r = await api('/suppliers/sync', { body: {} }); toast(r.updated + ' orders updated'); }));
  $('#track').addEventListener('click', run(async () => { const r = await api('/suppliers/tracking/sync', { body: {} }); toast(r.updated + ' parcels updated'); }));
};

// editConnection draws the form of a service. Returns true when saved. A refused form
// opens again with what was typed.
async function editConnection(k, c) {
  let vals = c ? { ...c.values } : {}; let name = c ? c.name : ''; let on = c ? c.enabled : true; let error = '';
  const secrets = (c && c.secrets) || {};
  for (;;) {
    const input = (f) => {
      const v = vals[f.key] || (f.type === 'secret' ? '' : f.default || ''); const n = `name="v_${esc(f.key)}"`; const help = f.help ? `<small>${esc(f.help)}</small>` : '';
      if (f.type === 'bool') return `<div><label class="check"><input type="checkbox" ${n} ${v === '1' ? 'checked' : ''}> ${esc(f.label)}</label>${help}</div>`;
      const label = esc(f.label) + (f.required ? ' *' : '');
      if (f.type === 'select') return `<label>${label} <select ${n}>${f.options.map((o) => `<option ${o === v ? 'selected' : ''}>${esc(o)}</option>`).join('')}</select>${help}</label>`;
      if (f.type === 'textarea') return `<label>${label} <textarea ${n} class="code" rows="${Math.min(16, Math.max(3, v.split('\n').length))}">${esc(v)}</textarea>${help}</label>`;
      if (f.type === 'secret') return `<label>${label} <input type="password" ${n} autocomplete="new-password" value="${esc(v)}" placeholder="${secrets[f.key] ? 'saved, leave empty to keep it' : ''}">${help}</label>`;
      return `<label>${label} <input ${n} value="${esc(v)}" ${f.type === 'url' ? 'inputmode="url" placeholder="https://"' : ''}>${help}</label>`;
    };
    const groups = [...new Set(k.fields.map((f) => f.group || ''))];
    const body = groups.map((g, i) => {
      const inner = k.fields.filter((f) => (f.group || '') === g).map(input).join('');
      return g ? `<details ${i < 2 ? 'open' : ''}><summary>${esc(g)}</summary><div class="form mt">${inner}</div></details>` : inner;
    }).join('');
    const f = await dialog((c ? 'Settings: ' : 'Connect ') + (c ? c.name : k.name), `${error ? `<p class="notice bad">${esc(error)}</p>` : ''}
      ${k.url ? `<p class="muted">Get the key at <a href="${esc(k.url)}" target="_blank" rel="noopener">${esc(k.url.replace('https://', ''))}</a>.</p>` : ''}
      ${k.many ? `<label>Name <input name="name" value="${esc(name)}" required></label>` : ''}${body}
      <label class="check"><input type="checkbox" name="enabled" ${on ? 'checked' : ''}> Active</label>`);
    if (!f) return false;
    vals = {};
    for (const x of k.fields) vals[x.key] = x.type === 'bool' ? (f.get('v_' + x.key) ? '1' : '') : f.get('v_' + x.key) || '';
    name = k.many ? f.get('name') : k.name; on = !!f.get('enabled');
    try {
      const r = await api('/suppliers/connections', { body: { id: c ? c.id : '', kind: k.id, name, enabled: on, values: vals } });
      ME.suppliers = r.suppliers || []; toast(k.id === 'aliexpress' && !c ? 'Saved. Now connect the account.' : 'Saved. Press Test to check it.');
      return true;
    } catch (e) { if (e.message === 'Signed out') throw e; error = e.message; }
  }
}

/* ---------------- link a supplier product to a shop product ---------------- */
const words = (s) => String(s || '').toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '').split(/[^a-z0-9]+/).filter(Boolean);
const holds = (list, part) => list.some((_, i) => part.every((w, j) => list[i + j] === w));
// guessVariant finds the one supplier variant that names every option of a shop variant
// (or has its SKU). Two candidates, or none: the owner chooses.
function guessVariant(p, variants) {
  const same = variants.filter((v) => v.sku && v.sku.toLowerCase() === p.sku.toLowerCase());
  if (same.length === 1) return same[0];
  const opts = String(p.options || '').split(' / ').map(words).filter((x) => x.length);
  const fit = opts.length ? variants.filter((v) => { const w = words(v.title); return opts.every((o) => holds(w, o)); }) : variants;
  return fit.length === 1 ? fit[0] : null;
}
const cost = (v) => (v.cost_cents ? ' · ' + money(v.cost_cents, v.currency || 'USD') : '');

routes.link = async (id, pid) => {
  const d = await api('/suppliers/connections');
  const name = (d.connections.find((c) => c.id === id) || d.kinds.find((k) => k.id === id) || { name: id }).name;
  if (pid) return linkOne(id, pid, name);
  const ae = kindOf(d, id) === 'aliexpress';
  view.innerHTML = `<h1><a href="#suppliers">Suppliers</a> / ${esc(name)}</h1>
  <form class="filters" id="f"><label>Search <input name="q" ${ae ? 'placeholder="words, product id or address" size="40"' : ''}></label><button class="btn">Search</button></form>
  <div class="table-wrap" id="list"></div><div class="row mt"><button class="btn" id="more" hidden>More</button></div>`;
  let page = 1; let all = [];
  const load = run(async () => {
    const q = $('#f').elements.q.value.trim();
    const num = ae && (q.match(/\/item\/(\d+)/) || q.match(/^(\d{8,})$/));
    if (num) { go('link/' + encodeURIComponent(id) + '/' + num[1]); return; }
    if (ae && !q) { $('#list').innerHTML = '<p class="empty">Search AliExpress, or paste the address of a product.</p>'; return; }
    if (page === 1) { all = []; $('#list').innerHTML = '<p class="empty">Loading…</p>'; }
    let r;
    try { r = await api(connURL(id, `/products?page=${page}&q=${encodeURIComponent(q)}`)); } catch (e) { $('#list').innerHTML = `<p class="empty error">${esc(e.message)}</p>`; return; }
    all.push(...r.products); $('#more').hidden = !r.more;
    $('#list').innerHTML = all.length ? `<table><tbody>${all.map((p) => `<tr><td>${p.image ? `<img class="thumb" src="${esc(p.image)}" alt="">` : ''}</td><td><b>${esc(p.title)}</b><br><small>${esc(p.id)}</small></td><td class="n"><a class="btn small" href="#link/${encodeURIComponent(id)}/${encodeURIComponent(p.id)}">Link</a></td></tr>`).join('')}</tbody></table>` : '<p class="empty">No product found.</p>';
  });
  $('#f').addEventListener('submit', (e) => { e.preventDefault(); page = 1; load(); });
  $('#more').addEventListener('click', () => { page++; load(); });
  await load();
};

async function linkOne(id, pid, name) {
  const [sp, list] = await Promise.all([api(connURL(id, '/products?id=' + encodeURIComponent(pid))), api('/products')]);
  const variants = sp.variants || []; const products = [...new Map(list.map((p) => [p.product, p.name])).entries()];
  const near = products.find(([, n]) => words(n).join(' ') === words(sp.title).join(' '));
  view.innerHTML = `<h1><a href="#suppliers">Suppliers</a> / <a href="#link/${encodeURIComponent(id)}">${esc(name)}</a></h1>
  <div class="card"><div class="row">${sp.image ? `<img class="thumb" src="${esc(sp.image)}" alt="">` : ''}<div><b>${esc(sp.title)}</b><br><small>${esc(sp.id)} · ${variants.length} variants</small></div></div>
  <label class="mt">Shop product <select id="prod"><option value="">choose…</option>${products.map(([k, n]) => `<option value="${esc(k)}" ${near && near[0] === k ? 'selected' : ''}>${esc(n)} (${esc(k)})</option>`).join('')}</select></label></div>
  <div id="rows" class="mt"></div>`;
  const draw = () => {
    const rows = list.filter((p) => p.product === $('#prod').value);
    if (!rows.length) { $('#rows').innerHTML = ''; return; }
    $('#rows').innerHTML = `<p class="muted">Check each line: this variant is what the customer receives. Lines left on “not linked” do not change.</p>
    <div class="table-wrap"><table><thead><tr><th>Shop variant</th><th>Variant at ${esc(name)}</th></tr></thead><tbody>${rows.map((p, i) => {
      const cur = p.mapping && p.mapping.supplier === id && p.mapping.product_id === sp.id && p.mapping.sku_attr; const g = cur ? variants.find((v) => v.id === cur) : guessVariant(p, variants);
      return `<tr><td>${esc(p.options || p.name)}<br><small>${esc(p.sku)}${p.mapping ? ' · now: ' + esc(p.mapping.supplier) : ''}</small></td><td><select data-row="${i}"><option value="">not linked</option>${variants.map((v, j) => `<option value="${j}" ${v === g ? 'selected' : ''}>${esc(v.title)}${esc(cost(v))}${v.disabled ? ' · unavailable' : ''}</option>`).join('')}</select></td></tr>`;
    }).join('')}</tbody></table></div><button class="btn primary mt" id="save">Save the links</button>`;
    $('#save').addEventListener('click', run(async () => {
      const body = $$('[data-row]', view).filter((s) => s.value !== '').map((s) => {
        const p = rows[s.dataset.row]; const v = variants[s.value];
        const old = p.mapping && p.mapping.supplier === id && p.mapping.sku === p.sku ? p.mapping : {};
        return { ...old, sku: p.sku, supplier: id, product_id: sp.id, sku_attr: v.id, cost_cents: v.cost_cents || old.cost_cents || 0, currency: v.currency || old.currency || '' };
      });
      if (!body.length) { toast('No variant chosen', true); return; }
      const r = await api('/suppliers/mappings/bulk', { body }); toast(r.saved + ' links saved'); go('suppliers');
    }));
  };
  $('#prod').addEventListener('change', draw); draw();
}

/* ---------------- one link, from Stock & suppliers ---------------- */
async function editMapping(p) {
  const d = await api('/suppliers/connections');
  const m = p.mapping || {};
  const ids = [...new Set([...ME.suppliers, ...(m.supplier ? [m.supplier] : [])])];
  if (!ids.length) { toast('Connect a supplier first', true); go('suppliers'); return; }
  const name = (id) => (d.connections.find((c) => c.id === id) || d.kinds.find((k) => k.id === id) || { name: id }).name;
  const cur = m.supplier || ids[0];
  const answer = dialog('Supplier: ' + p.name + (p.options ? ' — ' + p.options : ''), `
    <p class="muted">When an order with this item is paid, it is ordered at the supplier and shipped to the customer. Leave the product id empty to ship it yourself.</p>
    <label>Applies to <select name="sku"><option value="${esc(p.sku)}">this variant (${esc(p.sku)})</option>${p.sku !== p.product ? `<option value="${esc(p.product)}" ${m.sku === p.product ? 'selected' : ''}>every variant (${esc(p.product)})</option>` : ''}</select></label>
    <div class="form cols"><label>Supplier <select name="supplier">${ids.map((s) => `<option value="${esc(s)}" ${cur === s ? 'selected' : ''}>${esc(name(s))}</option>`).join('')}</select></label>
    <label>Product id<span data-for="aliexpress"> or address</span> <input name="product_id" value="${esc(m.product_id)}"></label></div>
    <div class="row" data-for="lookup"><button type="button" class="btn small" id="lookup">Show the variants</button><span id="lk" class="muted"></span></div><div id="skus"></div>
    <label data-for="gelato">Address of the print file <input name="print_file" inputmode="url" value="${esc(m.print_file)}" placeholder="https://"></label>
    <div class="form cols"><label data-for="variant">Variant <input name="sku_attr" value="${esc(m.sku_attr)}"></label>
    <label>Delivery service <input name="shipping" value="${esc(m.shipping)}" placeholder="the supplier's default"></label>
    <label>Units per item <input name="multiply" type="number" min="1" value="${m.multiply || 1}"></label>
    <label>Purchase price <input name="cost" inputmode="decimal" value="${m.cost_cents ? (m.cost_cents / 100).toFixed(2) : ''}"></label>
    <label>Currency <input name="currency" value="${esc(m.currency || 'USD')}" size="4"></label></div>
    <div class="row" data-for="aliexpress"><button type="button" class="btn small" id="freight">Show the delivery services</button><span id="fr" class="muted"></span></div><div id="services"></div>
    <label>Note <input name="note" value="${esc(m.note)}"></label>
    ${p.mapping ? '<label class="check"><input type="checkbox" name="remove"> Remove this link</label>' : ''}`);
  const form = $('#dialog-form'); const el = form.elements; let skuID = '';
  const shape = () => {
    const kind = kindOf(d, el.supplier.value); const k = d.kinds.find((x) => x.id === kind) || {};
    const show = { aliexpress: kind === 'aliexpress', gelato: kind === 'gelato' || kind === 'custom', lookup: !!k.products, variant: kind !== 'gelato' };
    $$('[data-for]', form).forEach((e) => { e.hidden = !show[e.dataset.for]; });
    $('#skus').innerHTML = ''; $('#services').innerHTML = ''; $('#lk').textContent = ''; $('#fr').textContent = '';
  };
  el.supplier.addEventListener('change', shape); shape();
  $('#lookup').addEventListener('click', async () => {
    if (!el.product_id.value.trim()) { $('#lk').textContent = 'Type the product id first.'; return; }
    $('#lk').textContent = 'Loading…';
    try {
      const prod = await api(connURL(el.supplier.value, '/products?id=' + encodeURIComponent(el.product_id.value)));
      const vs = prod.variants || []; const g = guessVariant(p, vs);
      $('#lk').textContent = prod.title || '';
      $('#skus').innerHTML = `<div class="sku-pick">${vs.map((v, i) => `<label><input type="radio" name="pick" value="${i}"> ${esc(v.title)}${esc(cost(v))}${v.stock ? ' · stock ' + esc(v.stock) : ''}${v === g ? ' <span class="badge ok">looks right</span>' : ''}</label>`).join('')}</div>`;
      $$('#skus input').forEach((r) => r.addEventListener('change', () => {
        const v = vs[r.value]; el.sku_attr.value = v.id; skuID = v.sku || '';
        if (v.cost_cents) { el.cost.value = (v.cost_cents / 100).toFixed(2); if (v.currency) el.currency.value = v.currency; }
      }));
    } catch (err) { $('#lk').textContent = err.message; }
  });
  $('#freight').addEventListener('click', async () => {
    if (!skuID) { $('#fr').textContent = 'Show the variants and choose one first.'; return; }
    $('#fr').textContent = 'Loading…';
    try {
      const list = await api(connURL('aliexpress', `/freight?product=${encodeURIComponent(el.product_id.value)}&sku=${encodeURIComponent(skuID)}&currency=${encodeURIComponent(el.currency.value)}`));
      $('#fr').textContent = list.length ? 'For Belgium, one item:' : 'No delivery service for Belgium.';
      $('#services').innerHTML = list.length ? `<div class="sku-pick">${list.map((s) => `<label><input type="radio" name="svc" value="${esc(s.code)}"> ${esc(s.company || s.code)} · ${esc(money(s.fee_cents, s.currency || 'USD'))}${s.max_days ? ` · ${s.min_days}–${s.max_days} days` : ''}${s.tracked ? ' · tracked' : ''}</label>`).join('')}</div>` : '';
      $$('#services input').forEach((r) => r.addEventListener('change', () => { el.shipping.value = r.value; }));
    } catch (err) { $('#fr').textContent = err.message; }
  });
  const f = await answer;
  if (!f) return;
  if (f.get('remove') || !f.get('product_id')) {
    if (p.mapping) { await api('/suppliers/mappings/' + encodeURIComponent(m.sku), { method: 'DELETE' }); toast('Link removed'); }
    return routes.products();
  }
  const kind = kindOf(d, f.get('supplier'));
  await api('/suppliers/mappings', { body: { sku: f.get('sku'), supplier: f.get('supplier'), product_id: String(f.get('product_id')).trim().replace(/^.*\/item\/(\d+).*$/, '$1'),
    sku_attr: kind === 'gelato' ? '' : f.get('sku_attr'), print_file: kind === 'gelato' || kind === 'custom' ? f.get('print_file') : '', shipping: f.get('shipping'),
    multiply: parseInt(f.get('multiply'), 10) || 1, cost_cents: f.get('cost') ? toCents(f.get('cost')) : 0, currency: f.get('currency'), note: f.get('note') } });
  toast('Supplier saved'); routes.products();
}

/* ---------------- parcels on the order page ---------------- */
// parcelNews is the status, expected day and scans of a shipment.
function parcelNews(s) {
  const ev = s.events || [];
  return `${s.status ? '<br>' + badge(s.status).replace(/_/g, ' ') : ''}${s.eta && s.status !== 'delivered' ? ` <small>expected ${esc(day(s.eta))}</small>` : ''}
    ${ev.length ? `<details><summary><small>${esc(date(ev[0].time))} ${esc(ev[0].text)}${ev[0].location ? ', ' + esc(ev[0].location) : ''}</small></summary><ul class="timeline">${ev.map((e) => `<li><time>${esc(date(e.time))}</time>${esc(e.text)}${e.location ? ', ' + esc(e.location) : ''}</li>`).join('')}</ul></details>` : ''}`;
}
