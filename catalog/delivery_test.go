package catalog

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	payments "github.com/CyrilGendarme/go-payments"
)

func TestDeliveryProfiles(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "catalog.json"), []byte(`{"currency":"EUR","shipping":{"countries":["BE","FR","US"],
	 "methods":[{"id":"std","price_cents":1000,"free_from_cents":20000,"requires_address":true},{"id":"express","price_cents":1700,"countries":["BE"],"requires_address":true},
	   {"id":"pickup","price_cents":0,"countries":["BE"],"requires_address":false}],
	 "profiles":[{"id":"tee","prices":{"BE":500,"FR":800,"*":1500},"per_item_cents":100},
	   {"id":"print","prices":{"BE":2500,"FR":0},"free_from_cents":0}]},
	 "products":{"tee":{"name":"Tee","price_cents":3000,"delivery_profile":"tee"},"print":{"name":"Print","price_cents":9000,"delivery_profile":"print"},
	   "mug":{"name":"Mug","price_cents":1000},"old":{"name":"Old","price_cents":1000,"delivery_profile":"gone"},"heavy":{"name":"Heavy","price_cents":1000,"shipping_cents":300,"delivery_profile":"tee"}}}`), 0o644)
	c, err := Load(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	type line = payments.CartItem
	for _, x := range []struct {
		name, country, method string
		want                  int64 // -1 = not delivered
		items                 []line
	}{
		{"own price", "BE", "std", 500, []line{{SKU: "tee", Quantity: 1}}},
		{"other country", "US", "std", 1500, []line{{SKU: "tee", Quantity: 1}}},
		{"lower case country", "fr", "std", 800, []line{{SKU: "tee", Quantity: 1}}},
		{"per extra item", "BE", "std", 700, []line{{SKU: "tee", Quantity: 3}}},
		{"no profile", "US", "std", 1000, []line{{SKU: "mug", Quantity: 2}}},
		{"deleted profile", "US", "std", 1000, []line{{SKU: "old", Quantity: 1}}},
		{"express keeps its difference", "BE", "express", 1200, []line{{SKU: "tee", Quantity: 1}}},
		{"pickup is free", "BE", "pickup", 0, []line{{SKU: "print", Quantity: 1}}},
		{"free country", "FR", "std", 0, []line{{SKU: "print", Quantity: 1}}},
		{"highest once, any order", "BE", "std", 2500, []line{{SKU: "mug", Quantity: 1}, {SKU: "print", Quantity: 1}}},
		{"highest once plus the other's per item", "BE", "std", 2600, []line{{SKU: "print", Quantity: 1}, {SKU: "tee", Quantity: 1}}},
		{"free from the method's total", "BE", "std", 0, []line{{SKU: "tee", Quantity: 7}}},
		{"never free", "BE", "std", 2500, []line{{SKU: "print", Quantity: 3}}},
		{"extra per unit added", "BE", "std", 500 + 100 + 600, []line{{SKU: "heavy", Quantity: 2}}},
		{"not delivered", "US", "std", -1, []line{{SKU: "print", Quantity: 1}}},
		{"one of two not delivered", "US", "std", -1, []line{{SKU: "tee", Quantity: 1}, {SKU: "print", Quantity: 1}}},
	} {
		q, err := c.Quote("", x.items, x.country, x.method, Rules{})
		if x.want < 0 {
			if !errors.Is(err, ErrUndeliverable) || !errors.Is(err, payments.ErrInvalidOrder) {
				t.Errorf("%s: error %v", x.name, err)
			}
			continue
		}
		if err != nil || q.ShippingCents != x.want || q.TotalCents != q.SubtotalCents+x.want {
			t.Errorf("%s: got %d (%v), want %d", x.name, q.ShippingCents, err, x.want)
		}
	}
	if _, err := c.Quote("", []line{{SKU: "tee", Quantity: 1}}, "JP", "std", Rules{}); err == nil {
		t.Error("a country outside shipping.countries is accepted")
	}
}
