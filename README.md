# go-shop

A reusable shop for multilingual Hugo sites, with a small Go server. It includes:

* a product catalogue with categories, collections, tags, variants and stock
* a cart, a delivery step and a payment step (Stripe and PayPal through
  [go-payments](https://github.com/CyrilGendarme/go-payments), included as a git submodule)
* a thank-you page, stored orders and order emails
* legal pages and a cookie consent banner

All of it is configured from one file, `shop.yaml`.

```
git clone --recurse-submodules git@github.com:CyrilGendarme/go-shop.git
cd go-shop/exampleSite && hugo && go run ../cmd/shop-server -dir public -langs fr,en
# → http://localhost:8080
```

| Part | Import path | What it gives a site |
|---|---|---|
| Hugo module | `github.com/CyrilGendarme/go-shop/hugo` | Generated pages, templates, partials, `shop.js`, `shop.css`, strings in 16 languages (en fr nl de es it pt pl cs sv da no/nb fi ro hu el; legal texts in FR and EN only), and `catalog.json`. |
| Go package | `github.com/CyrilGendarme/go-shop` | One `http.Handler`: the static site, delivery and checkout API, orders, emails, `/payments` and `/api/contact`. |
| go-payments | submodule `go-payments/` | The Stripe and PayPal checkout. |

The browser never sends a price. The server re-prices every cart from `catalog.json`. Hugo writes that file from the product pages and `shop.yaml`. An order is priced once, at the delivery step, and payment charges that stored order.

## What a site gets

| Feature | How |
|---|---|
| **Cookie consent** | A bottom banner. With no optional category, it is a simple notice with one button: only necessary storage is used, as on makero.fr. With categories in `consent.categories`, it offers *Accept all* and *Refuse all* with the same weight, plus *Choose*, stored per category. The choice is a first-party cookie `<name>=v<version>:<cats>`, kept 6 months. Raise `consent.version` to ask again. `[data-cookie-settings]` (partial `shop/cookie-settings.html`) re-opens the banner. To load a script only after consent, use `<script type="text/plain" data-consent="analytics">`. For iframes, use `<div data-consent-embed="embeds" data-src="…">`. In JS, `window.ShopConsent`. |
| **Categories, collections, tags** | Declared in `shop.yaml` `catalog`, with a title, slug, description and image per language. Categories can have a parent. Each one gets a page (e.g. `/fr/boutique/vases/`, `/en/shop/collection/summer-2026/`, `/en/shop/tag/gift/`). Products link to them with `shopCategories`, `shopCollections` and `shopTags`. Grids filter by category, collection or tag and sort by price or name in the browser. |
| **Products** | Any page with a `sku` and a `price`. It can also have options, variants (each with its own price, availability or image), `compareAt` (sale price), `stock: 0` (sold out) and `disabled`. There is a default product template (`layouts/product/page.html`) with gallery, breadcrumbs, related products and JSON-LD Product/Offer. |
| **Cart** | The cart is kept in `localStorage` (`window.ShopCart`). The cart link shows a counter, and the cart page lets the customer change quantities. |
| **Delivery page** | Contact details, address, country (from `shipping.countries`) and delivery method. Each method can have its own countries, price, free-from amount, per-item cost, and can skip the address (pickup). Prices are live from `/api/shop/quote`. |
| **Payment page** | A recap and the terms checkbox, then the order is created (`/api/shop/checkout`) and the go-payments buttons appear: cards, Apple Pay, Google Pay, Bancontact through Stripe, and PayPal. |
| **Thank-you page** | Payment status, order number, lines and address. It empties the cart. |
| **Orders** | Stored as `orders/<ref>.json` (FileStore), moving through the statuses draft → pending → paid, or failed / canceled / refunded / shipped. When an order is paid, one email goes to the customer (in the same 16 languages) and one to the shop. There is an admin API protected by `SHOP_ADMIN_TOKEN`. Implement `orders.Store` to use a database instead. |
| **Legal pages** | Legal notice, terms of sale, privacy, cookies, returns (with the EU model withdrawal form) and shipping, in FR and EN, filled from `shop.yaml`. A missing value shows as a yellow `[to fill: company.vat]` and triggers a Hugo build warning. Have the texts checked by a lawyer for your activity. |
| **Footer and SEO** | `shop/footer-links.html` (legal links and cookie settings), `shop/social.html`, and `shop/schema-org.html` (Organization / OnlineStore JSON-LD). Checkout pages are `noindex` and left out of the sitemap. |
| **EU consumer law** | See [EU compliance](#eu-compliance) below: withdrawal button and form, "order with obligation to pay" button, VAT and delivery notes, 30-day lowest price on reductions, product safety (GPSR) block, legal info in the confirmation email. |
| **Contact form** | `shop/contact-form.html` posts to `/api/contact`, with a honeypot, a rate limit and SMTP. |

## 1. Hugo side

`hugo.toml` of the site (Hugo ≥ 0.153):

```toml
[module]
  # local development: paths are relative to the site's themes/ folder
  replacements = "github.com/CyrilGendarme/go-shop/hugo -> ../../../ProjetsIT/go-shop/hugo, github.com/CyrilGendarme/go-payments/hugo -> ../../../ProjetsIT/go-shop/go-payments/hugo"
  [[module.imports]]
    path = "github.com/CyrilGendarme/go-shop/hugo"

[outputs]
  home = ["HTML", "RSS", "Catalog"]   # Catalog = public/<lang>/catalog.json
```

Settings go in `data/shop.yaml`. If you prefer `shop.yaml` at the site root, mount it as `data/shop.yaml` (see skinhead-apparel-hugo). [`exampleSite/data/shop.yaml`](exampleSite/data/shop.yaml) documents every key. The defaults live in `hugo/layouts/_partials/shop/config.html`. Any text value can be a string or a map per language (`{fr: …, en: …}`).

| Key | Used for |
|---|---|
| `site` | Name, url, domain and logo (emails, JSON-LD, legal pages). |
| `company` | Seller: legalName, legalForm, director, address, vat, registration, email (contact form and order notifications) and phone. |
| `hosting`, `social` | Legal notice; social links. |
| `shop` | Currency, referencePrefix, storageKey, shipsTo, processingDays, deliveryDays, returnDays, returnShippingPaidBy, refundDays and paymentMethods. The simple `shippingCents` / `freeShippingFromCents` are used when there are no `shipping.methods`. |
| `shipping` | `countries` (ISO codes) and `methods[]`: id, title, description, `price`, `freeFrom`, `perItem`, `countries` and `requiresAddress`. Prices are in currency units; the `*Cents` variants are also accepted. `profiles[]`: delivery prices per country for the products linked to them, see [Delivery prices per product and country](#delivery-prices-per-product-and-country). |
| `checkout` | `requireTerms`, `requirePhone` and `notes`. |
| `pages` | Slug per language for shop, cart, delivery, payment, thanks, notice, terms, privacy, cookies, returns and shipping. Set one to `false` to write that page yourself. With `shop: false`, category, collection and tag pages go at `/<lang>/<slug>/` unless the term sets its own `url`. |
| `titles` | Page titles per language. |
| `catalog` | `categories[]`, `collections[]` and `tags[]` (id, title, slug, url, description, image, parent), plus `collectionBase` and `tagBase`. |
| `consent` | `version`, `maxAgeDays`, `cookieName` and `categories[]` (id, title, description). `banner: false` leaves the banner (and its footer link) out, for a site that stores nothing optional and shows no notice. |
| `legal` | lastUpdated, governingLaw, courts, consumerMediation, supervisoryAuthority, dataRetentionYears, `processors[]`, `cookies[]`, and `extra.<page>` (markdown added to a page). |
| `endpoints` | `api` (`/api/shop`), `payments` (`/payments`) and `contact` (`/api/contact`). |

### Product front matter

```yaml
title: Linen throw
sku: throw                  # same in every language (catalog key)
price: 89                   # currency units, taxes included
compareAt: 110              # optional: struck-through price + "Sale" badge
images: [/img/throw-1.jpg, /img/throw-2.jpg]
options:                    # values may be translated; every language is accepted
  - {name: Size, values: [Small, Large]}
variants:                   # optional, per combination (unlisted options match all)
  - {options: {Size: Large}, price: 99}
  - {options: {Size: Small}, disabled: true}     # or stock: 0
stock: 0                    # optional: 0 = sold out (no stock counting yet)
shopCategories: [textile]
shopCollections: [summer]
shopTags: [gift]
shipping: 2.5               # optional extra delivery cost per unit
deliveryProfile: print      # optional: delivery prices per country (shop.yaml shipping.profiles)
translationKey: product-throw
```

The cart SKU is `<sku>|<option value>|…`, for example `throw|Large`.

### Delivery prices per product and country

A product without a `deliveryProfile` costs the price of the delivery method, the same in every country. A profile gives its products their own price per country:

```yaml
shipping:
  countries: [BE, FR, NL, LU, US]
  methods:
    - {id: dhl, title: "DHL", price: 10}
  profiles:
    - id: print
      title: {en: "Large print", fr: "Grand tirage"}
      prices: {BE: 12, FR: 15, "*": 30}   # "*" = every other country of shipping.countries
      freeFrom: 0                          # cart total; 0 = never free; left out = as the method
      perItem: 3                           # per further item; left out = as the method
```

* The price replaces the one of the cheapest home delivery method. A dearer method (express) keeps its difference. Pickup methods (`requiresAddress: false`) are not changed.
* Without `"*"`, the product is not delivered to the countries that have no price: the checkout names it and offers no home delivery there.
* A cart that mixes profiles is one parcel: the highest price is paid once, plus the `perItem` amounts of the other items.
* The customer chooses the country at the delivery step and can change it on the payment page, where the price follows. A country other than the address's one asks for a new address before the order. The shipping page lists the prices (`shop/delivery-profiles.html`), and the JSON-LD Offer carries them (`shop/schema-merchant.html` with a `page`).
* Edited in the admin panel under **Delivery**, with the delivery methods (standard price, free from a cart total, per extra item, countries) and the delivery countries; the list is chosen per product in the product editor. The admin API is `/api/shop/admin/site/delivery`.

### Pages and partials

The module generates its pages in every language with a content adapter (`hugo/content/_content.gotmpl`). Their templates are in `hugo/layouts/shop/` (`shop`, `taxon`, `cart`, `delivery`, `payment`, `thanks`, `legal`). They fill the site's `main` block, so the site's `baseof.html` frames them. To change one, put a file at the same path in the site.

| Partial | Gives |
|---|---|
| `shop/head.html` in `<head>` | shop.css, product meta tags and robots for checkout pages. |
| `shop/script.html` before `</body>` | The cookie banner and shop.js (include it once). |
| `shop/page.html "cart"` / `shop/url.html "cart"` | A generated page, or its URL. Keys: shop, cart, delivery, payment, thanks, notice, terms, privacy, cookies, returns, shipping, `category:<id>`, `collection:<id>`, `tag:<id>`. It falls back to the translationKey. |
| `shop/products.html (dict "category" "vases" "limit" 8)` | Product pages of the current language. Also accepts `collection`, `tag` and `exclude`. |
| `shop/grid.html (dict "products" $ps "filters" true)` | Product cards, with filters and sorting. |
| `shop/product-card.html`, `shop/price-tag.html`, `shop/price.html 29.9` | A card, a price with its sale price, a localized amount. |
| `shop/product.html` | The whole product body (gallery, price, options, terms, related, JSON-LD). |
| `shop/gallery.html`, `shop/add-to-cart.html`, `shop/breadcrumbs.html`, `shop/term-nav.html` | Product building blocks. |
| `shop/cart-link.html` | Cart link with its counter. |
| `shop/cart.html`, `shop/delivery.html`, `shop/payment.html`, `shop/order-status.html`, `shop/steps.html`, `shop/summary.html` | The checkout steps. |
| `shop/footer-links.html`, `shop/cookie-settings.html`, `shop/social.html`, `shop/schema-org.html`, `shop/schema-product.html` | Footer and SEO. |
| `shop/contact-form.html (dict "email" "…")` | The contact form. |
| `shop/t.html (dict "v" $value)`, `shop/config.html` | Read a localized value; the merged configuration. |

Look: `shop.css` is neutral. Theme it with the `--shop-*` variables (`--shop-accent`, `--shop-line`, `--shop-soft`, `--shop-radius`, `--shop-consent-bg`, `--shop-consent-text`, …) or the `.shop-*` classes. To change a string, override its `shop*` / `consent*` key in the site's i18n file.

## 2. Go side

`go.mod` of the site:

```
require (
    github.com/CyrilGendarme/go-payments v0.0.0
    github.com/CyrilGendarme/go-shop v0.0.0
)
replace (
    github.com/CyrilGendarme/go-payments => ../../ProjetsIT/go-shop/go-payments
    github.com/CyrilGendarme/go-shop => ../../ProjetsIT/go-shop
)
```

`cmd/server/main.go`:

```go
s, err := shop.New(shop.Config{
    Dir:       "public",
    Languages: []string{"fr", "en"},              // first = default
    Contact:   contact.FromEnv("", ""),           // defaults to company.email
    OnPaid: func(ctx context.Context, o *orders.Order) error {
        // runs once per paid order, after the emails: supplier, stock, invoice…
        return nil
    },
})
if err != nil { log.Fatal(err) }
log.Fatal(shop.ListenAndServe(":8080", s.Handler))
```

You can also skip writing Go entirely: `go run github.com/CyrilGendarme/go-shop/cmd/shop-server -dir public -langs fr,en`.

| Route | |
|---|---|
| `POST /api/shop/quote` | `{lang, items, country, method}`: lines, delivery methods with their cost, and totals. |
| `POST /api/shop/checkout` | Delivery form → draft order: `{reference, token, payment_sku, …}`. |
| `GET /api/shop/orders/<ref>?token=` | The customer's order (thank-you page). |
| `POST /api/shop/withdraw` | `{lang, reference, name, email, note}`: EU withdrawal statement. Always acknowledged by email (statement + date and time), attached to the order when reference and email match, and saved in `$ORDERS_DIR/withdrawals/`. |
| `GET/POST /api/shop/admin/orders[/<ref>]` | With `Authorization: Bearer $SHOP_ADMIN_TOKEN`: list, read, and set a status (e.g. `shipped`). |
| `/payments/…` | go-payments, priced from the stored order (`@order\|<ref>\|<token>`). |
| `POST /api/contact` | The contact form. |
| `/` | The static build: redirect to the browser's language, per-language 404, cache and security headers. |

### Environment

| Variable | |
|---|---|
| `STRIPE_SECRET_KEY`, `STRIPE_PUBLISHABLE_KEY`, `STRIPE_WEBHOOK_SECRET`, `PAYPAL_CLIENT_ID`, `PAYPAL_CLIENT_SECRET`, `PAYPAL_ENV` | go-payments. With none set, payments are off and the rest still runs. |
| `SMTP_HOST`, `SMTP_PORT` (587 STARTTLS, 465 TLS), `SMTP_USER`, `SMTP_PASS`, `SMTP_FROM` | Order and contact emails. Without a host, emails are written to the log. |
| `CONTACT_TO` | Overrides `company.email` for the contact form. |
| `ORDERS_DIR` | Order files (default `orders`). Keep this folder private and back it up. |
| `SHOP_ADMIN_TOKEN`, `ALLOWED_ORIGINS`, `ADDR` | Admin API, CORS for go-payments, listen address. |
| `SHOP_ADMIN_PASSWORD`, `SHOP_ADMIN_PATH` | Admin panel sign-in and path (default `/admin`, `-` turns it off). |
| `SHOP_API_KEYS` | Comma-separated keys for `/api/shop/v1`. |
| `SHOP_DATA_DIR`, `SHOP_SECRET` | Stock, coupons, webhooks, mappings; signing secret for tracking links (generated and stored if unset). |
| `SHOP_WEBHOOKS` | Extra webhook endpoints, `url\|secret\|events;…`. |
| `SHOP_SITE_DIR`, `SHOP_BUILD_CMD`, `SHOP_MEDIA_DIR`, `SHOP_CONTENT_GIT` | Product and collection editor: site source (default: the parent of `-dir` when it holds a Hugo config; `-` turns it off), build command (default `hugo --gc --minify` when installed; `-` = none), upload folder under `static/`, git commit after each publish. |
| `SHOP_GIT_REPO`, `SHOP_GIT_KEY`, `SHOP_GIT_BRANCH`, `SHOP_GIT_DIR`, `SHOP_DEPLOYED_FILE` | Editor on a server without the site source: repository to publish to (`git@github.com:owner/site.git`), SSH deploy key with write access, branch (default `main`), local clone (default `site-source`), file holding the live commit (default `deployed-sha`). |
| `SHOP_INVOICE_PREFIX`, `SHOP_LOW_STOCK` | Invoice number prefix, low-stock threshold. |
| `ALIEXPRESS_APP_KEY`, `ALIEXPRESS_APP_SECRET`, `ALIEXPRESS_AUTO_PAY`, `ALIEXPRESS_PAY_CURRENCY`, `ALIEXPRESS_ORDER_MEMO`, `SHOP_AUTO_FULFIL`, `SHOP_SUPPLIER_SYNC` | Dropshipping. |

## Order management

Everything below runs in the same Go server. State lives in JSON files: orders in `ORDERS_DIR`, the rest in `SHOP_DATA_DIR` (default `$ORDERS_DIR/shop-data`: stock, coupons, webhooks, supplier mappings, API connections with their keys, invoice counters, the AliExpress token). Back both up.

### Admin panel

Open `/admin` (`SHOP_ADMIN_PATH` to move it, `-` to turn it off) and sign in with `SHOP_ADMIN_PASSWORD`. Pages:

* **Dashboard**: revenue, orders, average basket, chart, best sellers, countries, low stock.
* **Orders**: filter by status, date, tag, supplier or text; bulk status change; CSV export. Each order: edit address, lines and shipping; status with optional customer email; add parcels with tracking (the customer gets a "shipped" email with the tracking link); refunds (Stripe and PayPal are refunded through their API, or manual); notes; tags; resend emails; invoice; send to supplier.
* **New order**: phone or shop orders, paid or not.
* **Customers**: grouped by email, with their orders and totals.
* **Products** and **Collections**: see below.
* **Stock & suppliers**: stock per product or variant (set, add, untrack), history, supplier mapping.
* **Coupons**: percent, fixed or free shipping; dates, minimum, uses, once per email, limited to products.
* **Suppliers**: API connections (AliExpress, print on demand, custom, parcel tracking), product links, manual sync.
* **Webhooks & API**: endpoints, test, delivery log, API docs.
* **Withdrawals** and **Settings**.

The JSON API behind it is `/api/shop/admin/…`, with `Authorization: Bearer $SHOP_ADMIN_TOKEN` or the panel's session cookie.

### Products and collections

The admin panel edits the shop itself, in every language:

* **Products**: list with search and filters (category, collection, draft, missing translation); duplicate; and a product editor with a tab per language (title, address, description, page text in a visual editor with a switch to HTML, translated option names and values), images (upload, library, reorder), price and "before" price, options and a variant table (price, image, on sale per combination), categories, collections and tags, published or draft.
* **Collections**: categories (nested), collections and tags with a name, address, description and image per language; order; and a product picker to fill a collection in one go. Renaming an id updates the products; deleting removes it from them.

It writes the Hugo source: the product pages under `content/` (YAML front matter edited in place: other keys, quoting and flow lists are kept; new pages follow the folder, extension and `url` pattern of the existing ones) and only the `catalog:` block of `shop.yaml`. A site that keeps its categories, collections or tags as pages (`content/<lang>/shop-categories/`, `shop-collections/`, `shop-tags/`) has those pages edited instead, following their `url`, `type` and id key. Uploads go to `static/images/shop/`. Deleted pages move to `$SHOP_DATA_DIR/trash/`. A moment after each change the server runs the build (`hugo --gc --minify`) and reloads the catalog; the menu shows "Publishing…" then "Site: up to date", and **Site** shows the build log.

So the server needs the site source and Hugo: run it next to the site (its `-dir` is the site's `public`) or set `SHOP_SITE_DIR`. With `SHOP_CONTENT_GIT=1` each publish is committed in the site's repository (push it from there, or the next deploy overwrites the changes).

#### Editing on a server without the site source

When a CI job builds the site and the server only receives `public/`, set `SHOP_GIT_REPO` (and `SHOP_GIT_KEY`, a deploy key of that repository with write access). The server needs `git`, not Hugo. It keeps a shallow clone in `site-source/`, commits each change about 10 seconds after the last one, rebases on what was pushed from elsewhere and pushes; the repository's CI then deploys. If the same lines changed on both sides, the admin's version wins and the other stays in the git history. When GitHub cannot be reached the change stays in the clone and is sent again later, also after a restart. Uploaded images go with the next saved product.

To show when a change is live, the deploy writes the commit it put online next to the server before restarting it: `echo $GITHUB_SHA > deployed-sha`. `deploy/connect-github.sh` makes the keys and sets the variables on the VPS. Other modules can write to the same clone and publish through `Shop.SiteRepo()` (go-blog's posting API).

### Order API (for other systems)

`/api/shop/v1/…` with `Authorization: Bearer <key>` (keys in `SHOP_API_KEYS`, comma separated).

| | |
|---|---|
| `GET /v1/orders?status=&from=&to=&q=&offset=&limit=` | List orders. |
| `GET /v1/orders/<ref>` | One order. |
| `POST /v1/orders` | Create an order: `external_id` (idempotent per source), `email`, `lang`, `items` [`sku`, `quantity`, optional `unit_cents` and `name`], `shipping` address, `method`, `coupon`, `status` (`paid` for orders paid elsewhere), `send_emails`. |
| `POST /v1/orders/<ref>/status` | `{"status":"shipped","note":"…","notify":true}`. |
| `POST /v1/orders/<ref>/shipments` | `{"carrier":"dhl","number":"…","url":"…"}`. |
| `GET /v1/stock`, `POST /v1/stock` | Read and set stock. |

### Webhooks

Each order event is POSTed as JSON to the endpoints set in the panel (or `SHOP_WEBHOOKS=url|secret|events;…`): `order.created`, `order.paid`, `order.updated`, `order.status`, `order.shipped`, `order.refunded`, `order.canceled`, `supplier.placed`, `supplier.failed`, `tracking.updated`, `stock.low`. Header `Shop-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, "<t>.<body>")>`; reject a signature older than five minutes. Failed deliveries are retried after 1 min, 5 min, 30 min, 2 h and 6 h. `webhooks.Verify` checks a signature in Go.

### Customer tracking

The `track` page (`/en/track-order/`, `/fr/suivi-commande/`, …, linked in the footer, the confirmation email and the thank-you page) shows an order from its reference and email, or from the signed link in the emails: status timeline, parcels with tracking links, invoice. "Email me my orders" sends a 24-hour link that lists every order of that address; it is replaced by a link to the account page when the site has one. Lookups are rate limited.

### Customer accounts

The `account` page (`/en/account/`, `/fr/mon-compte/`, …) lets customers sign in with a six-digit code sent by email. There is no password and no sign-up: the email address is the account, so orders placed before the first sign-in are there too. It shows every order (status timeline, parcels with tracking links, invoice, withdrawal), adds the lines of an old order to the cart again, and keeps a delivery address that fills in the delivery page.

* **Header link**: `{{ partial "shop/account-link.html" (dict "icon" true "size" 24 "class" "…") }}` in the site header. It is also in the shop footer links.
* **Email is required**: codes go out through the shop mailer. Without `SMTP_HOST` they are only written to the server log and nobody can sign in.
* **Security**: a code works once, for 15 minutes and five tries; requests are limited per address and per IP. The session is a 30-day HttpOnly cookie (`goshop_account`); `SHOP_DATA_DIR/accounts.json` keeps only its hash, with the saved address. List the cookie in the cookie policy if the site has its own.

### Stock

Set a quantity in the panel (or `stock` in front matter as the starting value). Paid orders take stock, cancellations and refunds give it back, the cart and checkout refuse more than what is left, and product pages show "Only 3 left" or "Sold out". `SHOP_LOW_STOCK` (default 2) triggers the `stock.low` webhook and an email to the shop.

### Coupons and invoices

The delivery page has a coupon field (`checkout.coupons: false` hides it). The discount is sent to Stripe and PayPal as a discount line. Paid orders get an invoice number `SHOP_INVOICE_PREFIX-YYYY-00001` and a printable invoice page (customer link and admin).

### API connections

**Suppliers** in the panel connects each shop to outside services. The keys are typed there, kept in `SHOP_DATA_DIR/connections.json` (readable by the server's user only) and never sent back to the browser. A connection in the panel wins over the environment variables, also when it is off.

| Service | What it does | Needs |
| --- | --- | --- |
| AliExpress | Orders, tracking, product search, delivery services | App key and secret, then **Connect account** |
| Printful | Orders, tracking, product list | Private token; a store of the type *Manual order / API* |
| Printify | Orders, tracking, product list | Personal access token; shop id (**Test** lists them) |
| Gelato | Orders, tracking | API key; per variant a product uid and the address of the print file |
| Custom API | Any JSON API: order address, sign-in, body template, status, webhook | See below |
| Sendcloud | Carrier prices per country for the delivery price lists | Public and secret key of a *Sendcloud API* integration |
| 17TRACK, AfterShip | Status, expected day and scans of every parcel | API key |

* **Link products** matches the shop's variants with the supplier's. A print-on-demand link is one exact size and colour, so each variant needs its own.
* Printful, Printify and Gelato orders are drafts until *automatically* is ticked: a sent order is charged to your account.
* **Sendcloud** only proposes prices: in a price list of the **Delivery** page, *Get the prices* fills them in for a parcel weight (cheapest home delivery, or one carrier), with VAT, an extra amount and rounding. They are written in `shop.yaml` on saving, so the checkout never waits for Sendcloud. With *Update these prices every day* the server refreshes the countries that already have a price. It leaves the list alone and emails you when a price moves by more than half. The settings are in `SHOP_DATA_DIR/delivery-sync.json`.
* An order is placed once: the reference sent to the supplier is looked up before ordering again.
* **Webhook** gives the address (with a key) to enter at the service. Without it, orders and parcels are checked every `SHOP_SUPPLIER_SYNC`.
* When every parcel of an order is delivered the order becomes *delivered*. `tracking.updated` is sent to your webhooks.

Custom API body template: any JSON, with `{{order.reference}}`, `{{order.email}}`, `{{shipping.city}}`… An object with `"$each": "items"` in a list is repeated for every line, with `{{item.sku}}`, `{{item.product_id}}`, `{{item.variant_id}}`, `{{item.quantity}}`. Requests carry an `Idempotency-Key`. Addresses on a private network are refused unless `SHOP_ALLOW_PRIVATE_URLS=1`. A webhook from the API is the same JSON as its status answer, with the order id or the shop reference.

### AliExpress dropshipping

1. Create an app at [openservice.aliexpress.com](https://openservice.aliexpress.com) (Dropshipping category) and enter its key and secret in **Suppliers** (or set `ALIEXPRESS_APP_KEY` and `ALIEXPRESS_APP_SECRET`). Callback URL: `https://<site>/api/shop/admin/aliexpress/callback`.
2. In the panel, **Suppliers → Connect account**. The token is stored and refreshed.
3. Map each product or variant to an AliExpress product ID and SKU (the panel looks up the SKUs). A variant mapping wins over the product mapping.
4. When an order is paid, mapped lines are ordered on AliExpress (`aliexpress.ds.order.create`) with the customer's address. Turn it off with `SHOP_AUTO_FULFIL=false` and use **Send to supplier** on the order instead. `ALIEXPRESS_AUTO_PAY=true` pays the AliExpress order from your account; otherwise you pay it in AliExpress.
5. Every `SHOP_SUPPLIER_SYNC` (default 3 h) the server reads the AliExpress orders: tracking numbers become parcels and the customer gets the shipped email.

AliExpress needs a phone number: set `checkout.requirePhone: true`. Failures show on the order and send `supplier.failed`.

## Shop closed until payments are set up

While the server has no payment provider (no `STRIPE_*` and no `PAYPAL_*` keys), the
shop runs in "coming soon" mode and the site stays online as a catalog:

- the cart, delivery and payment pages (catalog.json `pages`, so a site's own cart page
  too) answer `302` to the "coming soon" page (page key `soon`, e.g. `/fr/boutique-bientot/`,
  layout `shop/soon.html`; falls back to the shop page);
- every HTML page gets `<script src="/api/shop/closed.js">`, which disables the
  add-to-cart forms (`[data-shop-add]`, a site's own `[data-add-to-cart]`, or any form
  marked `data-shop-closed-form`), labels the button "Coming soon" (`shopSoonButton`)
  and adds `shopSoonNote` under it; `<html>` gets `data-shop-closed` for site CSS;
- `POST /api/shop/checkout` answers 503; `GET /api/shop/status` gives `{"open": false}`.

Add the Stripe or PayPal keys and restart the server: everything opens again, no rebuild.
`SHOP_CLOSED=1` (or `Config.Closed`) keeps the shop closed even with keys; `SHOP_CLOSED=0`
opens it without keys (tests). Texts: i18n `shopSoon*`, titles/slugs `soon` in shop.yaml.

## EU compliance

What go-shop does for EU consumer law (checked December 2026). It is not legal advice: have your texts checked for your country and activity.

| Rule | What go-shop does | What you must do |
|---|---|---|
| **Withdrawal button** (Directive 2011/83/EU art. 11a, added by Directive (EU) 2023/2673, applies since 19 June 2026) | A "Withdraw from contract here" link in `shop/footer-links.html` (every page) opens the `withdraw` page: name, email, order reference or description, and a "Confirm withdrawal" button. The server emails an acknowledgement with the statement and its date and time, notifies the shop and keeps a JSON copy. | Keep `shop/footer-links.html` (or the link) in the footer of every page. Refund within 14 days. |
| **Pre-contract information** (2011/83/EU art. 6 and 8) | Legal notice, terms, returns (with the model withdrawal form), shipping and privacy pages from `shop.yaml`. Delivery countries and payment methods on the cart page. Order summary with total, delivery and "VAT included" right before the order button. Terms checkbox (never pre-ticked). | Fill every `[to fill: …]` value. |
| **Order button** (art. 8(2)) | The button that places the order reads "Order with obligation to pay" (or the official wording in each language). | — |
| **Confirmation on a durable medium** (art. 8(7)) | The order email includes the seller's identity, address and VAT number, the withdrawal period, and links to the withdrawal form, returns and terms pages. | Configure SMTP. |
| **Withdrawal period** | `shop.returnDays` cannot go below 14 (build warning). | — |
| **Prices** (Directive 98/6/EC) | "VAT included, plus delivery" under the product price (`shop.vatNote` for a VAT exemption notice). A `compareAt` price is shown struck through and labelled "Lowest price in the last 30 days". | Only set `compareAt` to the lowest price you charged in the 30 days before the reduction. |
| **Product safety** (GPSR, Regulation (EU) 2023/988 art. 19) | A "Product safety" block on each product page: manufacturer (name, postal and email address), EU responsible person, product identifier and warnings, from `shop.yaml` `productSafety` or the product's `safety` front matter. | Fill it. If you resell products made outside the EU (e.g. dropshipping), give the EU responsible person. |
| **Online dispute resolution** | No link to the EU ODR platform: it closed on 20 July 2025 (Regulation (EU) 2024/3228). `legal.consumerMediation` shows a national body if you set one. | For Belgium, the Consumer Mediation Service. |
| **Cookies and GDPR** | Consent banner: notice only when nothing optional is used; otherwise *Accept all* and *Refuse all* with equal weight, per-category choice, re-openable. No tracking script by default. Privacy policy from `shop.yaml` (processors, retention). | List your processors (`legal.processors`). |
| **Accessibility** (European Accessibility Act, since 28 June 2025) | Labelled form fields, keyboard-usable buttons, `role="alert"` errors. | Micro-enterprises (fewer than 10 people and at most €2 million turnover) are exempt for services; others must meet EN 301 549 and publish an accessibility statement. |

## Tests

```
go vet ./... && go test ./...                   # catalog, checkout flow, contact
cd exampleSite && hugo && go run ../cmd/shop-server -dir public -langs fr,en
```

## Not done yet

* VAT per country: prices include taxes; there is no tax breakdown.
* A separate billing address on the delivery form (the API accepts `billing`).
* Passwords for customer accounts (customers sign in with an emailed code instead).

## Sites using it

* galleryminimalist.com (`Desktop\sites\galleryminimalist-hugo`), FR + EN.
* To migrate: belgae-hugo (in progress), graphein-hugo, skinhead-apparel-hugo.
