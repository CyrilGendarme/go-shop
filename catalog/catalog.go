// Package catalog loads what the Hugo side of go-shop writes in every language
// (public/<lang>/catalog.json, see hugo/layouts/home.catalog.json): products with
// their prices, options and variants, the shipping methods and the shop details
// from shop.yaml. It is the only price list the server trusts.
//
// Cart SKUs are "<product sku>|<option value>|<option value>…". Option values
// are accepted in any language of the site ("Noir" and "Black").
package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	payments "github.com/CyrilGendarme/go-payments"
)

// Sep separates the product key and its options in a cart SKU.
const Sep = "|"

// Option is a product option (Color, Size…) with its allowed values.
type Option struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

// Variant overrides price or availability for a combination of option values.
// Options not listed match any value.
type Variant struct {
	Options    map[string]string `json:"options"`
	PriceCents *int64            `json:"price_cents,omitempty"`
	Disabled   bool              `json:"disabled,omitempty"`
	Image      string            `json:"image,omitempty"`
	Stock      *int64            `json:"stock,omitempty"` // front-matter stock of this variant
}

// Product is one entry of catalog.json.
type Product struct {
	Name           string    `json:"name"`
	PriceCents     int64     `json:"price_cents"`
	CompareAtCents int64     `json:"compare_at_cents,omitempty"`
	Currency       string    `json:"currency"`
	URL            string    `json:"url"`
	Image          string    `json:"image,omitempty"`
	Options        []Option  `json:"options"`
	Variants       []Variant `json:"variants,omitempty"`
	Shipping       int64     `json:"shipping_cents,omitempty"` // extra shipping per unit
	// DeliveryProfile is the id of the shipping.profiles entry that prices its delivery
	// ("" = the price of the delivery method).
	DeliveryProfile string `json:"delivery_profile,omitempty"`
	Disabled        bool   `json:"disabled,omitempty"`
	Stock           *int64 `json:"stock,omitempty"` // front-matter stock (nil = not counted)
	SKU             string `json:"-"`
}

// Method is a delivery method from shop.yaml.
type Method struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	Description     string   `json:"description,omitempty"`
	PriceCents      int64    `json:"price_cents"`
	FreeFromCents   int64    `json:"free_from_cents,omitempty"` // 0 = never free
	PerItemCents    int64    `json:"per_item_cents,omitempty"`  // added per unit after the first
	Countries       []string `json:"countries,omitempty"`       // empty = every shipping country
	RequiresAddress bool     `json:"requires_address"`
}

// Shipping settings.
type Shipping struct {
	Countries []string  `json:"countries"` // ISO codes the shop ships to
	Methods   []Method  `json:"methods"`
	Profiles  []Profile `json:"profiles,omitempty"` // delivery prices per country, linked to products
}

// Info is the shop identity, used in emails and payment descriptions.
type Info struct {
	Name            string `json:"name"`
	URL             string `json:"url"`
	Email           string `json:"email"`
	LegalName       string `json:"legal_name,omitempty"`
	Address         string `json:"address,omitempty"`
	VAT             string `json:"vat,omitempty"`
	WithdrawalDays  int    `json:"withdrawal_days,omitempty"`
	ReferencePrefix string `json:"reference_prefix,omitempty"`
	VATNote         string `json:"vat_note,omitempty"` // "VAT included" or the exemption notice
}

// CheckoutRules are the checkout settings of shop.yaml.
type CheckoutRules struct {
	RequireTerms bool `json:"require_terms"`
	RequirePhone bool `json:"require_phone"`
}

// File is the JSON document written by Hugo for one language.
type File struct {
	Language string             `json:"language"`
	Currency string             `json:"currency"`
	Shop     Info               `json:"shop"`
	Shipping Shipping           `json:"shipping"`
	Pages    map[string]string  `json:"pages"`           // cart, delivery, payment, thanks… → absolute URL
	Texts    map[string]string  `json:"texts,omitempty"` // site strings the server needs (e.g. soon_button)
	Checkout CheckoutRules      `json:"checkout"`
	Products map[string]Product `json:"products"`
}

// Rules are order-level limits (and the legacy flat shipping of Pricer).
type Rules struct {
	Currency           string // default: catalog currency, else "EUR"
	Description        string // shown by the provider, e.g. the shop name
	MaxLines           int    // default 50
	MaxQuantity        int64  // per line, default 99
	ShippingFlat       int64  // Pricer only: minor units added below FreeShippingFrom
	FreeShippingFrom   int64  // Pricer only
	PerProductShipping bool   // Pricer only
}

func (r Rules) withDefaults(c *Catalog) Rules {
	if r.Currency == "" {
		r.Currency = c.Currency()
	}
	if r.MaxLines == 0 {
		r.MaxLines = 50
	}
	if r.MaxQuantity == 0 {
		r.MaxQuantity = 99
	}
	return r
}

// Catalog is safe for concurrent use; Reload swaps it atomically.
type Catalog struct {
	mu    sync.RWMutex
	files map[string]File
	dir   string
	langs []string
}

// Load reads <dir>/<lang>/catalog.json for each language (the first is the default;
// its file may also be <dir>/catalog.json when that language lives at the root).
func Load(dir string, langs ...string) (*Catalog, error) {
	if len(langs) == 0 {
		langs = []string{""}
	}
	c := &Catalog{dir: dir, langs: langs}
	return c, c.Reload()
}

// Reload re-reads the files (call it after a new Hugo build).
func (c *Catalog) Reload() error {
	files := map[string]File{}
	n := 0
	for i, lang := range c.langs {
		b, err := os.ReadFile(filepath.Join(c.dir, lang, "catalog.json"))
		if err != nil && i == 0 && os.IsNotExist(err) {
			// Default language served at the site root (defaultContentLanguageInSubdir = false).
			b, err = os.ReadFile(filepath.Join(c.dir, "catalog.json"))
		}
		if err != nil {
			return err
		}
		var f File
		if err := unmarshal(b, &f); err != nil {
			return fmt.Errorf("catalog %s: %w", lang, err)
		}
		files[lang] = f
		n += len(f.Products)
	}
	// No products (all drafts, or a site that sells nothing yet) is not an error:
	// the site is served and the pricer rejects every cart until products exist.
	c.mu.Lock()
	c.files = files
	c.mu.Unlock()
	return nil
}

// unmarshal decodes catalog.json. Minifiers may write integers in exponent form
// (hugo --minify turns 1000 into 1e3), which encoding/json refuses for int64
// fields, so whole numbers are rewritten as plain integers first.
func unmarshal(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var raw any
	if err := d.Decode(&raw); err != nil {
		return err
	}
	b, err := json.Marshal(plainInts(raw))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func plainInts(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = plainInts(e)
		}
	case []any:
		for i, e := range x {
			x[i] = plainInts(e)
		}
	case json.Number:
		if _, err := x.Int64(); err == nil {
			return x
		}
		if f, err := x.Float64(); err == nil && f == math.Trunc(f) && math.Abs(f) < 1<<53 {
			return json.Number(strconv.FormatInt(int64(f), 10))
		}
	}
	return v
}

// Languages returns the loaded languages, default first.
func (c *Catalog) Languages() []string { return c.langs }

// File returns the catalog of one language (the default one for an unknown lang).
func (c *Catalog) File(lang string) File {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if f, ok := c.files[lang]; ok {
		return f
	}
	return c.files[c.langs[0]]
}

// Lang returns lang if the site has it, else the default language.
func (c *Catalog) Lang(lang string) string {
	for _, l := range c.langs {
		if l == lang {
			return l
		}
	}
	return c.langs[0]
}

// Currency of the default language catalog ("EUR" if unset).
func (c *Catalog) Currency() string {
	if cur := c.File("").Currency; cur != "" {
		return strings.ToUpper(cur)
	}
	return "EUR"
}

// Info of the shop.
func (c *Catalog) Info() Info { return c.File("").Shop }

// Len returns the number of products (default language).
func (c *Catalog) Len() int { return len(c.File("").Products) }

// Product returns a product by key in the default language (any language as fallback).
func (c *Catalog) Product(key string) (Product, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, l := range c.langs {
		if p, ok := c.files[l].Products[key]; ok {
			return p, true
		}
	}
	return Product{}, false
}

// Item is a validated, priced cart line.
type Item struct {
	SKU       string
	Key       string // product sku
	Name      string // product name in the requested language
	Options   []string
	Quantity  int64
	UnitCents int64
	Product   Product
	Image     string
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{payments.ErrInvalidOrder}, a...)...)
}

// Item validates one cart SKU. lang chooses the language of the name; option
// values are accepted in any language.
func (c *Catalog) Item(lang, sku string, qty, maxQty int64) (Item, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	parts := strings.Split(sku, Sep)
	key, opts := parts[0], parts[1:]
	if qty < 1 || qty > maxQty {
		return Item{}, invalid("bad quantity for %q", key)
	}
	order := []string{c.Lang(lang)}
	for _, l := range c.langs {
		if l != order[0] {
			order = append(order, l)
		}
	}
	var lastErr error = invalid("unknown product %q", key)
	for _, l := range order {
		p, ok := c.files[l].Products[key]
		if !ok {
			continue
		}
		if p.Disabled {
			return Item{}, invalid("%q is not available", key)
		}
		if len(opts) != len(p.Options) {
			lastErr = invalid("%q needs %d option(s)", key, len(p.Options))
			continue
		}
		match := true
		for i, v := range opts {
			if !contains(p.Options[i].Values, v) {
				match = false
				break
			}
		}
		if !match {
			lastErr = invalid("option not available for %q", key)
			continue
		}
		it := Item{SKU: sku, Key: key, Name: p.Name, Options: opts, Quantity: qty, UnitCents: p.PriceCents, Product: p, Image: p.Image}
		for _, v := range p.Variants {
			if !v.matches(p.Options, opts) {
				continue
			}
			if v.Disabled {
				return Item{}, invalid("%q (%s) is not available", key, strings.Join(opts, " / "))
			}
			if v.PriceCents != nil {
				it.UnitCents = *v.PriceCents
			}
			if v.Image != "" {
				it.Image = v.Image
			}
			break
		}
		// Name in the requested language, if the product exists there.
		if l != order[0] {
			if lp, ok := c.files[order[0]].Products[key]; ok {
				it.Name, it.Product.URL = lp.Name, lp.URL
				it.Options = translate(p.Options, lp.Options, opts)
			}
		}
		return it, nil
	}
	return Item{}, lastErr
}

func (v Variant) matches(options []Option, values []string) bool {
	for i, o := range options {
		if want, ok := v.Options[o.Name]; ok && want != values[i] {
			return false
		}
	}
	return true
}

func translate(from, to []Option, values []string) []string {
	out := append([]string(nil), values...)
	for i, v := range values {
		if i >= len(from) || i >= len(to) {
			continue
		}
		for j, fv := range from[i].Values {
			if fv == v && j < len(to[i].Values) {
				out[i] = to[i].Values[j]
			}
		}
	}
	return out
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// Canonical returns a cart SKU with its option values in the default language
// ("tee|Noir|M" → "tee|Black|M"), the form used for stock and supplier mappings.
// An invalid SKU is returned unchanged.
func (c *Catalog) Canonical(sku string) string {
	it, err := c.Item("", sku, 1, 1)
	if err != nil {
		return sku
	}
	return strings.Join(append([]string{it.Key}, it.Options...), Sep)
}

// Stock returns the front-matter stock of a cart SKU: a variant's stock (key = the
// canonical cart SKU) or else the product's (key = product sku).
func (c *Catalog) Stock(sku string) (key string, quantity int64, ok bool) {
	parts := strings.Split(c.Canonical(sku), Sep)
	p, found := c.Product(parts[0])
	if !found {
		return "", 0, false
	}
	if len(parts)-1 == len(p.Options) {
		for _, v := range p.Variants {
			if v.Stock != nil && len(v.Options) > 0 && v.matches(p.Options, parts[1:]) {
				return strings.Join(parts, Sep), *v.Stock, true
			}
		}
	}
	if p.Stock != nil {
		return parts[0], *p.Stock, true
	}
	return "", 0, false
}

// Products returns the products of a language, keyed by product sku.
func (c *Catalog) Products(lang string) map[string]Product {
	f := c.File(lang)
	out := make(map[string]Product, len(f.Products))
	for k, p := range f.Products {
		p.SKU = k
		out[k] = p
	}
	return out
}

// Line validates one cart SKU and returns a go-payments line (default language).
func (c *Catalog) Line(sku string, qty int64, maxQty int64) (payments.LineItem, Product, error) {
	it, err := c.Item("", sku, qty, maxQty)
	if err != nil {
		return payments.LineItem{}, it.Product, err
	}
	return it.LineItem(), it.Product, nil
}

// LineItem converts to a go-payments line.
func (it Item) LineItem() payments.LineItem {
	name := it.Name
	if len(it.Options) > 0 {
		name += " (" + strings.Join(it.Options, " / ") + ")"
	}
	return payments.LineItem{SKU: it.SKU, Name: name, Quantity: it.Quantity, UnitAmount: it.UnitCents}
}

// Methods returns the delivery methods available for a country (all when country is "").
func (c *Catalog) Methods(lang, country string) []Method {
	f := c.File(lang)
	var out []Method
	for _, m := range f.Shipping.Methods {
		if country == "" || len(m.Countries) == 0 && (len(f.Shipping.Countries) == 0 || containsFold(f.Shipping.Countries, country)) || containsFold(m.Countries, country) {
			out = append(out, m)
		}
	}
	return out
}

func containsFold(list []string, v string) bool {
	for _, s := range list {
		if strings.EqualFold(s, v) {
			return true
		}
	}
	return false
}

// ShippingCost prices a method for an item total and unit count.
func (m Method) ShippingCost(itemTotal, units int64) int64 {
	if m.FreeFromCents > 0 && itemTotal >= m.FreeFromCents {
		return 0
	}
	cost := m.PriceCents
	if units > 1 {
		cost += m.PerItemCents * (units - 1)
	}
	return cost
}

// Quote is a fully priced cart with delivery.
type Quote struct {
	Lang          string
	Currency      string
	Items         []Item
	Method        Method
	SubtotalCents int64
	ShippingCents int64
	TotalCents    int64
}

// Quote prices items and the delivery method for a country.
// methodID may be empty when the shop has no shipping methods.
func (c *Catalog) Quote(lang string, items []payments.CartItem, country, methodID string, r Rules) (Quote, error) {
	r = r.withDefaults(c)
	lang = c.Lang(lang)
	q := Quote{Lang: lang, Currency: r.Currency}
	if len(items) == 0 || len(items) > r.MaxLines {
		return q, invalid("empty or too large cart")
	}
	for _, ci := range items {
		it, err := c.Item(lang, ci.SKU, ci.Quantity, r.MaxQuantity)
		if err != nil {
			return q, err
		}
		if it.Product.Currency != "" && !strings.EqualFold(it.Product.Currency, r.Currency) {
			return q, invalid("%q is priced in %s", ci.SKU, it.Product.Currency)
		}
		q.Items = append(q.Items, it)
		q.SubtotalCents += it.UnitCents * it.Quantity
	}
	if methods := c.File(lang).Shipping.Methods; len(methods) > 0 {
		var found bool
		priced, blocked := c.Delivery(lang, country, q.Items)
		for _, m := range priced {
			if m.ID == methodID {
				q.Method, q.ShippingCents, found = m.Method, m.CostCents, true
			}
		}
		if !found && len(blocked) > 0 {
			return q, fmt.Errorf("%w: %w: %s", payments.ErrInvalidOrder, ErrUndeliverable, strings.Join(blocked, ", "))
		}
		if !found {
			return q, invalid("delivery method %q is not available for %q", methodID, country)
		}
	}
	q.TotalCents = q.SubtotalCents + q.ShippingCents
	return q, nil
}

// Pricer prices plain carts (no delivery step) from the catalog, with the
// optional flat shipping of Rules. Shops with a delivery step use shop.New,
// which prices stored orders instead.
func (c *Catalog) Pricer(r Rules) payments.Pricer {
	return payments.PricerFunc(func(_ context.Context, _ *http.Request, cart payments.Cart) (payments.Order, error) {
		r := r.withDefaults(c)
		o := payments.Order{Currency: r.Currency, Description: r.Description, Email: cart.Email}
		if len(cart.Items) == 0 || len(cart.Items) > r.MaxLines {
			return o, invalid("empty or too large cart")
		}
		var perProduct int64
		for _, ci := range cart.Items {
			it, err := c.Item("", ci.SKU, ci.Quantity, r.MaxQuantity)
			if err != nil {
				return o, err
			}
			if it.Product.Currency != "" && !strings.EqualFold(it.Product.Currency, r.Currency) {
				return o, invalid("%q is priced in %s", ci.SKU, it.Product.Currency)
			}
			perProduct += it.Product.Shipping * ci.Quantity
			o.Items = append(o.Items, it.LineItem())
		}
		switch {
		case r.PerProductShipping:
			o.Shipping = perProduct
		case r.ShippingFlat > 0 && (r.FreeShippingFrom == 0 || o.ItemTotal() < r.FreeShippingFrom):
			o.Shipping = r.ShippingFlat
		}
		return o, nil
	})
}
