# go-shop

Reusable shop layer for Hugo sites, built on top of
[go-payments](../go-payments) (Stripe + PayPal). One repo, two halves:

| Half | Import path | What it gives a site |
|---|---|---|
| Go | `github.com/CyrilGendarme/go-shop` | a server: static Hugo build + language redirect + 404s, `/payments` priced from the Hugo catalog, `/api/contact` (SMTP) |
| Hugo module | `github.com/CyrilGendarme/go-shop/hugo` | `catalog.json` output, partials (price, gallery, add-to-cart, cart, order status, contact form, product JSON-LD), `shop.js` (localStorage cart), `shop.css`, FR/EN strings |

The browser never sends prices: the cart holds SKUs, the server re-prices every checkout
from the `catalog.json` that Hugo generated from product front matter.
Built from galleryminimalist.com, the first site using it.

```
catalog/        Load public/<lang>/catalog.json, validate SKUs, go-payments Pricer (shipping rules)
contact/        JSON contact endpoint, honeypot, rate limit, SMTP (env SMTP_*, CONTACT_TO)
site/           static file handler: "/" → preferred language, per-language 404, security headers
shop.go         shop.New(Config) wires all of the above; shop.ListenAndServe
cmd/shop-server generic server, usable as is (flags -dir -langs -name -email -currency)
hugo/           the Hugo module
```

## 1. Hugo side

`hugo.toml` of the site:

```toml
[module]
  # local development: paths are relative to the site's themes/ folder
  replacements = "github.com/CyrilGendarme/go-shop/hugo -> ../../../ProjetsIT/go-shop/hugo, github.com/CyrilGendarme/go-payments/hugo -> ../../../ProjetsIT/go-payments/hugo"
  [[module.imports]]
    path = "github.com/CyrilGendarme/go-shop/hugo"

[outputs]
  home = ["HTML", "RSS", "Catalog"]   # Catalog = public/<lang>/catalog.json

[params.shop]                         # all optional, defaults in hugo/hugo.toml
  currency = "EUR"
  storageKey = "mysite-cart-v1"       # localStorage key, one per site
  paymentsEndpoint = "/payments"
  contactEndpoint = "/api/contact"
  cartKey = "cart"                    # translationKey of the cart page
  orderKey = "order"                  # translationKey of the order/return page
```

### Product front matter

Any page with `sku` and `price` is a product, whatever its section or layout.

```yaml
title: The Stool
sku: the-stool              # same in every language (it is the catalog key)
price: 59.90                # major units
currency: EUR               # optional, default params.shop.currency
images: [/img/stool-1.jpg, /img/stool-2.jpg]
options:                    # optional; values may be translated, both languages are accepted
  - name: Color
    values: [Black, White]
shopCategories: [furniture] # optional, used by shop/products.html
shipping: 4.90              # optional, used with Rules.PerProductShipping
disabled: false             # true = shown, not buyable (OutOfStock in JSON-LD)
translationKey: product-the-stool
```

Cart SKU sent by the browser: `<sku>|<option value>|…`, e.g. `the-stool|Black`.

Two plain pages per language: the cart (`translationKey: cart`) and the payment return page
(`translationKey: order`; the checkout sends the shopper back to it in their language).

### Partials

| Call | Gives |
|---|---|
| `partial "shop/head.html" .` in `<head>` | shop.css + product price meta tags |
| `partial "shop/script.html" .` before `</body>` | shop.js (once per page) |
| `partial "shop/products.html" (dict "category" "furniture" "limit" 8)` | product pages of the current language |
| `partial "shop/price.html" .Params.price` | localized price text (`59,90 €` / `€59.90`) |
| `partial "shop/gallery.html" .` | swipeable product images + thumbnails |
| `partial "shop/add-to-cart.html" .` | options, quantity, add button |
| `partial "shop/cart-link.html" .` | link to the cart with live item count |
| `partial "shop/cart.html" (dict "continueURL" $shopURL)` | cart lines + go-payments checkout |
| `partial "shop/order-status.html" .` | payment result, empties the cart when paid |
| `partial "shop/contact-form.html" (dict "email" site.Params.email)` | contact form posting to `/api/contact` |
| `partial "shop/schema-product.html" (dict "page" . "org" (dict "@id" "…#org"))` | JSON-LD Product+Offer dict to add to a `@graph` |
| `partial "shop/page.html" "cartKey"` | the cart (or order) page in the current language |

Look: `shop.css` is functional only. Restyle with the `--shop-*` CSS variables or the
`.shop-*` classes in the site CSS; override any partial by putting a file at the same path
(`layouts/_partials/shop/...`) in the site. Strings: `shop*` keys in `hugo/i18n`, overridable
in the site's i18n files; add a file for a new language.

### JavaScript

`window.ShopCart` = `{ items(), add(item), save(items), clear(), count(), total() }`, and a
`shop:cart` event on `document` after each change. Markup hooks: `data-shop-add`,
`data-shop-count`, `data-shop-cart`, `data-shop-order`, `data-shop-gallery`, `data-shop-contact`.

## 2. Go side

`go.mod` of the site (local development):

```
require (
    github.com/CyrilGendarme/go-payments v0.0.0
    github.com/CyrilGendarme/go-shop v0.0.0
)
replace (
    github.com/CyrilGendarme/go-payments => ../../ProjetsIT/go-payments
    github.com/CyrilGendarme/go-shop => ../../ProjetsIT/go-shop
)
```

`cmd/server/main.go`:

```go
s, err := shop.New(shop.Config{
    Name:      "My shop",
    Dir:       "public",
    Languages: []string{"fr", "en"},                       // first = default
    Rules:     catalog.Rules{Currency: "EUR", ShippingFlat: 490, FreeShippingFrom: 5000},
    Contact:   contact.FromEnv("My shop", "contact@example.com"),
    OnEvent: func(ctx context.Context, e payments.Event) error {
        // paid / refunded / failed: mark the order, send mails… (must be idempotent)
        return nil
    },
})
if err != nil { log.Fatal(err) }
log.Fatal(shop.ListenAndServe(":8080", s.Handler))
```

Or with no Go code at all: `go run github.com/CyrilGendarme/go-shop/cmd/shop-server -dir public -langs fr,en -name "My shop"`.

`s.Catalog.Reload()` re-reads catalog.json after a new Hugo build without restarting.

### Environment

| Variable | Used by |
|---|---|
| `STRIPE_SECRET_KEY`, `STRIPE_PUBLISHABLE_KEY`, `STRIPE_WEBHOOK_SECRET`, `PAYPAL_CLIENT_ID`, `PAYPAL_CLIENT_SECRET`, `PAYPAL_ENV` | go-payments (see its README); with none set, payments are off and the rest runs |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASS`, `SMTP_FROM`, `CONTACT_TO` | contact form; without `SMTP_HOST` messages are only logged |
| `ALLOWED_ORIGINS`, `ADDR` | cmd/shop-server |

## Tests

```
go vet ./... && go test ./...
```

## Sites using it

* galleryminimalist.com (`Desktop\sites\galleryminimalist-hugo`), FR + EN.
* Candidates: graphein-hugo (own `data/products.json` + `product:color:size` SKUs today),
  skinhead-apparel-hugo, belgae-hugo.
