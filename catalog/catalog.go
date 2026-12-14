// Package catalog loads the price list that the Hugo side of go-shop writes
// (one catalog.json per language, see hugo/layouts/home.catalog.json) and turns it
// into a go-payments Pricer.
//
// SKUs sent by the browser are "<product>|<option value>|<option value>…": the
// product key is the product's front matter `sku`, the options are checked against
// the values declared in any language (so a French "Noir" and an English "Black"
// are both accepted).
package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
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

// Product is one entry of catalog.json.
type Product struct {
	Name       string   `json:"name"`
	PriceCents int64    `json:"price_cents"`
	Currency   string   `json:"currency"`
	URL        string   `json:"url"`
	Options    []Option `json:"options"`
	Shipping   int64    `json:"shipping_cents,omitempty"`
	Disabled   bool     `json:"disabled,omitempty"`
}

// File is the JSON document written by Hugo.
type File struct {
	Language string             `json:"language"`
	Currency string             `json:"currency"`
	Products map[string]Product `json:"products"`
}

// Rules are optional order-level settings applied by Pricer.
type Rules struct {
	Currency           string // default "EUR"
	Description        string // shown by the provider, e.g. the shop name
	MaxLines           int    // default 50
	MaxQuantity        int64  // per line, default 99
	ShippingFlat       int64  // minor units added when the item total is below FreeShippingFrom
	FreeShippingFrom   int64  // minor units; 0 = shipping always charged (if ShippingFlat > 0)
	PerProductShipping bool   // add Product.Shipping × quantity instead of ShippingFlat
}

// Catalog is safe for concurrent use; Reload swaps it atomically.
type Catalog struct {
	mu       sync.RWMutex
	products map[string]Product
	values   map[string][]map[string]bool
	dir      string
	langs    []string
}

// Load reads <dir>/<lang>/catalog.json for each language. The first language
// gives the product names shown to the payment provider.
func Load(dir string, langs ...string) (*Catalog, error) {
	c := &Catalog{dir: dir, langs: langs}
	return c, c.Reload()
}

// Reload re-reads the files (call it after a new Hugo build).
func (c *Catalog) Reload() error {
	products := map[string]Product{}
	values := map[string][]map[string]bool{}
	if len(c.langs) == 0 {
		c.langs = []string{""}
	}
	for _, lang := range c.langs {
		b, err := os.ReadFile(filepath.Join(c.dir, lang, "catalog.json"))
		if err != nil {
			return err
		}
		var f File
		if err := json.Unmarshal(b, &f); err != nil {
			return fmt.Errorf("%s: %w", lang, err)
		}
		for sku, p := range f.Products {
			if _, ok := products[sku]; !ok {
				products[sku] = p
			}
			for i, o := range p.Options {
				for len(values[sku]) <= i {
					values[sku] = append(values[sku], map[string]bool{})
				}
				for _, v := range o.Values {
					values[sku][i][v] = true
				}
			}
		}
	}
	if len(products) == 0 {
		return errors.New("catalog: no products")
	}
	c.mu.Lock()
	c.products, c.values = products, values
	c.mu.Unlock()
	return nil
}

// Len returns the number of products.
func (c *Catalog) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.products)
}

// Product returns a product by key.
func (c *Catalog) Product(key string) (Product, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	p, ok := c.products[key]
	return p, ok
}

// Line validates one cart SKU and returns the priced line.
func (c *Catalog) Line(sku string, qty int64, maxQty int64) (payments.LineItem, Product, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	parts := strings.Split(sku, Sep)
	p, ok := c.products[parts[0]]
	if !ok || p.Disabled {
		return payments.LineItem{}, p, fmt.Errorf("%w: unknown product %q", payments.ErrInvalidOrder, parts[0])
	}
	if qty < 1 || qty > maxQty {
		return payments.LineItem{}, p, fmt.Errorf("%w: bad quantity for %q", payments.ErrInvalidOrder, parts[0])
	}
	opts := parts[1:]
	allowed := c.values[parts[0]]
	if len(opts) != len(allowed) {
		return payments.LineItem{}, p, fmt.Errorf("%w: %q needs %d option(s)", payments.ErrInvalidOrder, parts[0], len(allowed))
	}
	for i, v := range opts {
		if !allowed[i][v] {
			return payments.LineItem{}, p, fmt.Errorf("%w: option %q not available for %q", payments.ErrInvalidOrder, v, parts[0])
		}
	}
	name := p.Name
	if len(opts) > 0 {
		name += " (" + strings.Join(opts, " / ") + ")"
	}
	return payments.LineItem{SKU: sku, Name: name, Quantity: qty, UnitAmount: p.PriceCents}, p, nil
}

// Pricer prices carts from the catalog; the browser only ever sends SKUs and quantities.
func (c *Catalog) Pricer(r Rules) payments.Pricer {
	if r.Currency == "" {
		r.Currency = "EUR"
	}
	if r.MaxLines == 0 {
		r.MaxLines = 50
	}
	if r.MaxQuantity == 0 {
		r.MaxQuantity = 99
	}
	return payments.PricerFunc(func(_ context.Context, _ *http.Request, cart payments.Cart) (payments.Order, error) {
		o := payments.Order{Currency: r.Currency, Description: r.Description, Email: cart.Email}
		if len(cart.Items) == 0 || len(cart.Items) > r.MaxLines {
			return o, fmt.Errorf("%w: empty or too large cart", payments.ErrInvalidOrder)
		}
		var perProduct int64
		for _, it := range cart.Items {
			line, p, err := c.Line(it.SKU, it.Quantity, r.MaxQuantity)
			if err != nil {
				return o, err
			}
			if p.Currency != "" && !strings.EqualFold(p.Currency, r.Currency) {
				return o, fmt.Errorf("%w: %q is priced in %s", payments.ErrInvalidOrder, it.SKU, p.Currency)
			}
			perProduct += p.Shipping * it.Quantity
			o.Items = append(o.Items, line)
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
