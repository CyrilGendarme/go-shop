// go-shop admin panel. Plain JS, no build step; talks to <api>/admin/… with the
// session cookie (and the X-Shop-Admin header, required for changes).
'use strict';

const API = (document.querySelector('meta[name="shop-api"]')?.content || '/api/shop') + '/admin';
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const esc = (v) => String(v ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
let ME = { currency: 'EUR', statuses: [], events: [], suppliers: [] };
const money = (c, cur = ME.currency) => new Intl.NumberFormat(undefined, { style: 'currency', currency: cur || 'EUR' }).format((c || 0) / 100);
const toCents = (v) => Math.round(parseFloat(String(v).replace(',', '.')) * 100);
const date = (d) => (d && !String(d).startsWith('0001') ? new Date(d).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) : '');
const day = (d) => (d && !String(d).startsWith('0001') ? new Date(d).toLocaleDateString(undefined, { dateStyle: 'medium' }) : '');
const badge = (s) => `<span class="badge ${esc(s)}">${esc(String(s || '').replace('_', ' '))}</span>`;
const view = $('#view');

async function api(path, opts = {}) {
  const init = { method: opts.method || (opts.body !== undefined ? 'POST' : 'GET'), credentials: 'same-origin', headers: { 'X-Shop-Admin': '1' } };
  if (opts.body !== undefined) { init.headers['Content-Type'] = 'application/json'; init.body = JSON.stringify(opts.body); }
  const r = await fetch(API + path, init);
  if (r.status === 401 && !opts.noLogin) { showLogin(); throw new Error('Signed out'); }
  const data = await r.json().catch(() => ({}));
  if (!r.ok) { const e = new Error(data.error || r.statusText); e.data = data; throw e; }
  return data;
}

function toast(msg, bad) {
  const t = $('#toast'); t.textContent = msg; t.className = 'toast' + (bad ? ' bad' : ''); t.hidden = false;
  clearTimeout(toast.t); toast.t = setTimeout(() => { t.hidden = true; }, bad ? 7000 : 3500);
}
const run = (fn) => async (...a) => { try { await fn(...a); } catch (e) { if (e.message !== 'Signed out') toast(e.message, true); } };

// dialog(title, fieldsHTML, okLabel) → FormData or null
function dialog(title, html, ok = 'Save', danger) {
  const d = $('#dialog'); const f = $('#dialog-form');
  f.innerHTML = `<h2>${esc(title)}</h2><div class="form">${html}</div><div class="actions"><button type="button" class="btn" value="cancel">Cancel</button><button class="btn ${danger ? 'danger' : 'primary'}" value="ok">${esc(ok)}</button></div>`;
  return new Promise((resolve) => {
    d.onclose = () => resolve(d.returnValue === 'ok' ? new FormData(f) : null);
    $('[value=cancel]', f).onclick = () => d.close('cancel'); // not a submit button: Enter confirms
    d.returnValue = ''; d.showModal(); $('input, select, textarea', f)?.focus();
  });
}
const confirmBox = async (msg, ok = 'Confirm', danger = true) => !!(await dialog(msg, '', ok, danger));

/* ---------------- auth ---------------- */
function showLogin() { $('#app').hidden = true; $('#login').hidden = false; $('#login-form input[name=password]').focus(); }
$('#login-form').addEventListener('submit', run(async (e) => {
  e.preventDefault();
  const f = new FormData(e.target);
  try {
    await api('/login', { body: { password: f.get('password'), name: f.get('name') }, noLogin: true });
  } catch (err) { $('#login-error').textContent = err.message; $('#login-error').hidden = false; return; }
  e.target.reset(); $('#login-error').hidden = true; start();
}));
$('#logout').addEventListener('click', run(async () => { await api('/logout', { body: {} }); showLogin(); }));

async function start() {
  try { ME = await api('/me', { noLogin: true }); } catch { showLogin(); return; }
  for (const k of ['statuses', 'events', 'suppliers', 'languages']) ME[k] = ME[k] || [];
  $('#login').hidden = true; $('#app').hidden = false;
  $('#shop-name').textContent = ME.shop || 'Shop';
  if (ME.site) $('#site-link').href = ME.site;
  route();
  if (ME.editor && typeof watchBuild === 'function') watchBuild();
}

/* ---------------- router ---------------- */
const routes = {};
function route() {
  const [name, ...rest] = (location.hash.slice(1) || 'dashboard').split('/');
  $$('[data-nav]').forEach((a) => a.classList.toggle('active', a.dataset.nav === name));
  view.innerHTML = '<p class="muted">Loading…</p>';
  (routes[name] || routes.dashboard)(...rest.map(decodeURIComponent)).catch((e) => {
    if (e.message !== 'Signed out') view.innerHTML = `<p class="notice bad">${esc(e.message)}</p>`;
  });
  view.focus({ preventScroll: true });
}
window.addEventListener('hashchange', route);
const go = (h) => { if (location.hash === '#' + h) route(); else location.hash = h; };

/* ---------------- dashboard ---------------- */
routes.dashboard = async (days = '30') => {
  const s = await api('/stats?days=' + days);
  const pill = $('#to-ship'); pill.textContent = s.to_ship; pill.hidden = !s.to_ship;
  const max = Math.max(1, ...s.per_day.map((d) => d.revenue_cents));
  const w = 1000 / s.per_day.length;
  const bars = s.per_day.map((d, i) => { const h = Math.round((d.revenue_cents / max) * 150); return `<rect x="${(i * w + 1).toFixed(1)}" y="${158 - h}" width="${Math.max(1, w - 2).toFixed(1)}" height="${h}"><title>${esc(d.day)}: ${d.orders} orders, ${esc(money(d.revenue_cents, s.currency))}</title></rect>`; }).join('');
  const countries = Object.entries(s.by_country || {}).sort((a, b) => b[1] - a[1]).slice(0, 8);
  view.innerHTML = `
  <div class="row between"><h1>Dashboard</h1>
    <div class="chips">${[7, 30, 90, 365].map((d) => `<button class="chip ${String(d) === days ? 'on' : ''}" data-days="${d}">${d} days</button>`).join('')}</div></div>
  <div class="kpis">
    <div class="kpi"><small>Revenue</small><b>${esc(money(s.revenue_cents - s.refunded_cents, s.currency))}</b></div>
    <div class="kpi"><small>Paid orders</small><b>${s.orders}</b></div>
    <div class="kpi"><small>Average order</small><b>${esc(money(s.average_cents, s.currency))}</b></div>
    <div class="kpi"><small>Refunded</small><b>${esc(money(s.refunded_cents, s.currency))}</b></div>
    ${s.supplier_cost_cents ? `<div class="kpi"><small>Gross margin</small><b>${esc(money(s.revenue_cents - s.refunded_cents - s.supplier_cost_cents, s.currency))}</b></div>` : ''}
    <a class="kpi ${s.to_ship ? 'alert' : ''}" href="#orders/paid,processing"><small>To ship</small><b>${s.to_ship}</b></a>
    <a class="kpi ${s.supplier_issues ? 'alert' : ''}" href="#orders/supplier-failed"><small>Supplier issues</small><b>${s.supplier_issues}</b></a>
    <div class="kpi"><small>Abandoned checkouts</small><b>${s.abandoned}</b></div>
  </div>
  <div class="card"><h2>Revenue per day</h2><svg class="chart" viewBox="0 0 1000 160" preserveAspectRatio="none" role="img" aria-label="Revenue per day">${bars}</svg></div>
  <div class="grid g3 mt">
    <div class="card"><h2>Best sellers</h2>${s.top_products?.length ? `<ul class="bars">${s.top_products.map((p) => `<li><span>${esc(p.name)} <small>× ${p.units}</small></span><b>${esc(money(p.revenue_cents, s.currency))}</b></li>`).join('')}</ul>` : '<p class="muted">No sales yet.</p>'}</div>
    <div class="card"><h2>Countries</h2>${countries.length ? `<ul class="bars">${countries.map(([c, v]) => `<li><span>${esc(c)}</span><b>${esc(money(v, s.currency))}</b></li>`).join('')}</ul>` : '<p class="muted">—</p>'}</div>
    <div class="card"><h2>Orders by status</h2><ul class="bars">${Object.entries(s.by_status).map(([k, v]) => `<li><a href="#orders/${esc(k)}">${badge(k)}</a><b>${v}</b></li>`).join('')}</ul>
      ${s.low_stock?.length ? `<h3 class="mt">Low stock</h3><p>${s.low_stock.map(esc).join('<br>')}</p>` : ''}</div>
  </div>`;
  $$('[data-days]', view).forEach((b) => b.addEventListener('click', () => go('dashboard/' + b.dataset.days)));
};

/* ---------------- orders ---------------- */
const orderFilters = { status: '', q: '', from: '', to: '', supplier: '', offset: 0, drafts: false };
routes.orders = async (preset) => {
  if (preset === 'new') return newOrder();
  if (preset === 'supplier-failed') { orderFilters.status = ''; orderFilters.supplier = 'aliexpress'; orderFilters.q = ''; }
  else if (preset) { orderFilters.status = preset; orderFilters.drafts = preset.includes('draft'); }
  const statuses = ['', ...ME.statuses];
  view.innerHTML = `
  <div class="row between"><h1>Orders</h1><div class="row">
    <a class="btn" id="csv" href="#">Export CSV</a><a class="btn primary" href="#orders/new">New order</a></div></div>
  <div class="chips">${statuses.map((s) => `<button class="chip ${orderFilters.status === s ? 'on' : ''}" data-status="${esc(s)}">${s ? esc(s.replace('_', ' ')) : 'all'}</button>`).join('')}
    <button class="chip ${orderFilters.status === 'paid,processing' ? 'on' : ''}" data-status="paid,processing">to ship</button></div>
  <form class="filters" id="f">
    <label>Search <input name="q" value="${esc(orderFilters.q)}" placeholder="reference, email, name, SKU, tracking…" size="34"></label>
    <label>From <input type="date" name="from" value="${esc(orderFilters.from)}"></label>
    <label>To <input type="date" name="to" value="${esc(orderFilters.to)}"></label>
    <label>Supplier <select name="supplier"><option value="">any</option><option value="none" ${orderFilters.supplier === 'none' ? 'selected' : ''}>not ordered</option>${ME.suppliers.map((s) => `<option ${orderFilters.supplier === s ? 'selected' : ''}>${esc(s)}</option>`).join('')}</select></label>
    <label class="check"><input type="checkbox" name="drafts" ${orderFilters.drafts ? 'checked' : ''}> drafts</label>
    <button class="btn">Filter</button>
  </form>
  <div class="row" id="bulk" hidden><span id="nsel"></span>
    <select id="bulk-status">${ME.statuses.map((s) => `<option>${esc(s)}</option>`).join('')}</select>
    <label class="check"><input type="checkbox" id="bulk-notify"> email customers</label>
    <button class="btn small" id="bulk-apply">Set status</button><button class="btn small danger" id="bulk-delete">Delete unpaid</button></div>
  <div class="table-wrap" id="list"></div><div class="row" id="pager"></div>`;
  $$('[data-status]', view).forEach((b) => b.addEventListener('click', () => { orderFilters.status = b.dataset.status; orderFilters.offset = 0; go('orders'); routes.orders(); }));
  $('#f').addEventListener('submit', (e) => {
    e.preventDefault(); const f = new FormData(e.target);
    Object.assign(orderFilters, { q: f.get('q'), from: f.get('from'), to: f.get('to'), supplier: f.get('supplier'), drafts: !!f.get('drafts'), offset: 0 });
    loadOrders();
  });
  const qs = () => new URLSearchParams({ status: orderFilters.status, q: orderFilters.q, from: orderFilters.from, to: orderFilters.to, supplier: orderFilters.supplier, drafts: orderFilters.drafts ? '1' : '', offset: orderFilters.offset, limit: 50 });
  $('#csv').addEventListener('click', (e) => { e.preventDefault(); location.href = API + '/orders.csv?' + qs(); });
  const selected = () => $$('input[data-ref]:checked', view).map((i) => i.dataset.ref);
  const bulkUI = () => { const n = selected().length; $('#bulk').hidden = !n; $('#nsel').textContent = n + ' selected'; };
  $('#bulk-apply').addEventListener('click', run(async () => {
    const res = await api('/orders/bulk', { body: { refs: selected(), status: $('#bulk-status').value, notify: $('#bulk-notify').checked } });
    const bad = Object.entries(res).filter(([, v]) => v !== 'ok');
    toast(bad.length ? bad.map(([k, v]) => k + ': ' + v).join('; ') : 'Updated', !!bad.length); loadOrders();
  }));
  $('#bulk-delete').addEventListener('click', run(async () => {
    if (!(await confirmBox(`Delete ${selected().length} unpaid orders?`, 'Delete'))) return;
    const res = await api('/orders/bulk', { body: { refs: selected(), delete: true } });
    const bad = Object.entries(res).filter(([, v]) => v !== 'ok');
    toast(bad.length ? bad.length + ' could not be deleted (paid)' : 'Deleted', !!bad.length); loadOrders();
  }));
  async function loadOrders() {
    const { orders, total } = await api('/orders?' + qs());
    $('#list').innerHTML = orders.length ? `<table><thead><tr><th><input type="checkbox" id="all" aria-label="Select all"></th><th>Order</th><th>Date</th><th>Customer</th><th>Items</th><th>Status</th><th>Supplier</th><th class="n">Total</th></tr></thead><tbody>
      ${orders.map((o) => `<tr class="click" data-open="${esc(o.reference)}"><td><input type="checkbox" data-ref="${esc(o.reference)}"></td>
        <td><b>${esc(o.reference)}</b>${o.source && o.source !== 'web' ? ` <small>${esc(o.source)}</small>` : ''}</td><td>${esc(date(o.created))}</td>
        <td>${esc(o.shipping?.first_name)} ${esc(o.shipping?.last_name)}<br><small>${esc(o.email)} · ${esc(o.shipping?.country)}</small></td>
        <td>${(o.lines || []).map((l) => `${l.quantity}× ${esc(l.name)}${l.options ? ` <small>${esc(l.options)}</small>` : ''}`).join('<br>')}</td>
        <td>${badge(o.status)}${(o.shipments || []).length ? '<br><small>📦 ' + esc(o.shipments[o.shipments.length - 1].tracking_number) + '</small>' : ''}</td>
        <td>${(o.supplier_orders || []).map((s) => badge(s.status) + ' <small>' + esc(s.supplier) + '</small>').join('<br>')}</td>
        <td class="n">${esc(money(o.total_cents, o.currency))}${o.refunded_cents ? `<br><small>−${esc(money(o.refunded_cents, o.currency))}</small>` : ''}</td></tr>`).join('')}
      </tbody></table>` : '<p class="empty">No orders.</p>';
    $('#pager').innerHTML = total > 50 ? `<small>${orderFilters.offset + 1}–${Math.min(total, orderFilters.offset + 50)} of ${total}</small>
      <button class="btn small" id="prev" ${orderFilters.offset ? '' : 'disabled'}>‹</button><button class="btn small" id="next" ${orderFilters.offset + 50 < total ? '' : 'disabled'}>›</button>` : `<small>${total} orders</small>`;
    $('#prev')?.addEventListener('click', () => { orderFilters.offset -= 50; loadOrders(); });
    $('#next')?.addEventListener('click', () => { orderFilters.offset += 50; loadOrders(); });
    $$('tr[data-open]', view).forEach((tr) => tr.addEventListener('click', (e) => { if (e.target.type !== 'checkbox') go('order/' + tr.dataset.open); }));
    $$('input[data-ref]', view).forEach((i) => i.addEventListener('change', bulkUI));
    $('#all')?.addEventListener('change', (e) => { $$('input[data-ref]', view).forEach((i) => { i.checked = e.target.checked; }); bulkUI(); });
    bulkUI();
  }
  await loadOrders();
};

/* ---------------- order detail ---------------- */
const addrText = (a) => a ? [[a.first_name, a.last_name].filter(Boolean).join(' '), a.company, a.line1, a.line2, [a.postal_code, a.city].filter(Boolean).join(' '), a.region, a.country, a.phone].filter(Boolean).join('\n') : '';
const addrFields = (a = {}, p = '') => `<div class="form cols">
  ${[['first_name', 'First name'], ['last_name', 'Last name'], ['company', 'Company'], ['line1', 'Address'], ['line2', 'Address 2'], ['postal_code', 'Postal code'], ['city', 'City'], ['region', 'Region / province'], ['country', 'Country (ISO, e.g. BE)'], ['phone', 'Phone']]
    .map(([k, l]) => `<label>${l} <input name="${p}${k}" value="${esc(a[k])}"></label>`).join('')}</div>`;
const readAddr = (f, p = '') => Object.fromEntries(['first_name', 'last_name', 'company', 'line1', 'line2', 'postal_code', 'city', 'region', 'country', 'phone'].map((k) => [k, (f.get(p + k) || '').trim()]));

routes.order = async (ref) => {
  const o = await api('/orders/' + encodeURIComponent(ref));
  const cur = o.currency;
  const paid = ['paid', 'processing', 'on_hold', 'shipped', 'delivered', 'partially_refunded'].includes(o.status);
  const left = o.total_cents - (o.refunded_cents || 0);
  view.innerHTML = `
  <p><a href="#orders">← Orders</a></p>
  <div class="row between"><h1>${esc(o.reference)} ${badge(o.status)}</h1>
    <div class="row">
      <button class="btn" data-act="status">Change status</button>
      ${!paid && o.status !== 'refunded' ? '<button class="btn" data-act="paid">Mark paid</button>' : ''}
      ${paid ? '<button class="btn" data-act="ship">Add tracking</button>' : ''}
      ${paid && left > 0 ? '<button class="btn" data-act="refund">Refund</button>' : ''}
      ${paid || o.status === 'refunded' ? '<a class="btn" target="_blank" href="' + API + '/orders/' + encodeURIComponent(o.reference) + '/invoice">Invoice</a>' : ''}
      <button class="btn" data-act="email">Email…</button>
      ${o.status !== 'canceled' && o.status !== 'refunded' ? '<button class="btn danger" data-act="cancel">Cancel</button>' : ''}
      ${!paid && o.status !== 'refunded' && !o.invoice_number ? '<button class="btn danger" data-act="delete">Delete</button>' : ''}
    </div></div>
  <p class="muted">${esc(date(o.created))} · ${esc(o.lang)} · ${esc(o.source || 'web')}${o.external_id ? ' · ext. ' + esc(o.external_id) : ''}${o.invoice_number ? ' · invoice ' + esc(o.invoice_number) : ''}${o.tracking_url ? ` · <a href="${esc(o.tracking_url)}" target="_blank" rel="noopener">customer page ↗</a>` : ''}</p>
  <div class="grid g2">
    <div class="stack">
      <div class="card"><div class="row between"><h2>Items</h2><button class="btn small" data-act="lines">Edit</button></div>
        <table><tbody>${o.lines.map((l) => `<tr><td>${l.image ? `<img class="thumb" src="${esc(l.image)}" alt="">` : ''}</td><td>${l.url ? `<a href="${esc(l.url)}" target="_blank" rel="noopener">${esc(l.name)}</a>` : esc(l.name)}${l.options ? `<br><small>${esc(l.options)}</small>` : ''}<br><small>${esc(l.sku)}</small></td><td class="n">${l.quantity} × ${esc(money(l.unit_cents, cur))}</td><td class="n">${esc(money(l.unit_cents * l.quantity, cur))}</td></tr>`).join('')}</tbody></table>
        <table class="totals"><tbody>
          <tr><td>Subtotal</td><td class="n">${esc(money(o.subtotal_cents, cur))}</td></tr>
          <tr><td>Delivery <small>${esc(o.method_name)}</small></td><td class="n">${esc(money(o.shipping_cents, cur))}</td></tr>
          ${o.discount_cents ? `<tr><td>Discount <small>${esc(o.discount_code)}</small></td><td class="n">−${esc(money(o.discount_cents, cur))}</td></tr>` : ''}
          <tr class="total"><td>Total</td><td class="n">${esc(money(o.total_cents, cur))}</td></tr>
          ${o.refunded_cents ? `<tr><td>Refunded</td><td class="n">−${esc(money(o.refunded_cents, cur))}</td></tr>` : ''}
        </tbody></table>
        <dl class="kv"><dt>Payment</dt><dd>${esc(o.provider || '—')} <small>${esc(o.payment_id)}</small>${o.paid_at && !o.paid_at.startsWith('0001') ? ' · ' + esc(date(o.paid_at)) : ''}</dd>
        ${o.notes ? `<dt>Customer note</dt><dd>${esc(o.notes)}</dd>` : ''}</dl>
      </div>
      <div class="card"><div class="row between"><h2>Supplier</h2><div class="row">
          ${paid ? '<button class="btn small" data-act="fulfil">Order at supplier</button>' : ''}
          ${(o.supplier_orders || []).some((s) => s.status === 'failed') ? '<button class="btn small" data-act="retry">Retry failed</button>' : ''}
          ${(o.supplier_orders || []).length ? '<button class="btn small" data-act="sync">Refresh status</button>' : ''}</div></div>
        ${(o.supplier_orders || []).length ? `<table><tbody>${o.supplier_orders.map((s) => `<tr><td>${badge(s.status)}</td><td><b>${esc(s.supplier)}</b> ${esc((s.order_ids || []).join(', '))}<br><small>${esc((s.skus || []).join(', '))}</small>${s.error ? `<br><span class="error">${esc(s.error)}</span>` : ''}${s.tracking_number ? `<br>📦 ${esc(s.carrier)} ${esc(s.tracking_number)}` : ''}</td><td class="n">${s.cost_cents ? esc(money(s.cost_cents, s.currency || cur)) : ''}<br><small>${esc(date(s.updated))}</small></td></tr>`).join('')}</tbody></table>` : '<p class="muted">Not ordered at a supplier. Lines with a supplier mapping are ordered automatically once paid.</p>'}
      </div>
      <div class="card"><h2>Shipments</h2>${(o.shipments || []).length ? `<table><tbody>${o.shipments.map((s) => `<tr><td>${esc(s.carrier)} ${s.tracking_url ? `<a href="${esc(s.tracking_url)}" target="_blank" rel="noopener">${esc(s.tracking_number)}</a>` : esc(s.tracking_number)}${(s.skus || []).length ? `<br><small>${esc(s.skus.join(', '))}</small>` : ''}</td><td class="n"><small>${esc(date(s.created))}${s.supplier ? ' · ' + esc(s.supplier) : ''}</small></td></tr>`).join('')}</tbody></table>` : '<p class="muted">No shipment yet.</p>'}</div>
      ${(o.refunds || []).length ? `<div class="card"><h2>Refunds</h2><table><tbody>${o.refunds.map((r) => `<tr><td>${esc(date(r.time))}<br><small>${esc(r.reason)} ${r.manual ? '(manual)' : esc(r.provider + ' ' + (r.id || ''))}${r.restocked ? ' · restocked' : ''}</small></td><td class="n">${esc(money(r.amount_cents, cur))}</td></tr>`).join('')}</tbody></table></div>` : ''}
    </div>
    <div class="stack">
      <div class="card"><div class="row between"><h2>Customer</h2><button class="btn small" data-act="addr">Edit</button></div>
        <p><a href="mailto:${esc(o.email)}">${esc(o.email)}</a> · <a href="#customer/${encodeURIComponent(o.email)}">all orders</a></p>
        <div class="grid g2"><div><h3>Delivery</h3><p class="addr">${esc(addrText(o.shipping))}</p></div>
        <div><h3>Billing</h3><p class="addr">${o.billing ? esc(addrText(o.billing)) : '<span class="muted">same as delivery</span>'}</p></div></div>
        ${(o.tags || []).length ? `<p>${o.tags.map((t) => `<span class="badge">${esc(t)}</span>`).join(' ')}</p>` : ''}
      </div>
      <div class="card"><h2>Internal notes</h2>
        <ul class="timeline">${(o.admin_notes || []).map((n) => `<li><time>${esc(date(n.time))} · ${esc(n.author)}</time>${esc(n.text)}</li>`).join('') || '<li class="muted">No notes.</li>'}</ul>
        <form id="note" class="row"><input name="text" placeholder="Add a note (never shown to the customer)" class="spacer" required><button class="btn small">Add</button></form></div>
      <div class="card"><h2>History</h2><ul class="timeline">${(o.history || []).slice().reverse().map((h) => `<li><time>${esc(date(h.time))}</time>${badge(h.status)} ${esc(h.note)}</li>`).join('')}</ul></div>
      ${(o.withdrawals || []).length ? `<div class="card"><h2>Withdrawal statements</h2>${o.withdrawals.map((w) => `<p>${esc(date(w.time))} — ${esc(w.name)} &lt;${esc(w.email)}&gt;<br><small>${esc(w.note)}</small></p>`).join('')}</div>` : ''}
    </div>
  </div>`;
  const reload = () => routes.order(ref);
  const post = async (path, body, msg) => { await api('/orders/' + encodeURIComponent(ref) + path, { body }); toast(msg || 'Saved'); reload(); };
  $('#note').addEventListener('submit', run(async (e) => { e.preventDefault(); await post('/notes', { text: new FormData(e.target).get('text') }, 'Note added'); }));
  const acts = {
    status: async () => {
      const f = await dialog('Change status', `<label>Status <select name="status">${ME.statuses.map((s) => `<option ${s === o.status ? 'selected' : ''}>${esc(s)}</option>`).join('')}</select></label>
        <label>Note <input name="note"></label><label class="check"><input type="checkbox" name="notify" checked> Email the customer (shipped, delivered, canceled, on hold, processing)</label>`);
      if (f) await post('/status', { status: f.get('status'), note: f.get('note'), notify: !!f.get('notify') });
    },
    paid: async () => {
      const f = await dialog('Mark as paid', '<p>Records a payment received outside the site (bank transfer, cash…). Stock, invoice, emails and supplier orders follow.</p><label>Note <input name="note" placeholder="e.g. bank transfer 12/03"></label>', 'Mark paid');
      if (f) await post('/paid', { note: f.get('note') });
    },
    ship: async () => {
      const f = await dialog('Add tracking', `<div class="form cols"><label>Carrier <input name="carrier" list="carriers" placeholder="bpost, DHL, PostNL…"></label><label>Tracking number <input name="tracking_number" required></label></div>
        <datalist id="carriers">${['bpost', 'DHL', 'PostNL', 'Colissimo', 'La Poste', 'UPS', 'GLS', 'DPD', 'FedEx', 'Mondial Relay', 'Cainiao'].map((c) => `<option>${c}</option>`).join('')}</datalist>
        <label>Tracking link <small>(optional, guessed from the carrier)</small><input name="tracking_url" type="url"></label>
        <label>Only these SKUs <small>(partial shipment; empty = the whole order)</small><input name="skus" placeholder="${esc(o.lines.map((l) => l.sku).join(', '))}"></label>
        <label class="check"><input type="checkbox" name="notify" checked> Email the customer</label>`, 'Add');
      if (f) await post('/shipments', { carrier: f.get('carrier'), tracking_number: f.get('tracking_number'), tracking_url: f.get('tracking_url'), skus: (f.get('skus') || '').split(',').map((s) => s.trim()).filter(Boolean), notify: !!f.get('notify') }, 'Shipment added');
    },
    refund: async () => {
      const auto = ['stripe', 'paypal'].includes(o.provider);
      const f = await dialog('Refund', `<label>Amount (${esc(cur)}) <input name="amount" inputmode="decimal" value="${(left / 100).toFixed(2)}" required></label>
        <label>Reason <input name="reason"></label>
        <label class="check"><input type="checkbox" name="manual" ${auto ? '' : 'checked disabled'}> Record only (I sent the money back myself)</label>
        ${auto ? `<p class="muted">Otherwise the amount is refunded through ${esc(o.provider)} right away.</p>` : ''}
        <label class="check"><input type="checkbox" name="restock"> Put the items back in stock</label>
        <label class="check"><input type="checkbox" name="notify" checked> Email the customer</label>`, 'Refund', true);
      if (f) await post('/refund', { amount_cents: toCents(f.get('amount')), reason: f.get('reason'), manual: !auto || !!f.get('manual'), restock: !!f.get('restock'), notify: !!f.get('notify') }, 'Refunded');
    },
    cancel: async () => {
      const f = await dialog('Cancel this order?', `<label>Reason <input name="note"></label><label class="check"><input type="checkbox" name="notify" checked> Email the customer</label>${paid ? '<p class="notice">Canceling does not refund: use Refund for the money.</p>' : ''}`, 'Cancel order', true);
      if (f) await post('/cancel', { note: f.get('note'), notify: !!f.get('notify') }, 'Canceled');
    },
    delete: async () => {
      if (!(await confirmBox('Delete ' + ref + ' for good?', 'Delete'))) return;
      await api('/orders/' + encodeURIComponent(ref), { method: 'DELETE' }); toast('Deleted'); go('orders');
    },
    email: async () => {
      const f = await dialog('Send an email to the customer', `<label>Email <select name="kind"><option value="confirmation">Order confirmation (+ invoice link)</option><option value="shipped">Shipped (with tracking)</option><option value="delivered">Delivered</option><option value="canceled">Canceled</option></select></label>`, 'Send');
      if (f) await post('/resend', { kind: f.get('kind') }, 'Email sent');
    },
    addr: async () => {
      const f = await dialog('Customer', `<label>Email <input name="email" type="email" value="${esc(o.email)}" required></label><h3>Delivery address</h3>${addrFields(o.shipping)}
        <h3>Billing address <small>(empty = same)</small></h3>${addrFields(o.billing || {}, 'b_')}<label>Tags <small>(comma separated)</small><input name="tags" value="${esc((o.tags || []).join(', '))}"></label>`);
      if (f) await post('', { email: f.get('email'), shipping: readAddr(f), billing: readAddr(f, 'b_'), tags: (f.get('tags') || '').split(',').map((s) => s.trim()).filter(Boolean) });
    },
    lines: async () => {
      const f = await dialog('Edit items and prices', `<p class="muted">Changes the totals. Already charged amounts are not changed: refund or ask for the difference.</p>
        <table><thead><tr><th>SKU / name</th><th>Qty</th><th>Unit (${esc(cur)})</th></tr></thead><tbody>${o.lines.map((l, i) => `<tr><td><small>${esc(l.sku)}</small><br>${esc(l.name)}</td><td><input name="q${i}" type="number" min="0" value="${l.quantity}" size="3"></td><td><input name="p${i}" inputmode="decimal" value="${(l.unit_cents / 100).toFixed(2)}" size="7"></td></tr>`).join('')}</tbody></table>
        <div class="form cols"><label>Delivery (${esc(cur)}) <input name="ship" inputmode="decimal" value="${(o.shipping_cents / 100).toFixed(2)}"></label><label>Discount (${esc(cur)}) <input name="disc" inputmode="decimal" value="${((o.discount_cents || 0) / 100).toFixed(2)}"></label></div>`);
      if (!f) return;
      const lines = o.lines.map((l, i) => ({ ...l, quantity: parseInt(f.get('q' + i), 10) || 0, unit_cents: toCents(f.get('p' + i)) })).filter((l) => l.quantity > 0);
      await post('', { lines, shipping_cents: toCents(f.get('ship')), discount_cents: toCents(f.get('disc')) });
    },
    fulfil: async () => { await post('/fulfil', { retry: false }, 'Sent to the supplier'); },
    retry: async () => { await post('/fulfil', { retry: true }, 'Sent to the supplier'); },
    sync: async () => { await post('/sync', {}, 'Status refreshed'); },
  };
  $$('[data-act]', view).forEach((b) => b.addEventListener('click', run(async () => {
    try { await acts[b.dataset.act](); } catch (e) { if (e.data?.order) reload(); throw e; }
  })));
};

/* ---------------- new order ---------------- */
async function newOrder() {
  const products = await api('/products');
  const opts = products.filter((p) => !p.disabled).map((p) => `<option value="${esc(p.sku)}">${esc(p.name)}${p.options ? ' — ' + esc(p.options) : ''} (${esc(money(p.price_cents))})${p.stock != null ? ' · stock ' + p.stock : ''}</option>`).join('');
  view.innerHTML = `<p><a href="#orders">← Orders</a></p><h1>New order</h1>
  <form id="no" class="stack">
    <div class="card"><h2>Items</h2><div id="items"></div><button type="button" class="btn small" id="add">+ Add item</button></div>
    <div class="card"><h2>Customer</h2><div class="form cols"><label>Email <input name="email" type="email" required></label>
      <label>Language <select name="lang">${ME.languages.map((l) => `<option>${esc(l)}</option>`).join('')}</select></label></div>
      <h3 class="mt">Delivery address</h3>${addrFields({ country: 'BE' })}</div>
    <div class="card"><h2>Delivery & payment</h2><div class="form cols">
      <label>Delivery method id <small>(empty = first available)</small><input name="method"></label>
      <label>Delivery price override (${esc(ME.currency)}) <input name="ship" inputmode="decimal" placeholder="from the shop settings"></label>
      <label>Discount code <input name="coupon"></label>
      <label>Payment <select name="status"><option value="pending">Not paid yet: the customer pays online</option><option value="paid">Already paid (bank transfer, cash, marketplace…)</option></select></label>
      <label>Payment reference <input name="payment"></label></div>
      <label>Note <textarea name="notes"></textarea></label>
      <label class="check"><input type="checkbox" name="emails" checked> Email the customer (confirmation, shipping…)</label></div>
    <p><button class="btn primary">Create order</button></p>
  </form>`;
  const add = () => {
    const div = document.createElement('div'); div.className = 'row';
    div.innerHTML = `<select name="sku" class="spacer"><option value="">— choose —</option>${opts}<option value="__custom">Custom line…</option></select>
      <input name="qty" type="number" min="1" value="1" size="3" aria-label="Quantity"><input name="custom_name" placeholder="name" hidden><input name="price" inputmode="decimal" placeholder="price override" size="9">
      <button type="button" class="btn small danger" aria-label="Remove">×</button>`;
    $('select', div).addEventListener('change', (e) => { $('[name=custom_name]', div).hidden = e.target.value !== '__custom'; });
    $('button', div).addEventListener('click', () => div.remove());
    $('#items').append(div);
  };
  add(); $('#add').addEventListener('click', add);
  $('#no').addEventListener('submit', run(async (e) => {
    e.preventDefault(); const f = new FormData(e.target);
    const items = $$('#items .row').map((r) => {
      const sku = $('[name=sku]', r).value; const price = $('[name=price]', r).value;
      const it = { sku: sku === '__custom' ? 'custom-' + Date.now() : sku, quantity: parseInt($('[name=qty]', r).value, 10) || 1 };
      if (price) it.unit_cents = toCents(price);
      if (sku === '__custom') it.name = $('[name=custom_name]', r).value;
      return it;
    }).filter((it) => it.sku);
    const body = { email: f.get('email'), lang: f.get('lang'), items, shipping: readAddr(f), method: f.get('method'), coupon: f.get('coupon'),
      status: f.get('status'), payment: f.get('payment'), notes: f.get('notes'), send_emails: !!f.get('emails') };
    if (f.get('ship')) body.shipping_cents = toCents(f.get('ship'));
    const o = await api('/orders', { body });
    toast('Order ' + o.reference + ' created'); go('order/' + o.reference);
  }));
}

/* ---------------- customers ---------------- */
routes.customers = async (q = '') => {
  const list = await api('/customers?q=' + encodeURIComponent(q));
  view.innerHTML = `<h1>Customers</h1><form class="filters" id="f"><label>Search <input name="q" value="${esc(q)}" placeholder="email, name, country"></label><button class="btn">Search</button></form>
  <div class="table-wrap">${list.length ? `<table><thead><tr><th>Customer</th><th>Country</th><th class="n">Orders</th><th class="n">Spent</th><th>First order</th><th>Last order</th></tr></thead><tbody>
  ${list.map((c) => `<tr class="click" data-email="${esc(c.email)}"><td><b>${esc(c.name)}</b><br><small>${esc(c.email)}${c.phone ? ' · ' + esc(c.phone) : ''}</small></td><td>${esc(c.country)}</td><td class="n">${c.orders}</td><td class="n">${esc(money(c.spent_cents))}</td><td>${esc(day(c.first_order))}</td><td>${esc(day(c.last_order))}</td></tr>`).join('')}
  </tbody></table>` : '<p class="empty">No customers yet.</p>'}</div>`;
  $('#f').addEventListener('submit', (e) => { e.preventDefault(); go('customers/' + encodeURIComponent(new FormData(e.target).get('q'))); });
  $$('tr[data-email]', view).forEach((tr) => tr.addEventListener('click', () => go('customer/' + encodeURIComponent(tr.dataset.email))));
};
routes.customer = async (email) => {
  const { orders } = await api('/orders?drafts=1&limit=500&email=' + encodeURIComponent(email));
  const spent = orders.filter((o) => !['draft', 'pending', 'failed', 'canceled'].includes(o.status)).reduce((s, o) => s + o.total_cents - (o.refunded_cents || 0), 0);
  const last = orders[0];
  view.innerHTML = `<p><a href="#customers">← Customers</a></p><h1>${esc(last ? addrText({ first_name: last.shipping.first_name, last_name: last.shipping.last_name }) : email)}</h1>
  <div class="kpis"><div class="kpi"><small>Email</small><b><a href="mailto:${esc(email)}">${esc(email)}</a></b></div><div class="kpi"><small>Orders</small><b>${orders.length}</b></div><div class="kpi"><small>Spent</small><b>${esc(money(spent))}</b></div></div>
  ${last ? `<div class="card"><h3>Last address</h3><p class="addr">${esc(addrText(last.shipping))}</p></div>` : ''}
  <div class="table-wrap mt"><table><tbody>${orders.map((o) => `<tr class="click" data-open="${esc(o.reference)}"><td><b>${esc(o.reference)}</b></td><td>${esc(date(o.created))}</td><td>${badge(o.status)}</td><td class="n">${esc(money(o.total_cents, o.currency))}</td></tr>`).join('')}</tbody></table></div>`;
  $$('tr[data-open]', view).forEach((tr) => tr.addEventListener('click', () => go('order/' + tr.dataset.open)));
};

/* ---------------- products & stock ---------------- */
routes.products = async () => {
  const list = await api('/products');
  view.innerHTML = `<div class="row between"><h1>Products & stock</h1><div class="row"><button class="btn" id="reload">Reload catalog</button><a class="btn" href="#stock-history">Stock history</a></div></div>
  <p class="muted">Prices and names come from the site (Hugo). Stock is counted here: set a quantity to track a product or a variant; leave it empty for unlimited. The supplier column says where paid orders are passed on.</p>
  <form class="filters" id="f"><label>Filter <input name="q" placeholder="name or SKU"></label><label class="check"><input type="checkbox" name="low"> low or out of stock</label><label class="check"><input type="checkbox" name="nomap"> no supplier</label></form>
  <div class="table-wrap"><table><thead><tr><th></th><th>Product</th><th class="n">Price</th><th class="n">Stock</th><th class="n">Sold 30 d</th><th>Supplier</th><th></th></tr></thead><tbody id="rows"></tbody></table></div>`;
  const render = () => {
    const f = new FormData($('#f')); const q = (f.get('q') || '').toLowerCase();
    $('#rows').innerHTML = list.filter((p) => (!q || (p.name + ' ' + p.sku + ' ' + p.options).toLowerCase().includes(q)) && (!f.get('low') || (p.stock != null && p.stock <= 2)) && (!f.get('nomap') || !p.mapping))
      .map((p, i) => `<tr><td>${p.image ? `<img class="thumb" src="${esc(p.image)}" alt="">` : ''}</td><td><b>${esc(p.name)}</b>${p.options ? ` <span>${esc(p.options)}</span>` : ''}<br><small>${esc(p.sku)}</small>${p.disabled ? ' <span class="badge bad">unavailable</span>' : ''}</td>
      <td class="n">${esc(money(p.price_cents))}</td><td class="n">${p.stock == null ? '<span class="muted">∞</span>' : `<b class="${p.stock <= 0 ? 'error' : ''}">${p.stock}</b><br><small>${esc(p.stock_key)}</small>`}</td><td class="n">${p.sold_30d || ''}</td>
      <td>${p.mapping ? `<span class="badge ok">${esc(p.mapping.supplier)}</span><br><small>${esc(p.mapping.product_id)}${p.mapping.sku_attr ? ' · ' + esc(p.mapping.sku_attr) : ''}</small>` : '<span class="muted">you ship</span>'}</td>
      <td class="n"><button class="btn small" data-stock="${i}">Stock</button> <button class="btn small" data-map="${i}">Supplier</button></td></tr>`).join('') || '<tr><td colspan="7" class="empty">No products.</td></tr>';
    const shown = list.filter((p) => (!q || (p.name + ' ' + p.sku + ' ' + p.options).toLowerCase().includes(q)) && (!f.get('low') || (p.stock != null && p.stock <= 2)) && (!f.get('nomap') || !p.mapping));
    $$('[data-stock]', view).forEach((b) => b.addEventListener('click', run(() => editStock(shown[b.dataset.stock]))));
    $$('[data-map]', view).forEach((b) => b.addEventListener('click', run(() => editMapping(shown[b.dataset.map]))));
  };
  $('#f').addEventListener('input', render); render();
  $('#reload').addEventListener('click', run(async () => { const r = await api('/catalog/reload', { body: {} }); toast(r.products + ' products loaded'); routes.products(); }));
};
async function editStock(p) {
  const key = p.stock_key || p.sku;
  const f = await dialog('Stock: ' + p.name + (p.options ? ' — ' + p.options : ''), `
    <label>Count stock for <select name="key"><option value="${esc(p.sku)}" ${key === p.sku ? 'selected' : ''}>this variant (${esc(p.sku)})</option>${p.sku !== p.product ? `<option value="${esc(p.product)}" ${key === p.product ? 'selected' : ''}>the whole product (${esc(p.product)})</option>` : ''}</select></label>
    <div class="form cols"><label>Quantity <input name="qty" type="number" value="${p.stock ?? ''}" placeholder="unlimited"></label><label>Alert at <input name="low" type="number" min="0" placeholder="2"></label></div>
    <label class="check"><input type="checkbox" name="untrack"> Stop counting (unlimited)</label>`);
  if (!f) return;
  const body = f.get('untrack') || f.get('qty') === '' ? { untrack: true } : { quantity: parseInt(f.get('qty'), 10), low_at: parseInt(f.get('low') || '0', 10) };
  await api('/stock/' + encodeURIComponent(f.get('key')), { body }); toast('Stock saved'); routes.products();
}
async function editMapping(p) {
  const m = p.mapping || {};
  const f = await dialog('Supplier: ' + p.name + (p.options ? ' — ' + p.options : ''), `
    <p class="muted">When an order with this item is paid, it is ordered at the supplier and shipped to the customer. Leave the product id empty to ship it yourself.</p>
    <label>Applies to <select name="sku"><option value="${esc(p.sku)}">this variant (${esc(p.sku)})</option>${p.sku !== p.product ? `<option value="${esc(p.product)}" ${m.sku === p.product ? 'selected' : ''}>every variant (${esc(p.product)})</option>` : ''}</select></label>
    <div class="form cols"><label>Supplier <select name="supplier">${['aliexpress', ...ME.suppliers.filter((s) => s !== 'aliexpress')].map((s) => `<option ${m.supplier === s ? 'selected' : ''}>${esc(s)}</option>`).join('')}</select></label>
    <label>Product id or URL <input name="product_id" value="${esc(m.product_id)}"></label></div>
    <div class="row"><button type="button" class="btn small" id="lookup">Look up SKUs on AliExpress</button><span id="lk" class="muted"></span></div><div id="skus"></div>
    <div class="form cols"><label>SKU attributes (sku_attr) <input name="sku_attr" value="${esc(m.sku_attr)}" placeholder="14:193#Black;5:100014064"></label>
    <label>Shipping service <input name="shipping" value="${esc(m.shipping)}" placeholder="CAINIAO_STANDARD"></label>
    <label>Units per item <input name="multiply" type="number" min="1" value="${m.multiply || 1}"></label>
    <label>Purchase price <input name="cost" inputmode="decimal" value="${m.cost_cents ? (m.cost_cents / 100).toFixed(2) : ''}"></label>
    <label>Currency <input name="currency" value="${esc(m.currency || 'USD')}" size="4"></label></div>
    <label>Note <input name="note" value="${esc(m.note)}"></label>
    ${p.mapping ? '<label class="check"><input type="checkbox" name="remove"> Remove this mapping</label>' : ''}`);
  if (!f) return;
  if (f.get('remove') || !f.get('product_id')) {
    if (p.mapping) { await api('/suppliers/mappings/' + encodeURIComponent(m.sku), { method: 'DELETE' }); toast('Mapping removed'); }
    return routes.products();
  }
  const pid = String(f.get('product_id')).replace(/^.*\/item\/(\d+).*$/, '$1');
  await api('/suppliers/mappings', { body: { sku: f.get('sku'), supplier: f.get('supplier'), product_id: pid, sku_attr: f.get('sku_attr'), shipping: f.get('shipping'),
    multiply: parseInt(f.get('multiply'), 10) || 1, cost_cents: f.get('cost') ? toCents(f.get('cost')) : 0, currency: f.get('currency'), note: f.get('note') } });
  toast('Supplier saved'); routes.products();
}
document.addEventListener('click', run(async (e) => {
  if (e.target.id !== 'lookup') return;
  const form = e.target.closest('form'); const id = form.elements.product_id.value;
  $('#lk').textContent = 'Loading…';
  try {
    const prod = await api('/suppliers/aliexpress/product?id=' + encodeURIComponent(id));
    $('#lk').textContent = prod.title || '';
    $('#skus').innerHTML = `<div class="sku-pick">${(prod.skus || []).map((s) => `<label><input type="radio" name="pick" value="${esc(s.sku_attr)}" data-cost="${s.price_cents}" data-cur="${esc(s.currency)}"> ${esc(Object.entries(s.properties || {}).map(([k, v]) => k + ': ' + v).join(', ') || s.sku_attr)} — ${esc(money(s.price_cents, s.currency || 'USD'))} · stock ${s.stock}</label>`).join('')}</div>`;
    $$('#skus input', form).forEach((r) => r.addEventListener('change', () => {
      form.elements.sku_attr.value = r.value; form.elements.cost.value = (r.dataset.cost / 100).toFixed(2); if (r.dataset.cur) form.elements.currency.value = r.dataset.cur;
    }));
  } catch (err) { $('#lk').textContent = err.message; }
}));
routes['stock-history'] = async () => {
  const h = await api('/stock/history');
  view.innerHTML = `<p><a href="#products">← Products</a></p><h1>Stock history</h1><div class="table-wrap"><table><thead><tr><th>Date</th><th>SKU</th><th class="n">Change</th><th class="n">After</th><th>Reason</th></tr></thead><tbody>
  ${h.map((m) => `<tr><td>${esc(date(m.time))}</td><td>${esc(m.sku)}</td><td class="n">${m.delta > 0 ? '+' : ''}${m.delta}</td><td class="n">${m.after}</td><td>${esc(m.reason)}</td></tr>`).join('') || '<tr><td colspan="5" class="empty">No movement yet.</td></tr>'}</tbody></table></div>`;
};

/* ---------------- coupons ---------------- */
routes.coupons = async () => {
  const list = await api('/coupons');
  const val = (c) => c.kind === 'percent' ? c.value + ' %' : c.kind === 'fixed' ? money(c.value) : 'free delivery';
  view.innerHTML = `<div class="row between"><h1>Discount codes</h1><button class="btn primary" id="new">New code</button></div>
  <div class="table-wrap">${list.length ? `<table><thead><tr><th>Code</th><th>Discount</th><th>Conditions</th><th>Valid</th><th class="n">Used</th><th></th></tr></thead><tbody>
  ${list.map((c, i) => `<tr><td><b>${esc(c.code)}</b> ${c.active ? '' : '<span class="badge">off</span>'}<br><small>${esc(c.note)}</small></td><td>${esc(val(c))}</td>
    <td><small>${c.min_subtotal_cents ? 'from ' + esc(money(c.min_subtotal_cents)) + '<br>' : ''}${c.once_per_email ? 'once per customer<br>' : ''}${(c.products || []).length ? 'only ' + esc(c.products.join(', ')) : ''}</small></td>
    <td><small>${c.starts_at && !c.starts_at.startsWith('0001') ? esc(day(c.starts_at)) : '…'} → ${c.expires_at && !c.expires_at.startsWith('0001') ? esc(day(c.expires_at)) : '…'}</small></td>
    <td class="n">${c.uses}${c.max_uses ? ' / ' + c.max_uses : ''}</td><td class="n"><button class="btn small" data-edit="${i}">Edit</button> <button class="btn small danger" data-del="${i}">Delete</button></td></tr>`).join('')}</tbody></table>` : '<p class="empty">No discount codes. Customers enter them on the delivery page.</p>'}</div>`;
  const edit = async (c = { active: true, kind: 'percent' }) => {
    const d = (v) => (v && !v.startsWith('0001') ? v.slice(0, 10) : '');
    const f = await dialog(c.code ? 'Edit ' + c.code : 'New discount code', `<div class="form cols"><label>Code <input name="code" value="${esc(c.code)}" required ${c.code ? 'readonly' : ''} placeholder="WELCOME10"></label>
      <label>Type <select name="kind"><option value="percent" ${c.kind === 'percent' ? 'selected' : ''}>Percentage</option><option value="fixed" ${c.kind === 'fixed' ? 'selected' : ''}>Fixed amount</option><option value="free_shipping" ${c.kind === 'free_shipping' ? 'selected' : ''}>Free delivery</option></select></label>
      <label>Value <small>(% or ${esc(ME.currency)})</small><input name="value" inputmode="decimal" value="${c.kind === 'fixed' ? (c.value / 100).toFixed(2) : (c.value || '')}"></label>
      <label>Minimum order (${esc(ME.currency)}) <input name="min" inputmode="decimal" value="${c.min_subtotal_cents ? (c.min_subtotal_cents / 100).toFixed(2) : ''}"></label>
      <label>Starts <input name="starts" type="date" value="${d(c.starts_at)}"></label><label>Ends <input name="ends" type="date" value="${d(c.expires_at)}"></label>
      <label>Max uses <input name="max" type="number" min="0" value="${c.max_uses || ''}"></label></div>
      <label>Only for products <small>(product SKUs, comma separated; empty = all)</small><input name="products" value="${esc((c.products || []).join(', '))}"></label>
      <label>Note <input name="note" value="${esc(c.note)}"></label>
      <label class="check"><input type="checkbox" name="once" ${c.once_per_email ? 'checked' : ''}> Once per customer (email)</label>
      <label class="check"><input type="checkbox" name="active" ${c.active ? 'checked' : ''}> Active</label>`);
    if (!f) return;
    const kind = f.get('kind');
    await api('/coupons', { body: { code: f.get('code'), kind, value: kind === 'fixed' ? toCents(f.get('value')) : parseInt(f.get('value') || '0', 10),
      min_subtotal_cents: f.get('min') ? toCents(f.get('min')) : 0, starts_at: f.get('starts') ? new Date(f.get('starts')).toISOString() : undefined,
      expires_at: f.get('ends') ? new Date(f.get('ends') + 'T23:59:59').toISOString() : undefined, max_uses: parseInt(f.get('max') || '0', 10),
      products: (f.get('products') || '').split(',').map((s) => s.trim()).filter(Boolean), note: f.get('note'), once_per_email: !!f.get('once'), active: !!f.get('active') } });
    toast('Saved'); routes.coupons();
  };
  $('#new').addEventListener('click', run(() => edit()));
  $$('[data-edit]', view).forEach((b) => b.addEventListener('click', run(() => edit(list[b.dataset.edit]))));
  $$('[data-del]', view).forEach((b) => b.addEventListener('click', run(async () => {
    const c = list[b.dataset.del]; if (!(await confirmBox('Delete ' + c.code + '?', 'Delete'))) return;
    await api('/coupons/' + encodeURIComponent(c.code), { method: 'DELETE' }); toast('Deleted'); routes.coupons();
  })));
};

/* ---------------- suppliers ---------------- */
routes.suppliers = async () => {
  const [st, maps] = await Promise.all([api('/settings'), api('/suppliers/mappings')]);
  const ae = st.aliexpress; const tok = ae.token || {};
  const connected = !!tok.access_token;
  view.innerHTML = `<h1>Suppliers</h1>
  <div class="grid g2"><div class="card"><h2>AliExpress</h2>
    ${!ae.configured ? `<p class="notice">Not configured. Create a Dropshipping app at <a href="https://openservice.aliexpress.com" target="_blank" rel="noopener">openservice.aliexpress.com</a>, then set <code>ALIEXPRESS_APP_KEY</code> and <code>ALIEXPRESS_APP_SECRET</code> on the server and restart it.</p>`
      : `<dl class="kv"><dt>Account</dt><dd>${connected ? badge('ok') + ' ' + esc(tok.account || tok.user_id || 'connected') : badge('bad') + ' not connected'}</dd>
        ${connected ? `<dt>Token valid until</dt><dd>${esc(date(tok.expires_at))}</dd><dt>Refresh until</dt><dd>${esc(date(tok.refresh_expires_at))}</dd>` : ''}
        <dt>Automatic ordering</dt><dd>${st.auto_fulfil ? 'on: paid orders are placed right away' : 'off: use “Order at supplier” on each order'}</dd>
        <dt>Status check</dt><dd>every ${esc(st.supplier_sync)}</dd></dl>
        <div class="row mt"><button class="btn primary" id="connect">${connected ? 'Reconnect' : 'Connect AliExpress'}</button>${connected ? '<button class="btn danger" id="disconnect">Disconnect</button>' : ''}<button class="btn" id="sync">Check all orders now</button></div>`}
  </div><div class="card"><h2>How it works</h2><ol>
    <li>Map each product or variant to an AliExpress product and SKU (Products &amp; stock → Supplier).</li>
    <li>When an order is paid, mapped lines are ordered at AliExpress with the customer's address (${st.auto_fulfil ? 'automatically' : 'from the order page'}).</li>
    <li>Pay the AliExpress order (automatically with <code>ALIEXPRESS_AUTO_PAY=1</code>, or in the AliExpress app).</li>
    <li>Tracking numbers are fetched every ${esc(st.supplier_sync)}; the customer gets the shipping email with the tracking link.</li></ol>
    <p class="muted">A phone number is needed by AliExpress: make the phone field required in shop.yaml (<code>checkout.requirePhone: true</code>).</p></div></div>
  <h2 class="mt">Mappings</h2>
  <div class="table-wrap">${maps.length ? `<table><thead><tr><th>Shop SKU</th><th>Supplier</th><th>Product</th><th>SKU attr</th><th>Shipping</th><th class="n">Cost</th></tr></thead><tbody>
  ${maps.map((m) => `<tr><td>${esc(m.sku)}</td><td>${esc(m.supplier)}</td><td><a href="https://www.aliexpress.com/item/${esc(m.product_id)}.html" target="_blank" rel="noopener">${esc(m.product_id)}</a></td><td><small>${esc(m.sku_attr)}</small></td><td>${esc(m.shipping)}</td><td class="n">${m.cost_cents ? esc(money(m.cost_cents, m.currency || 'USD')) : ''}</td></tr>`).join('')}</tbody></table>` : '<p class="empty">No mapping yet: open Products &amp; stock.</p>'}</div>`;
  $('#connect')?.addEventListener('click', run(async () => { const r = await api('/suppliers/aliexpress/connect'); location.href = r.url; }));
  $('#disconnect')?.addEventListener('click', run(async () => { if (await confirmBox('Disconnect AliExpress?', 'Disconnect')) { await api('/suppliers/aliexpress/disconnect', { body: {} }); routes.suppliers(); } }));
  $('#sync')?.addEventListener('click', run(async () => { const r = await api('/suppliers/sync', { body: {} }); toast(r.updated + ' orders updated'); }));
};

/* ---------------- webhooks & API ---------------- */
routes.webhooks = async () => {
  const [eps, log, st] = await Promise.all([api('/webhooks'), api('/webhooks/log'), api('/settings')]);
  view.innerHTML = `<div class="row between"><h1>Webhooks &amp; API</h1><button class="btn primary" id="new">Add endpoint</button></div>
  <div class="card"><h2>Order API</h2>
    <p>Other systems (a marketplace, a POS, an ERP…) create and follow orders with <code>${esc(st.api.base)}</code> and a key from <code>SHOP_API_KEYS</code> (${st.api.keys} configured): <code>Authorization: Bearer &lt;key&gt;</code>.</p>
    <pre>POST /orders            {"email","items":[{"sku","quantity"}],"shipping":{…},"status":"paid"}
GET  /orders?status=paid&amp;q=…   GET /orders/&lt;ref&gt;
POST /orders/&lt;ref&gt;/status     {"status":"shipped","notify":true}
POST /orders/&lt;ref&gt;/shipments  {"carrier":"bpost","tracking_number":"…","notify":true}
POST /orders/&lt;ref&gt;/refund     {"amount_cents":500}     POST /orders/&lt;ref&gt;/cancel
GET  /products    GET /stock    POST /stock/&lt;sku&gt; {"quantity":10}</pre></div>
  <h2 class="mt">Endpoints</h2>
  <p class="muted">Each event is POSTed as JSON, signed in the <code>Shop-Signature</code> header (<code>t=…,v1=HMAC-SHA256(secret, t + "." + body)</code>), retried for about 8 hours until a 2xx answer.</p>
  <div class="table-wrap">${eps.length ? `<table><thead><tr><th>URL</th><th>Events</th><th>Secret</th><th></th></tr></thead><tbody>${eps.map((e) => `<tr><td>${e.active ? '' : '<span class="badge">off</span> '}${esc(e.url)}<br><small>${esc(e.note)}</small></td><td><small>${esc((e.events || []).join(', ') || 'all')}</small></td><td><code>${esc(e.secret)}</code></td>
    <td class="n"><button class="btn small" data-test="${esc(e.id)}">Test</button> ${e.id.startsWith('env') ? '' : `<button class="btn small danger" data-del="${esc(e.id)}">Delete</button>`}</td></tr>`).join('')}</tbody></table>` : '<p class="empty">No endpoint.</p>'}</div>
  <h2 class="mt">Recent deliveries</h2>
  <div class="table-wrap">${log.length ? `<table><thead><tr><th>Date</th><th>Event</th><th>Order</th><th>URL</th><th>Result</th></tr></thead><tbody>${log.map((d) => `<tr><td>${esc(date(d.time))}</td><td>${esc(d.event)}</td><td>${d.subject ? `<a href="#order/${esc(d.subject)}">${esc(d.subject)}</a>` : ''}</td><td><small>${esc(d.url)}</small></td><td>${d.ok ? badge('ok') : badge('bad')} ${d.status || ''} <small>${esc(d.error)} · try ${d.attempt} · ${esc(d.duration)}</small></td></tr>`).join('')}</tbody></table>` : '<p class="empty">Nothing sent yet.</p>'}</div>`;
  $('#new').addEventListener('click', run(async () => {
    const f = await dialog('Add endpoint', `<label>URL <input name="url" type="url" required placeholder="https://…"></label>
      <fieldset class="form"><legend class="muted">Events (none = all)</legend>${ME.events.map((e) => `<label class="check"><input type="checkbox" name="ev" value="${esc(e)}"> ${esc(e)}</label>`).join('')}</fieldset>
      <label>Note <input name="note"></label>`, 'Add');
    if (!f) return;
    const e = await api('/webhooks', { body: { url: f.get('url'), events: f.getAll('ev'), note: f.get('note'), active: true } });
    await dialog('Endpoint added', `<p>Signing secret (shown in the list too):</p><p><code>${esc(e.secret)}</code></p>`, 'OK');
    routes.webhooks();
  }));
  $$('[data-test]', view).forEach((b) => b.addEventListener('click', run(async () => { const r = await api('/webhooks/' + b.dataset.test + '/test', { body: {} }); toast(r.ok ? 'Delivered (' + r.status + ')' : 'Failed: ' + (r.error || r.status), !r.ok); routes.webhooks(); })));
  $$('[data-del]', view).forEach((b) => b.addEventListener('click', run(async () => { if (await confirmBox('Delete this endpoint?', 'Delete')) { await api('/webhooks/' + b.dataset.del, { method: 'DELETE' }); routes.webhooks(); } })));
};

/* ---------------- withdrawals ---------------- */
routes.withdrawals = async () => {
  const list = await api('/withdrawals');
  view.innerHTML = `<h1>Withdrawals</h1><p class="muted">Statements sent with the withdrawal form (EU right of withdrawal). The customer got an acknowledgement by email; refund within 14 days of the statement.</p>
  <div class="table-wrap">${list.length ? `<table><thead><tr><th>Received</th><th>Order</th><th>Customer</th><th>Note</th></tr></thead><tbody>${list.map((w) => `<tr><td>${esc(date(w.received_at))}</td><td>${w.matched_order ? `<a href="#order/${esc(w.reference)}">${esc(w.reference)}</a>` : esc(w.reference) + ' <span class="badge pending">not matched</span>'}</td><td>${esc(w.name)}<br><small>${esc(w.email)}</small></td><td>${esc(w.note)}</td></tr>`).join('')}</tbody></table>` : '<p class="empty">No withdrawal.</p>'}</div>`;
};

/* ---------------- settings ---------------- */
routes.settings = async () => {
  const s = await api('/settings');
  const yes = (v) => (v ? badge('ok') : badge('bad'));
  view.innerHTML = `<h1>Settings</h1><p class="muted">Read only: the shop details come from shop.yaml (rebuild the site), the rest from the server environment.</p>
  <div class="grid g2">
    <div class="card"><h2>Shop</h2><dl class="kv"><dt>Name</dt><dd>${esc(s.shop.name)}</dd><dt>URL</dt><dd>${esc(s.shop.url)}</dd><dt>Email</dt><dd>${esc(s.shop.email)}</dd>
      <dt>Legal name</dt><dd>${esc(s.shop.legal_name)}</dd><dt>VAT</dt><dd>${esc(s.shop.vat)}</dd><dt>Currency</dt><dd>${esc(s.currency)}</dd><dt>Languages</dt><dd>${esc(s.languages.join(', '))}</dd><dt>Products</dt><dd>${s.products}</dd></dl></div>
    <div class="card"><h2>Server</h2><dl class="kv"><dt>Payments</dt><dd>${yes(s.payments.enabled)} Stripe ${yes(s.payments.stripe)} PayPal ${yes(s.payments.paypal)}</dd>
      <dt>Email (SMTP)</dt><dd>${yes(s.mail.smtp)} orders to ${esc(s.mail.orders_to)}</dd><dt>Tracking page</dt><dd>${yes(s.track_page)}</dd>
      <dt>AliExpress</dt><dd>${yes(s.aliexpress.configured)}</dd><dt>Order API keys</dt><dd>${s.api.keys}</dd><dt>Webhooks</dt><dd>${s.webhooks}</dd>
      <dt>Invoice numbers</dt><dd>${esc(s.invoice_prefix)}-YYYY-00001</dd><dt>Low stock alert</dt><dd>${s.low_stock_at}</dd><dt>Data folder</dt><dd><code>${esc(s.data_dir)}</code></dd></dl></div>
  </div>
  <div class="card mt"><h2>Environment</h2><pre>SHOP_ADMIN_PASSWORD   admin sign-in        SHOP_API_KEYS        order API keys (comma separated)
SHOP_WEBHOOKS         "url|secret|events"  SHOP_AUTO_FULFIL=0   place supplier orders by hand
ALIEXPRESS_APP_KEY / ALIEXPRESS_APP_SECRET / ALIEXPRESS_AUTO_PAY=1 / ALIEXPRESS_PAY_CURRENCY
SHOP_SUPPLIER_SYNC=3h  SHOP_INVOICE_PREFIX  SHOP_DATA_DIR  SHOP_SECRET  SMTP_*  STRIPE_*  PAYPAL_*</pre></div>`;
};

start();
