// go-shop browser script. No dependencies, no tracking.
//
//   ShopCart     localStorage cart (window.ShopCart)
//   ShopConsent  cookie consent (window.ShopConsent)
//   product page add-to-cart with variants, gallery, grid filters
//   checkout:    cart page → delivery (/api/shop/quote) → payment (/api/shop/checkout
//                then go-payments) → thank-you (/api/shop/orders/<ref>)
//   order tracking, customer account (/api/shop/account/…)
//   contact form
//
// The browser never decides a price: the server re-prices everything from catalog.json.
const me = document.currentScript || document.querySelector('script[data-shop-storage]');
const D = me ? me.dataset : {};
const KEY = D.shopStorage || 'shop-cart-v1';
const CURRENCY = D.shopCurrency || 'EUR';
const LOCALE = D.shopLocale || document.documentElement.lang || 'en';
const LANG = D.shopLang || document.documentElement.lang || 'en';
const T = (() => { try { return JSON.parse(D.shopI18n || '{}'); } catch { return {}; } })();
const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];
const money = (v, cur = CURRENCY) => new Intl.NumberFormat(LOCALE, { style: 'currency', currency: cur }).format(v);
const cents = (c, cur) => money(c / 100, cur);
const emit = (name, detail) => document.dispatchEvent(new CustomEvent(name, { detail }));
const store = {
  get(k, def) { try { return JSON.parse(localStorage.getItem(k)) ?? def; } catch { return def; } },
  set(k, v) { try { localStorage.setItem(k, JSON.stringify(v)); } catch { /* private mode */ } },
  del(k) { try { localStorage.removeItem(k); } catch { /* */ } },
};

/* ---------------- cart ---------------- */
export const cart = {
  items() { return store.get(KEY, []).filter((it) => it && it.sku && it.quantity > 0); },
  save(items) { store.set(KEY, items); renderCount(); emit('shop:cart', { items }); },
  add(item) {
    const items = cart.items();
    const found = items.find((it) => it.sku === item.sku);
    if (found) found.quantity = Math.min(99, found.quantity + item.quantity); else items.push(item);
    cart.save(items);
  },
  clear() { cart.save([]); store.del(KEY + ':checkout'); },
  count() { return cart.items().reduce((s, it) => s + it.quantity, 0); },
  total() { return cart.items().reduce((s, it) => s + it.price * it.quantity, 0); },
  lines() { return cart.items().map((it) => ({ sku: it.sku, quantity: it.quantity })); },
};
window.ShopCart = cart;
const checkoutState = {
  get() { return store.get(KEY + ':checkout', {}); },
  set(v) { store.set(KEY + ':checkout', { ...checkoutState.get(), ...v }); },
};

function renderCount() {
  const n = cart.count();
  $$('[data-shop-count]').forEach((el) => { el.textContent = n; el.hidden = n === 0; });
}

async function api(base, path, body) {
  const r = await fetch(base + path, body === undefined ? { credentials: 'same-origin' } : {
    method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) { const e = new Error(data.error || T.generic || 'Error'); e.data = data; e.status = r.status; throw e; }
  data.quoteError = r.headers.get('X-Quote-Error');
  return data;
}

/* ---------------- consent ---------------- */
const consentEl = $('[data-shop-consent]');
export const consent = (() => {
  const name = consentEl?.dataset.name || 'shop-consent';
  const version = consentEl?.dataset.version || '1';
  const maxAge = consentEl?.dataset.maxAge || String(182 * 86400);
  const read = () => {
    const m = document.cookie.match(new RegExp('(?:^|;\\s*)' + name.replace(/[-.]/g, '\\$&') + '=([^;]*)'));
    if (!m) return null;
    const [v, cats = ''] = decodeURIComponent(m[1]).split(':');
    return v === 'v' + version ? cats.split(',').filter(Boolean) : null;
  };
  let current = read();
  const api = {
    get: () => current,                       // null = not answered yet
    has: (cat) => !!current && current.includes(cat),
    set(cats) {
      current = [...new Set(cats)];
      const secure = location.protocol === 'https:' ? '; Secure' : '';
      document.cookie = `${name}=${encodeURIComponent('v' + version + ':' + current.join(','))}; Max-Age=${maxAge}; Path=/; SameSite=Lax${secure}`;
      if (consentEl) consentEl.hidden = true;
      activate();
      emit('shop:consent', { categories: current });
    },
    open() {
      if (!consentEl) return;
      consentEl.hidden = false;
      $$('[data-consent-choices] input[name]', consentEl).forEach((i) => { i.checked = api.has(i.name); });
    },
  };
  // <script type="text/plain" data-consent="analytics" [data-src="…"]> runs once accepted;
  // <div data-consent-embed="embeds" data-src="https://…" data-title="…"> becomes an iframe.
  function activate() {
    $$('script[type="text/plain"][data-consent]').forEach((old) => {
      if (!api.has(old.dataset.consent)) return;
      const s = document.createElement('script');
      [...old.attributes].forEach((a) => { if (!['type', 'data-consent', 'data-src'].includes(a.name)) s.setAttribute(a.name, a.value); });
      if (old.dataset.src) s.src = old.dataset.src; else s.textContent = old.textContent;
      old.replaceWith(s);
    });
    $$('[data-consent-embed]').forEach((box) => {
      const load = () => {
        const f = document.createElement('iframe');
        f.src = box.dataset.src; f.title = box.dataset.title || ''; f.loading = 'lazy'; f.allowFullscreen = true;
        f.className = 'shop-embed__frame'; box.replaceChildren(f);
      };
      if (api.has(box.dataset.consentEmbed)) return load();
      if (!box.querySelector('button')) {
        const b = document.createElement('button');
        b.type = 'button'; b.className = 'shop-button'; b.textContent = T.load || 'Load';
        b.addEventListener('click', () => { api.set([...(current || []), box.dataset.consentEmbed]); });
        box.append(b);
      }
    });
  }
  if (consentEl) {
    const all = $$('[data-consent-choices] input[name]', consentEl).map((i) => i.name);
    consentEl.hidden = current !== null;
    consentEl.addEventListener('click', (e) => {
      const b = e.target.closest('[data-consent]');
      if (!b) return;
      const act = b.dataset.consent;
      if (act === 'all') api.set(all);
      else if (act === 'none') api.set([]);
      else if (act === 'choose') {
        $('[data-consent-choices]', consentEl).hidden = false;
        b.hidden = true; $('[data-consent="save"]', consentEl).hidden = false;
      } else if (act === 'save') api.set($$('[data-consent-choices] input[name]:checked', consentEl).map((i) => i.name));
    });
  }
  document.addEventListener('click', (e) => { if (e.target.closest('[data-cookie-settings]')) { e.preventDefault(); api.open(); } });
  activate();
  return api;
})();
window.ShopConsent = consent;

/* ---------------- product page ---------------- */
$$('[data-shop-gallery]').forEach((g) => {
  const track = g.firstElementChild;
  const thumbs = $$('[data-thumb]', g);
  thumbs.forEach((a) => a.addEventListener('click', (e) => {
    e.preventDefault();
    track.scrollTo({ left: track.clientWidth * Number(a.dataset.thumb), behavior: 'smooth' });
  }));
  const mark = () => {
    const i = Math.round(track.scrollLeft / Math.max(1, track.clientWidth));
    thumbs.forEach((a, j) => a.toggleAttribute('aria-current', i === j));
  };
  track.addEventListener('scroll', () => requestAnimationFrame(mark), { passive: true });
  mark();
});

$$('[data-shop-add]').forEach((form) => {
  const d = form.dataset;
  const variants = (() => { try { return JSON.parse(d.variants || '[]'); } catch { return []; } })();
  const selects = $$('select', form);
  const button = $('[data-shop-buy-button]', form);
  const soldOut = button?.disabled;
  const priceEl = form.closest('.shop-product')?.querySelector('[data-shop-price] .shop-price__now');
  const variant = () => {
    const values = Object.fromEntries(selects.map((s) => [s.name, s.value]));
    return variants.find((v) => Object.entries(v.options || {}).every(([k, val]) => values[k] === val));
  };
  const update = () => {
    const v = selects.every((s) => s.value) ? variant() : null;
    const price = v && v.price != null ? v.price : Number(d.price);
    if (priceEl) priceEl.textContent = money(price);
    const off = soldOut || !!(v && v.disabled);
    if (button) { button.disabled = off; button.textContent = off ? (T.soldOut || '') : (T.add || button.textContent); }
    $('[data-unavailable]', form).hidden = !(v && v.disabled);
    return { v, price };
  };
  // Live stock from the server (the page may be older than the last sale or restock).
  const live = {};
  const left = $('[data-left]', form);
  const availability = async (sku) => {
    if (!d.api) return null;
    if (!(sku in live)) {
      live[sku] = fetch(d.api + '/availability?sku=' + encodeURIComponent(sku), { credentials: 'same-origin' })
        .then((r) => (r.ok ? r.json() : {})).then((m) => m[sku] || null).catch(() => null);
    }
    return live[sku];
  };
  const liveCheck = async () => {
    const full = selects.length && selects.every((s) => s.value);
    const sku = full ? [d.sku, ...selects.map((s) => s.value)].join('|') : d.sku;
    const a = await availability(sku);
    if (!a || !button) return;
    const v = full ? variant() : null;
    const off = !a.available || !!(v && v.disabled) || (!a.tracked && soldOut);
    button.disabled = off; button.textContent = off ? (T.soldOut || '') : (T.add || button.textContent);
    if (left) { left.hidden = !(a.available && a.quantity); left.textContent = (T.left || '%d').replace('%d', a.quantity || ''); }
  };
  selects.forEach((s) => s.addEventListener('change', () => { update(); liveCheck(); }));
  if (variants.length) update();
  liveCheck();
  form.addEventListener('submit', (e) => {
    e.preventDefault();
    if (!form.reportValidity()) return;
    const { v, price } = update();
    if (v && v.disabled) return;
    const options = selects.map((s) => s.value);
    const quantity = Math.max(1, Math.min(99, parseInt(form.quantity?.value, 10) || 1));
    cart.add({ sku: [d.sku, ...options].join('|'), name: d.name, options: options.join(' / '), price, image: (v && v.image) || d.image, url: d.url, quantity });
    $('[data-added]', form).hidden = false;
  });
});

/* ---------------- grids: filters and sort ---------------- */
$$('[data-shop-filter]').forEach((box) => {
  const grid = $('.shop-grid', box);
  const items = $$(':scope > li', grid);
  const apply = () => {
    const active = {};
    $$('[data-filter-kind]', box).forEach((fs) => {
      const vals = $$('input:checked', fs).map((i) => i.value);
      if (vals.length) active[fs.dataset.filterKind] = vals;
    });
    let shown = 0;
    items.forEach((li) => {
      const ok = Object.entries(active).every(([kind, vals]) => (li.dataset[kind] || '').split(' ').some((x) => vals.includes(x)));
      li.hidden = !ok; if (ok) shown++;
    });
    const sort = $('[data-shop-sort]', box)?.value;
    const by = {
      'price-asc': (a, b) => a.dataset.price - b.dataset.price,
      'price-desc': (a, b) => b.dataset.price - a.dataset.price,
      name: (a, b) => a.dataset.name.localeCompare(b.dataset.name, LOCALE),
    }[sort] || ((a, b) => a.dataset.order - b.dataset.order);
    grid.append(...items.sort(by));
    $('[data-shop-noresults]', box).hidden = shown > 0;
  };
  box.addEventListener('change', apply);
});

/* ---------------- summary box (delivery, payment, thank-you) ---------------- */
function renderSummary(root, q) {
  const ul = $('[data-summary-lines]', root);
  if (ul) {
    ul.replaceChildren(...q.lines.map((l) => {
      const li = document.createElement('li');
      li.innerHTML = '<span class="q"></span> <span class="n"></span> <span class="t"></span>';
      li.querySelector('.q').textContent = l.quantity + ' ×';
      li.querySelector('.n').textContent = l.name + (l.options ? ' (' + l.options + ')' : '');
      li.querySelector('.t').textContent = cents(l.total_cents, q.currency);
      return li;
    }));
  }
  const set = (k, v) => { const el = $(`[data-summary-${k}]`, root); if (el) el.textContent = v; };
  set('subtotal', cents(q.subtotal_cents, q.currency));
  set('shipping', q.method || q.shipping_cents ? (q.shipping_cents ? cents(q.shipping_cents, q.currency) : (T.free || '0')) : '…');
  set('total', cents(q.total_cents || q.subtotal_cents, q.currency));
  $$('[data-summary-discount-row]', root).forEach((el) => { el.hidden = !q.discount_cents; });
  set('discount', q.discount_cents ? '−' + cents(q.discount_cents, q.currency) : '');
  set('coupon', q.coupon || '');
}
const addressText = (a) => [[a.first_name, a.last_name].filter(Boolean).join(' '), a.company, a.line1, a.line2,
  [a.postal_code, a.city].filter(Boolean).join(' '), a.country, a.phone].filter(Boolean).join(', ');

/* ---------------- cart page ---------------- */
const cartPage = $('[data-shop-cart]');
if (cartPage) {
  const lines = $('[data-cart-lines]', cartPage);
  const tpl = $('[data-cart-line]', cartPage);
  const undo = $('[data-cart-undo]', cartPage);
  const count = $('[data-cart-count]', cartPage);
  const plural = (n) => {
    const forms = T.items || {};
    const rule = new Intl.PluralRules(LOCALE).select(n);
    return (forms[rule] || forms.other || '%d').replace('%d', n);
  };
  let removed = null; let undoTimer = 0;
  const setQty = (i, q) => {
    const all = cart.items(); if (!all[i]) return;
    all[i].quantity = Math.max(1, Math.min(99, q || 1)); cart.save(all); render(i);
  };
  const render = (focusIndex) => {
    const items = cart.items();
    const keep = document.activeElement && document.activeElement.dataset ? document.activeElement.dataset.f : '';
    lines.replaceChildren();
    items.forEach((it, i) => {
      const row = tpl.content.firstElementChild.cloneNode(true);
      const f = (k) => row.querySelector(`[data-f="${k}"]`);
      if (it.image) f('image').src = it.image; else f('url-media').replaceChildren();
      f('url').href = it.url; f('url-media').href = it.url;
      f('name').textContent = it.name; f('options').textContent = it.options || '';
      if (!it.options) f('options').remove();
      f('unit').textContent = it.quantity > 1 ? `${it.quantity} × ${money(it.price)}` : '';
      f('quantity').value = it.quantity; f('total').textContent = money(it.price * it.quantity);
      f('minus').disabled = it.quantity <= 1; f('plus').disabled = it.quantity >= 99;
      f('qty').setAttribute('aria-label', `${T.qty || 'Quantity'}: ${it.name}`);
      f('minus').addEventListener('click', () => setQty(i, it.quantity - 1));
      f('plus').addEventListener('click', () => setQty(i, it.quantity + 1));
      f('quantity').addEventListener('change', (e) => setQty(i, parseInt(e.target.value, 10)));
      f('remove').addEventListener('click', () => {
        const all = cart.items(); removed = { i, item: all.splice(i, 1)[0] }; cart.save(all); render();
        if (undo) {
          $('[data-cart-undo-text]', undo).textContent = (T.removed || '%s').replace('%s', removed.item.name);
          undo.hidden = false; clearTimeout(undoTimer); undoTimer = setTimeout(() => { undo.hidden = true; removed = null; }, 8000);
        }
      });
      lines.append(row);
      if (i === focusIndex && keep) { const el = f(keep); if (el) el.focus(); }
    });
    $('[data-cart-empty]', cartPage).hidden = items.length > 0;
    $('[data-cart-foot]', cartPage).hidden = items.length === 0;
    if (count) count.textContent = plural(cart.count());
    $('[data-cart-subtotal]', cartPage).textContent = money(cart.total());
  };
  if (undo) $('[data-cart-undo-btn]', undo).addEventListener('click', () => {
    if (!removed) return;
    const all = cart.items(); all.splice(Math.min(removed.i, all.length), 0, removed.item); cart.save(all);
    removed = null; undo.hidden = true; clearTimeout(undoTimer); render();
  });
  // Another tab changed the cart.
  window.addEventListener('storage', (e) => { if (e.key === KEY) render(); });
  render();
}

/* ---------------- delivery page ---------------- */
const delivery = $('[data-shop-delivery]');
if (delivery) {
  const form = $('form', delivery);
  const base = delivery.dataset.api;
  const methodsBox = $('[data-methods]', delivery);
  const tpl = $('[data-method]', delivery);
  const err = $('[data-error]', delivery);
  if (!cart.count()) location.replace(delivery.dataset.cartUrl);
  const saved = checkoutState.get();
  const addr = { ...saved.shipping };
  // Another country was chosen on the payment page: the rest of the address no longer applies.
  if (saved.country && addr.country !== saved.country) for (const k of ['line1', 'line2', 'postal_code', 'city']) delete addr[k];
  addr.country = saved.country || addr.country;
  for (const [k, v] of Object.entries({ email: saved.email, phone: addr.phone, ...addr, notes: saved.notes, coupon: saved.coupon })) {
    if (v && form.elements[k] && form.elements[k].type !== 'radio') form.elements[k].value = v;
  }
  let quote = null;
  const values = () => {
    const f = Object.fromEntries(new FormData(form));
    return {
      lang: LANG, items: cart.lines(), country: f.country, method: f.method || saved.method || '',
      email: (f.email || '').trim(), notes: f.notes || '', website: f.website || '', coupon: (f.coupon || '').trim(),
      shipping: { first_name: f.first_name, last_name: f.last_name, company: f.company, line1: f.line1, line2: f.line2,
        postal_code: f.postal_code, city: f.city, country: f.country, phone: f.phone },
    };
  };
  const needsAddress = () => {
    const m = quote?.methods?.find((x) => x.id === form.elements.method?.value);
    const need = !m || m.requires_address;
    $$('[data-address]', form).forEach((i) => { i.required = need; });
    return need;
  };
  const refresh = async () => {
    const v = values();
    try {
      quote = await api(base, '/quote', v);
    } catch (e) { err.textContent = e.message; err.hidden = false; return; }
    err.hidden = true;
    methodsBox.replaceChildren(...(quote.methods || []).map((m) => {
      const el = tpl.content.firstElementChild.cloneNode(true);
      const input = $('input', el); input.value = m.id; input.checked = m.id === (quote.method || v.method);
      $('[data-f="title"]', el).textContent = m.title;
      $('[data-f="cost"]', el).textContent = m.cost_cents ? cents(m.cost_cents, quote.currency) : (T.free || '0');
      $('[data-f="description"]', el).textContent = m.description || '';
      return el;
    }));
    if (!quote.methods?.length) methodsBox.innerHTML = `<p class="shop-error">${T.noMethod || ''}</p>`;
    else if (!$('input:checked', methodsBox)) { $('input', methodsBox).checked = true; return refresh(); }
    if (quote.undeliverable?.length) { // these products are not sent to the country
      const p = document.createElement('p'); p.className = 'shop-error';
      p.textContent = (T.noMethod || '') + ' ' + quote.undeliverable.join(', ');
      if (quote.methods?.length) methodsBox.append(p); else methodsBox.replaceChildren(p);
    }
    needsAddress();
    renderSummary(delivery, quote);
    const cerr = $('[data-coupon-error]', delivery);
    if (cerr) { cerr.textContent = quote.coupon_error || ''; cerr.hidden = !quote.coupon_error; }
    if (quote.stock_error) { err.textContent = (T.stock || '') + ' ' + quote.stock_error; err.hidden = false; }
  };
  form.elements.country?.addEventListener('change', refresh);
  $('[data-coupon-apply]', delivery)?.addEventListener('click', refresh);
  form.elements.coupon?.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); refresh(); } });
  methodsBox.addEventListener('change', refresh);
  refresh();
  // Signed-in customer: fill in the fields still empty.
  if (!saved.email) api(base, '/account/me?light=1').then((me) => {
    if (!me.signed_in) return;
    const { country, ...rest } = me.address || {};
    const untouched = !form.elements.line1.value && !form.elements.city.value;
    for (const [k, v] of Object.entries({ email: me.email, ...rest })) if (v && form.elements[k] && !form.elements[k].value) form.elements[k].value = v;
    const sel = form.elements.country;
    if (untouched && country && sel && sel.value !== country && [...sel.options].some((x) => x.value === country)) { sel.value = country; refresh(); }
  }).catch(() => { /* not signed in */ });
  form.addEventListener('submit', (e) => {
    e.preventDefault();
    needsAddress();
    if (!form.checkValidity() || !quote?.method) { form.reportValidity(); err.textContent = T.fields || ''; err.hidden = false; return; }
    if (quote.stock_error) { err.textContent = (T.stock || '') + ' ' + quote.stock_error; err.hidden = false; return; }
    const v = values();
    checkoutState.set({ email: v.email, shipping: v.shipping, method: quote.method, notes: v.notes, website: v.website, country: v.country, coupon: quote.coupon || '' });
    location.assign(delivery.dataset.next);
  });
}

/* ---------------- payment page ---------------- */
const payment = $('[data-shop-payment]');
if (payment) {
  const base = payment.dataset.api;
  const st = checkoutState.get();
  const err = $('[data-error]', payment);
  if (!cart.count()) location.replace(payment.dataset.cartUrl);
  else if (!st.email || !st.method) location.replace(payment.dataset.deliveryUrl);
  const body = () => ({ lang: LANG, items: cart.lines(), country: st.country, method: st.method, email: st.email,
    shipping: st.shipping, notes: st.notes, website: st.website, coupon: st.coupon || '' });
  $('[data-recap-address]', payment).textContent = st.email ? st.email + ' — ' + addressText(st.shipping || {}) : '';
  const confirm = $('[data-confirm]', payment);
  const country = $('[data-pay-country]', payment);
  const cost = $('[data-pay-cost]', payment);
  const moved = $('[data-address-moved]', payment);
  if (country && st.country) country.value = st.country;
  let asked = 0;
  const refresh = async () => {
    const n = ++asked;
    const btn = $('button', confirm); btn.disabled = true; // until the price of this country is known
    let q;
    try {
      q = await api(base, '/quote', body());
      if (n !== asked) return;
      const first = (q.methods || [])[0];
      if (first && !q.methods.some((x) => x.id === st.method)) { // this method does not serve the country
        st.method = first.id; checkoutState.set({ method: st.method });
        return refresh();
      }
    } catch (e) { if (n === asked) { err.textContent = e.message; err.hidden = false; } return; }
    const m = (q.methods || []).find((x) => x.id === q.method);
    renderSummary(payment, q);
    if (!m) { const el = $('[data-summary-shipping]', payment); if (el) el.textContent = '…'; }
    $('[data-recap-method]', payment).textContent = m ? m.title : '';
    if (cost) cost.textContent = m ? (q.shipping_cents ? cents(q.shipping_cents, q.currency) : (T.free || '0')) : '';
    // The address was given for another country: it has to be corrected before the order.
    const elsewhere = !!m && m.requires_address && (st.shipping?.country || st.country) !== st.country;
    if (moved) moved.hidden = !elsewhere;
    const msg = !m ? [T.noMethod, ...(q.undeliverable || [])].filter(Boolean).join(' ') || q.quoteError : q.quoteError || '';
    err.textContent = msg; err.hidden = !msg;
    btn.disabled = !m || elsewhere;
  };
  country?.addEventListener('change', () => { st.country = country.value; checkoutState.set({ country: st.country }); refresh(); });
  refresh();
  confirm.addEventListener('submit', async (e) => {
    e.preventDefault();
    if (!confirm.reportValidity()) return;
    const btn = $('button', confirm); btn.disabled = true;
    try {
      const terms = confirm.elements.accept_terms;
      const o = await api(base, '/checkout', { ...body(), accept_terms: terms ? terms.checked : true });
      const orders = store.get(KEY + ':orders', {});
      orders[o.reference] = o.token;
      store.set(KEY + ':orders', orders);
      renderSummary(payment, o);
      $('[data-ref]', payment).textContent = o.reference;
      confirm.hidden = true;
      if (country) country.disabled = true; // the order and its amount are fixed now
      const box = $('[data-pay]', payment); box.hidden = false;
      const pay = $('[data-payments]', box);
      const email = $('[data-pay-email]', pay);
      if (email) { email.value = o.email; email.closest('label, p')?.setAttribute('hidden', ''); email.hidden = true; $('label[for="pay-email"]', pay)?.setAttribute('hidden', ''); }
      const cartBody = { items: [{ sku: o.payment_sku, quantity: 1 }], email: o.email };
      pay.dataset.cart = JSON.stringify(cartBody);
      if (window.GoPayments) window.GoPayments.setCart(pay, cartBody);
    } catch (ex) {
      err.textContent = ex.data?.stock_error ? (T.stock || '') + ' ' + ex.data.stock_error : ex.data?.fields ? (T.fields || ex.message) : ex.message;
      err.hidden = false; btn.disabled = false;
    }
  });
}

/* ---------------- thank-you page ---------------- */
const orderPage = $('[data-shop-order]');
if (orderPage) {
  const q = new URLSearchParams(location.search);
  const ref = q.get('reference');
  const orders = store.get(KEY + ':orders', {});
  const show = async () => {
    if (!ref || !orders[ref]) return;
    try {
      const o = await api(orderPage.dataset.api, '/orders/' + encodeURIComponent(ref) + '?token=' + encodeURIComponent(orders[ref]));
      $('[data-ref]', orderPage).textContent = o.reference;
      $('[data-email]', orderPage).textContent = o.email;
      renderSummary(orderPage, o);
      $('[data-recap-method]', orderPage).textContent = o.method_name || '';
      $('[data-recap-address]', orderPage).textContent = addressText(o.shipping || {});
      $('[data-order]', orderPage).hidden = false;
      const tl = $('[data-track-link]', orderPage);
      if (tl) { const a = $('a', tl); a.href += (a.href.includes('?') ? '&' : '?') + 'reference=' + encodeURIComponent(o.reference) + '&token=' + encodeURIComponent(orders[ref]); tl.hidden = false; }
      if (o.status === 'paid' || o.status === 'pending') cart.clear();
    } catch { /* order unknown: keep the payment status only */ }
  };
  orderPage.addEventListener('payments:status', (e) => {
    if (['succeeded', 'pending'].includes(e.detail.status)) cart.clear();
  });
  if (/payment_intent|status=succeeded|token=|paymentId/.test(location.search)) cart.clear();
  show();
}

/* ---------------- orders (tracking and account pages) ---------------- */
const statusName = (s) => (T.status || {})[s] || s;
const when = (d) => new Date(d).toLocaleDateString(LOCALE, { dateStyle: 'medium' });
const flow = ['pending', 'paid', 'processing', 'shipped', 'delivered'];
function showOrder(result, o) {
  $('[data-ref]', result).textContent = o.reference;
  const st = $('[data-status]', result); st.textContent = statusName(o.status); st.dataset.s = o.status;
  const reached = {};
  (o.history || []).forEach((h) => { reached[h.status] = reached[h.status] || h.time; });
  if (reached.delivered) reached.shipped = reached.shipped || reached.delivered;
  if (reached.shipped || reached.processing) reached.paid = reached.paid || reached.shipped || reached.processing;
  const off = ['canceled', 'failed', 'refunded'].includes(o.status);
  $('[data-steps]', result).replaceChildren(...(off ? [o.status] : flow.filter((s) => s !== 'processing' || reached.processing)).map((s) => {
    const li = document.createElement('li'); li.textContent = statusName(s);
    if (reached[s] || s === o.status) { li.className = 'is-done'; const sm = document.createElement('small'); sm.textContent = when(reached[s] || o.created); li.append(sm); }
    return li;
  }));
  $('[data-shipments]', result).replaceChildren(...(o.shipments || []).map((sh) => {
    const div = document.createElement('div'); div.className = 'shop-track__parcel';
    const b = document.createElement('strong'); b.textContent = (T.parcel || '') + ' ' + [sh.carrier, sh.tracking_number].filter(Boolean).join(' ');
    div.append(b, document.createElement('br'));
    if (sh.tracking_url) { const a = document.createElement('a'); a.href = sh.tracking_url; a.target = '_blank'; a.rel = 'noopener'; a.textContent = T.trackParcel || sh.tracking_url; div.append(a); }
    const ev = (sh.events || [])[0];
    if (ev) { const p = document.createElement('small'); p.textContent = [when(ev.time), ev.text, ev.location].filter(Boolean).join(' · '); div.append(document.createElement('br'), p); }
    return div;
  }));
  renderSummary(result, o);
  $('[data-recap-method]', result).textContent = o.method_name || '';
  $('[data-recap-address]', result).textContent = addressText(o.shipping || {});
  const inv = $('[data-invoice]', result); inv.hidden = !o.invoice_url; if (o.invoice_url) inv.href = o.invoice_url;
  const wd = $('[data-withdraw]', result); if (wd) wd.search = '?reference=' + encodeURIComponent(o.reference);
  result.hidden = false; result.focus();
}
function listOrders(ul, list, show) {
  ul.replaceChildren(...list.map((o) => {
    const li = document.createElement('li'); const b = document.createElement('button'); b.type = 'button';
    b.innerHTML = '<span><strong></strong> <small></small></span><span></span><span></span>';
    b.querySelector('strong').textContent = o.reference; b.querySelector('small').textContent = when(o.created);
    b.children[1].textContent = statusName(o.status); b.children[2].textContent = cents(o.total_cents, o.currency);
    b.addEventListener('click', () => show(o));
    li.append(b); return li;
  }));
}

/* ---------------- order tracking page ---------------- */
const track = $('[data-shop-track]');
if (track) {
  const base = track.dataset.api;
  const result = $('[data-track-result]', track);
  const err = $('[data-error]', track);
  const show = (o) => showOrder(result, o);
  const load = async (body) => {
    err.hidden = true;
    try { show(await api(base, '/track', body)); return true; } catch (e) { err.textContent = e.status === 404 ? (T.notFound || e.message) : e.message; err.hidden = false; return false; }
  };
  const tf = $('[data-track-form]', track);
  tf.addEventListener('submit', (e) => {
    e.preventDefault(); if (!tf.reportValidity()) return;
    load({ reference: tf.elements.reference.value.trim(), email: tf.elements.email.value.trim() });
  });
  const lf = $('[data-link-form]', track);
  if (lf) lf.addEventListener('submit', async (e) => {
    e.preventDefault(); if (!lf.reportValidity()) return;
    try { await api(base, '/account/link', { email: lf.elements.email.value.trim(), lang: LANG, website: lf.elements.website.value }); } catch { /* same answer */ }
    $('[data-sent]', lf).hidden = false;
  });
  const q = new URLSearchParams(location.search);
  if (q.get('reference') && q.get('token')) {
    tf.elements.reference.value = q.get('reference');
    api(base, '/track?reference=' + encodeURIComponent(q.get('reference')) + '&token=' + encodeURIComponent(q.get('token'))).then(show).catch(() => {});
  }
  if (lf && q.get('key')) {
    api(base, '/account/orders?key=' + encodeURIComponent(q.get('key'))).then((r) => {
      const list = $('[data-orders-list]', track);
      listOrders(list, r.orders, show);
      $('[data-orders]', track).hidden = false; lf.elements.email.value = r.email;
      if (r.orders.length === 1) show(r.orders[0]);
    }).catch(() => { $('[data-expired]', track).hidden = false; });
  }
}

/* ---------------- customer account page ---------------- */
const account = $('[data-shop-account]');
if (account) {
  const base = account.dataset.api;
  const [out, inn] = [$('[data-signed-out]', account), $('[data-signed-in]', account)];
  const [cf, lf, df] = [$('[data-code-form]', account), $('[data-login-form]', account), $('[data-details-form]', account)];
  const detail = $('[data-track-result]', account);
  const reorder = $('[data-reorder]', account);
  let current = null;
  let email = '';
  const fail = (form, e) => {
    const el = $('[data-error]', form);
    el.textContent = !e ? '' : e.status === 429 ? account.dataset.tooMany : e.status === 401 ? account.dataset.badCode : e.status === 422 ? (T.fields || e.message) : (T.generic || e.message);
    el.hidden = !e;
  };
  // Runs one request per form at a time.
  const submit = (form, fn) => form.addEventListener('submit', async (e) => {
    e.preventDefault(); if (!form.reportValidity()) return;
    const b = $('button[type=submit]', form); b.disabled = true; fail(form, null);
    try { await fn(); } catch (ex) { fail(form, ex); } finally { b.disabled = false; }
  });
  const askCode = () => {
    cf.hidden = true; lf.hidden = false;
    $('[data-code-sent]', lf).textContent = (account.dataset.sent || '%s').replace('%s', email);
    lf.elements.code.focus();
  };
  const signedOut = () => { inn.hidden = true; detail.hidden = true; out.hidden = false; lf.hidden = true; cf.hidden = false; lf.reset(); df.reset(); fail(lf, null); };
  const show = (o) => { current = o; $('[data-order-error]', detail).hidden = true; showOrder(detail, o); };
  const load = async () => {
    const me = await api(base, '/account/me');
    if (!me.signed_in) return signedOut();
    out.hidden = true; inn.hidden = false;
    $('[data-account-email]', account).textContent = me.email;
    listOrders($('[data-orders-list]', account), me.orders, show);
    $('[data-no-orders]', account).hidden = me.orders.length > 0;
    reorder.hidden = !me.open;
    for (const [k, v] of Object.entries(me.address || {})) if (df.elements[k] && v) df.elements[k].value = v;
    if (me.orders.length === 1) show(me.orders[0]);
  };
  submit(cf, async () => {
    email = cf.elements.email.value.trim();
    await api(base, '/account/code', { email, lang: LANG, website: cf.elements.website.value });
    askCode();
  });
  submit(lf, async () => {
    await api(base, '/account/login', { email, code: lf.elements.code.value });
    await load();
  });
  submit(df, async () => {
    const saved = $('[data-saved]', df); saved.hidden = true;
    try { await api(base, '/account/details', { address: Object.fromEntries(new FormData(df)) }); } catch (e) { if (e.status === 401) return signedOut(); throw e; }
    saved.hidden = false;
  });
  $('[data-other-email]', account).addEventListener('click', () => { signedOut(); cf.elements.email.focus(); });
  $('[data-sign-out]', account).addEventListener('click', async () => {
    try { await api(base, '/account/logout', {}); } catch { return; }
    signedOut();
  });
  // Order again: today's prices and stock, from the server.
  reorder.addEventListener('click', async () => {
    const o = current; const err = $('[data-order-error]', detail);
    reorder.disabled = true; err.hidden = true;
    const found = (await Promise.all(o.lines.map(async (l) => {
      try {
        const q = await api(base, '/quote', { lang: LANG, items: [{ sku: l.sku, quantity: l.quantity }] });
        return q.stock_error ? null : q.lines[0];
      } catch { return null; }
    }))).filter(Boolean);
    found.forEach((l) => cart.add({ sku: l.sku, name: l.name, options: l.options || '', price: l.unit_cents / 100, image: l.image || '', url: l.url || '', quantity: l.quantity }));
    reorder.disabled = false;
    if (found.length < o.lines.length) { err.textContent = account.dataset.gone; err.hidden = false; } else location.assign(account.dataset.cartUrl);
  });
  // Link of the email: #email=…&code=…. The customer still presses "Sign in".
  const h = new URLSearchParams(location.hash.slice(1));
  if (h.get('email') && h.get('code')) {
    history.replaceState(null, '', location.pathname + location.search);
    out.hidden = false; email = h.get('email'); askCode(); lf.elements.code.value = h.get('code');
  } else load().catch((e) => { signedOut(); fail(cf, e); });
}

/* ---------------- contact form ----------------
   Capture + stopImmediatePropagation: a theme script (Divi) bound to the same form would
   post the message a second time. The button is off while sending (double click). */
$$('[data-shop-contact]').forEach((form) => form.addEventListener('submit', async (e) => {
  e.preventDefault(); e.stopImmediatePropagation();
  const btn = $('[type=submit]', form);
  if (btn && btn.disabled) return;
  const ok = $('[data-ok]', form); const err = $('[data-err]', form);
  ok.hidden = err.hidden = true;
  const body = Object.fromEntries(new FormData(form));
  body.lang = LANG;
  if (btn) btn.disabled = true;
  try {
    const r = await fetch(form.action, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    if (!r.ok) throw new Error(String(r.status));
    form.reset(); ok.hidden = false;
  } catch { err.hidden = false; } finally { if (btn) btn.disabled = false; }
}, true));

/* ---------------- withdrawal form (EU right of withdrawal) ---------------- */
$$('[data-shop-withdraw]').forEach((form) => {
  const ref = new URLSearchParams(location.search).get('reference');
  if (ref && !form.elements.reference.value) form.elements.reference.value = ref.slice(0, 60);
});
$$('[data-shop-withdraw]').forEach((form) => form.addEventListener('submit', async (e) => {
  e.preventDefault();
  const err = $('[data-error]', form);
  err.hidden = true;
  $$('.shop-invalid', form).forEach((el) => el.classList.remove('shop-invalid'));
  const body = Object.fromEntries(new FormData(form));
  body.lang = LANG;
  const btn = $('button[type=submit]', form);
  btn.disabled = true;
  try {
    const r = await fetch(form.action, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    const out = await r.json().catch(() => ({}));
    if (r.status === 422) {
      (out.fields || []).forEach((f) => { const el = form.elements[f === 'reference' ? 'reference' : f]; if (el) el.classList.add('shop-invalid'); });
      err.textContent = T.fields || 'Please check the highlighted fields.'; err.hidden = false; return;
    }
    if (!r.ok) throw new Error(String(r.status));
    const done = form.parentElement.querySelector('[data-done]');
    const when = $('[data-when]', done);
    if (when) when.textContent = new Date(out.received_at).toLocaleString(LOCALE, { dateStyle: 'long', timeStyle: 'medium' });
    form.hidden = true; done.hidden = false; done.focus?.();
  } catch {
    err.textContent = T.generic || 'Something went wrong. Please try again.'; err.hidden = false;
  } finally { btn.disabled = false; }
}));

renderCount();
window.addEventListener('storage', (e) => { if (e.key === KEY) renderCount(); });
