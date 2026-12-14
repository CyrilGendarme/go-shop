// Command shop-server serves any Hugo site built with the go-shop Hugo module.
//
//	hugo --gc --minify
//	go run github.com/CyrilGendarme/go-shop/cmd/shop-server -dir public -langs fr,en -name "My shop"
//
// Environment: STRIPE_*, PAYPAL_* (go-payments), SMTP_*, CONTACT_TO, ALLOWED_ORIGINS.
// A site that needs its own order handling copies this file and sets OnEvent.
package main

import (
	"flag"
	"log"
	"os"
	"strings"

	shop "github.com/CyrilGendarme/go-shop"
	"github.com/CyrilGendarme/go-shop/catalog"
	"github.com/CyrilGendarme/go-shop/contact"
)

func main() {
	dir := flag.String("dir", "public", "Hugo publishDir")
	addr := flag.String("addr", env("ADDR", ":8080"), "listen address")
	langs := flag.String("langs", "en", "comma-separated languages, default first")
	name := flag.String("name", "Shop", "shop name")
	email := flag.String("email", "", "contact address (CONTACT_TO overrides)")
	currency := flag.String("currency", "EUR", "currency")
	flag.Parse()

	s, err := shop.New(shop.Config{
		Name:           *name,
		Dir:            *dir,
		Languages:      strings.Split(*langs, ","),
		Rules:          catalog.Rules{Currency: *currency},
		Contact:        contact.FromEnv(*name, *email),
		AllowedOrigins: split(os.Getenv("ALLOWED_ORIGINS")),
	})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("%s: %d products, payments=%v, listening on %s", *name, s.Catalog.Len(), s.Payments, *addr)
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
