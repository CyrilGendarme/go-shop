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
	if o.ItemTotal() != 3*5990+1490 || o.Items[0].Name != "Le Tabouret (Black)" {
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
