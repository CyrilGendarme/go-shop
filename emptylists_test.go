package shop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A new shop has no products, orders, webhooks…: every list of the admin panel
// must still be a JSON array, because the panel reads its length.
func TestAdminListsNeverNull(t *testing.T) {
	s, _ := mgmtShop(t, func(cfg *Config) {
		for _, lang := range cfg.Languages {
			f := filepath.Join(cfg.Dir, lang, "catalog.json")
			empty := `{"language":"` + lang + `","currency":"EUR","shop":{"name":"New Shop"},"products":{}}`
			if err := os.WriteFile(f, []byte(empty), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	})
	c := &client{t: t, h: s.Handler}
	if code, _, body := c.do("POST", "/api/shop/admin/login", `{"password":"secret-pass"}`); code != 200 {
		t.Fatalf("login %d %s", code, body)
	}
	for _, p := range []string{"products", "stock", "stock/history", "customers", "coupons", "webhooks", "webhooks/log", "withdrawals", "suppliers/mappings"} {
		if code, _, body := c.do("GET", "/api/shop/admin/"+p, ""); code != 200 || strings.TrimSpace(body) != "[]" {
			t.Errorf("%s: %d %s, want []", p, code, strings.TrimSpace(body))
		}
	}
}
