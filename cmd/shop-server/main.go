// Command shop-server serves any Hugo site built with the go-shop Hugo module.
//
//	hugo --gc --minify
//	go run github.com/CyrilGendarme/go-shop/cmd/shop-server -dir public -langs fr,en
//
// Environment: STRIPE_*, PAYPAL_* (go-payments), SMTP_*, CONTACT_TO, ORDERS_DIR,
// SHOP_ADMIN_TOKEN, ALLOWED_ORIGINS, ADDR, and for order management
// SHOP_ADMIN_PASSWORD (admin panel at /admin), SHOP_API_KEYS (order API),
// SHOP_DATA_DIR, SHOP_SECRET, SHOP_WEBHOOKS, SHOP_INVOICE_PREFIX, SHOP_LOW_STOCK,
// ALIEXPRESS_APP_KEY/SECRET, ALIEXPRESS_AUTO_PAY, SHOP_AUTO_FULFIL, and for the
// product editor SHOP_SITE_DIR, SHOP_BUILD_CMD, SHOP_CONTENT_GIT (see README). Shop name, email, currency and
// shipping come from shop.yaml through catalog.json.
// A site that needs its own order handling copies this file and sets OnPaid.
package main

import (
	"flag"
	"log"
	"os"
	"strings"

	shop "github.com/CyrilGendarme/go-shop"
	"github.com/CyrilGendarme/go-shop/contact"
)

func main() {
	dir := flag.String("dir", "public", "Hugo publishDir")
	addr := flag.String("addr", env("ADDR", ":8080"), "listen address")
	langs := flag.String("langs", "en", "comma-separated languages, default first")
	orders := flag.String("orders", env("ORDERS_DIR", "orders"), "order files directory")
	flag.Parse()

	s, err := shop.New(shop.Config{
		Dir:            *dir,
		Languages:      strings.Split(*langs, ","),
		OrdersDir:      *orders,
		Contact:        contact.FromEnv("", ""),
		AllowedOrigins: split(os.Getenv("ALLOWED_ORIGINS")),
	})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("%s: %d products, payments=%v, listening on %s", s.Catalog.Info().Name, s.Catalog.Len(), s.Payments, *addr)
	log.Fatal(shop.ListenAndServe(*addr, s.Handler))
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
