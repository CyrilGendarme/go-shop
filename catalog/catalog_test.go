package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	payments "github.com/CyrilGendarme/go-payments"
)

func load(t *testing.T) *Catalog {
	dir := t.TempDir()
	write := func(lang, body string) {
		os.MkdirAll(filepath.Join(dir, lang), 0o755)
		os.WriteFile(filepath.Join(dir, lang, "catalog.json"), []byte(body), 0o644)
	}
	write("fr", `{"products":{"stool":{"name":"Le Tabouret","price_cents":5990,"currency":"EUR","options":[{"name":"Couleur","values":["Noir"]}]},"stand":{"name":"Le Support","price_cents":1490,"currency":"EUR"}}}`)
	write("en", `{"products":{"stool":{"name":"The Stool","price_cents":5990,"currency":"EUR","options":[{"name":"Color","values":["Black"]}]},"stand":{"name":"The Stand","price_cents":1490,"currency":"EUR"}}}`)
	c, err := Load(dir, "fr", "en")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func price(c *Catalog, r Rules, items ...payments.CartItem) (payments.Order, error) {
	return c.Pricer(r).Price(context.Background(), nil, payments.Cart{Items: items})
}

func TestPricer(t *testing.T) {
	c := load(t)
	o, err := price(c, Rules{}, payments.CartItem{SKU: "stool|Black", Quantity: 2}, payments.CartItem{SKU: "stool|Noir", Quantity: 1}, payments.CartItem{SKU: "stand", Quantity: 1})
	if err != nil {
		t.Fatal(err)
	}
	if o.ItemTotal() != 3*5990+1490 || o.Items[0].Name != "Le Tabouret (Noir)" {
		t.Fatalf("got %+v", o)
	}
	for _, sku := range []string{"stool", "stool|Pink", "nope", "stand|Black"} {
		if _, err := price(c, Rules{}, payments.CartItem{SKU: sku, Quantity: 1}); !errors.Is(err, payments.ErrInvalidOrder) {
			t.Errorf("%s: %v", sku, err)
		}
	}
	if _, err := price(c, Rules{}, payments.CartItem{SKU: "stand", Quantity: 100}); err == nil {
		t.Error("quantity 100 accepted")
	}
}

func TestShipping(t *testing.T) {
	c := load(t)
	o, _ := price(c, Rules{ShippingFlat: 490, FreeShippingFrom: 5000}, payments.CartItem{SKU: "stand", Quantity: 1})
	if o.Shipping != 490 {
		t.Fatalf("shipping %d", o.Shipping)
	}
	o, _ = price(c, Rules{ShippingFlat: 490, FreeShippingFrom: 5000}, payments.CartItem{SKU: "stool|Black", Quantity: 1})
	if o.Shipping != 0 {
		t.Fatalf("free shipping not applied: %d", o.Shipping)
	}
}

func TestVariantsAndQuote(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "en"), 0o755)
	os.WriteFile(filepath.Join(dir, "en", "catalog.json"), []byte(`{"currency":"EUR",
	 "shipping":{"countries":["BE","FR"],"methods":[
	   {"id":"standard","title":"Standard","price_cents":490,"free_from_cents":5000,"requires_address":true},
	   {"id":"express","title":"Express","price_cents":990,"per_item_cents":100,"countries":["BE"],"requires_address":true}]},
	 "products":{"tee":{"name":"Tee","price_cents":2900,"options":[{"name":"Size","values":["S","XL"]}],
	   "variants":[{"options":{"Size":"XL"},"price_cents":3200},{"options":{"Size":"S"},"disabled":true}]}}}`), 0o644)
	c, err := Load(dir, "en")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Item("en", "tee|S", 1, 99); err == nil {
		t.Error("disabled variant accepted")
	}
	q, err := c.Quote("en", []payments.CartItem{{SKU: "tee|XL", Quantity: 2}}, "BE", "express", Rules{})
	if err != nil {
		t.Fatal(err)
	}
	if q.SubtotalCents != 6400 || q.ShippingCents != 1090 || q.TotalCents != 7490 {
		t.Fatalf("quote %+v", q)
	}
	q, _ = c.Quote("en", []payments.CartItem{{SKU: "tee|XL", Quantity: 2}}, "FR", "standard", Rules{})
	if q.ShippingCents != 0 {
		t.Fatalf("free shipping: %d", q.ShippingCents)
	}
	if _, err := c.Quote("en", []payments.CartItem{{SKU: "tee|XL", Quantity: 1}}, "FR", "express", Rules{}); err == nil {
		t.Error("express to FR accepted")
	}
	if _, err := c.Quote("en", []payments.CartItem{{SKU: "tee|XL", Quantity: 1}}, "US", "standard", Rules{}); err == nil {
		t.Error("US accepted")
	}
}

// hugo --minify writes 1000 as 1e3 in catalog.json.
func TestLoadMinifiedNumbers(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "catalog.json"), []byte(`{"products":{"print":{"name":"Print","price_cents":1e3,"compare_at_cents":12e2,"currency":"EUR","variants":[{"options":{"Size":"A2"},"price_cents":2.5e3}]}},"shipping":{"methods":[{"id":"dhl","price_cents":1e3,"free_from_cents":1e4}]}}`), 0o644)
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := c.Product("print")
	if p.PriceCents != 1000 || p.CompareAtCents != 1200 || *p.Variants[0].PriceCents != 2500 {
		t.Fatalf("got %+v", p)
	}
	if m := c.File("").Shipping.Methods[0]; m.PriceCents != 1000 || m.FreeFromCents != 10000 {
		t.Fatalf("got %+v", m)
	}
}

// A site whose products are all drafts still starts; carts are refused.
func TestLoadNoProducts(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "catalog.json"), []byte(`{"products":{}}`), 0o644)
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := price(c, Rules{}, payments.CartItem{SKU: "x", Quantity: 1}); err == nil {
		t.Fatal("empty catalog priced a cart")
	}
}
