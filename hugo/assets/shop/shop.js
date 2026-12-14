// go-shop browser script: localStorage cart, add-to-cart forms, cart page + go-payments
// checkout, order page, product gallery, contact form. No dependencies.
//
// The cart stores display data only; the server re-prices every checkout from catalog.json.
// Cart SKU = "<product sku>|<option value>|…" (see go-shop/catalog).
const me = document.currentScript || document.querySelector('script[data-shop-storage]');
const KEY = me?.dataset.shopStorage || 'shop-cart-v1';
const CURRENCY = me?.dataset.shopCurrency || 'EUR';
const LOCALE = me?.dataset.shopLocale || document.documentElement.lang || 'en';
const money = (v) => new Intl.NumberFormat(LOCALE, { style: 'currency', currency: CURRENCY }).format(v);
const emit = (name, detail) => document.dispatchEvent(new CustomEvent(name, { detail }));

export const cart = {
  items() { try { return JSON.parse(localStorage.getItem(KEY)) || []; } catch { return []; } },
  save(items) { localStorage.setItem(KEY, JSON.stringify(items)); renderCount(); emit('shop:cart', { items }); },
  add(item) {
    const items = cart.items();
    const found = items.find((it) => it.sku === item.sku);
    if (found) found.quantity = Math.min(99, found.quantity + item.quantity); else items.push(item);
    cart.save(items);
  },
  clear() { cart.save([]); },
  count() { return cart.items().reduce((s, it) => s + it.quantity, 0); },
  total() { return cart.items().reduce((s, it) => s + it.price * it.quantity, 0); },
};
window.ShopCart = cart;

function renderCount() {
  const n = cart.count();
  document.querySelectorAll('[data-shop-count]').forEach((el) => { el.textContent = n; el.hidden = n === 0; });
}

// Product gallery thumbnails
document.querySelectorAll('[data-shop-gallery]').forEach((g) => {
  const track = g.firstElementChild;
  const thumbs = [...g.querySelectorAll('[data-thumb]')];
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

// Add to cart
document.querySelectorAll('[data-shop-add]').forEach((form) => form.addEventListener('submit', (e) => {
  e.preventDefault();
  const d = form.dataset;
  const options = [...form.querySelectorAll('select')].map((s) => s.value);
  const quantity = Math.max(1, Math.min(99, parseInt(form.quantity.value, 10) || 1));
  cart.add({ sku: [d.sku, ...options].join('|'), name: d.name, options: options.join(' / '), price: Number(d.price), image: d.image, url: d.url, quantity });
  form.querySelector('[data-added]')?.removeAttribute('hidden');
}));

// Cart page
const page = document.querySelector('[data-shop-cart]');
if (page) {
  const lines = page.querySelector('[data-cart-lines]');
  const tpl = page.querySelector('[data-cart-line]');
  const render = () => {
    const items = cart.items();
    lines.replaceChildren();
    items.forEach((it, i) => {
      const row = tpl.content.firstElementChild.cloneNode(true);
      const f = (k) => row.querySelector(`[data-f="${k}"]`);
      if (f('image')) f('image').src = it.image;
      f('url').href = it.url; f('name').textContent = it.name; f('options').textContent = it.options;
      f('quantity').value = it.quantity; f('total').textContent = money(it.price * it.quantity);
      f('quantity').addEventListener('change', (e) => {
        const all = cart.items(); all[i].quantity = Math.max(1, Math.min(99, parseInt(e.target.value, 10) || 1)); cart.save(all); render();
      });
      f('remove').addEventListener('click', () => { const all = cart.items(); all.splice(i, 1); cart.save(all); render(); });
      lines.append(row);
    });
    const empty = items.length === 0;
    page.querySelector('[data-cart-empty]').hidden = !empty;
    page.querySelector('[data-cart-subtotal-row]').hidden = empty;
    page.querySelector('[data-checkout]').hidden = empty;
    page.querySelector('[data-cart-subtotal]').textContent = money(cart.total());
    const pay = page.querySelector('[data-payments]');
    const body = { items: items.map((it) => ({ sku: it.sku, quantity: it.quantity })) };
    if (pay) {
      pay.dataset.cart = JSON.stringify(body);
      window.GoPayments?.setCart?.(pay, body);
    }
  };
  render();
  page.addEventListener('payments:ready', render, { once: true });
}

// Order page: the provider sent the buyer back with a payment reference → empty the cart.
if (document.querySelector('[data-shop-order]') && /payment_intent|token=|paymentId/.test(location.search)) cart.clear();

// Contact form → JSON POST (go-shop/contact)
document.querySelectorAll('[data-shop-contact]').forEach((form) => form.addEventListener('submit', async (e) => {
  e.preventDefault();
  const ok = form.querySelector('[data-ok]'); const err = form.querySelector('[data-err]');
  ok.hidden = err.hidden = true;
  const body = Object.fromEntries(new FormData(form));
  body.lang = document.documentElement.lang;
  try {
    const r = await fetch(form.action, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    if (!r.ok) throw new Error(String(r.status));
    form.reset(); ok.hidden = false;
  } catch { err.hidden = false; }
}));

renderCount();
