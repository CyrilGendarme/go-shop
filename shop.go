// Package shop wires a complete shop server for a multilingual Hugo site:
//
//	/payments/...   go-payments checkout, priced from the Hugo catalog (catalog package)
//	/api/contact    contact form (contact package)
//	/               static Hugo build with language redirect and 404s (site package)
//
// A site's main.go is then a few lines (see cmd/shop-server).
package shop

import (
	"context"
	"log"
	"net/http"
	"time"

	payments "github.com/CyrilGendarme/go-payments"
	"github.com/CyrilGendarme/go-payments/checkout"
	"github.com/CyrilGendarme/go-payments/paypal"
	"github.com/CyrilGendarme/go-payments/stripe"
	"github.com/CyrilGendarme/go-shop/catalog"
	"github.com/CyrilGendarme/go-shop/contact"
	"github.com/CyrilGendarme/go-shop/site"
)

// Config for New. Only Dir and Languages are required.
type Config struct {
	Name        string   // shop name, used in payment descriptions and contact subjects
	Dir         string   // Hugo publishDir
	Languages   []string // e.g. {"fr", "en"}; the first is the default
	DefaultLang string

	Rules catalog.Rules // currency, shipping…

	PaymentsPrefix string // default "/payments"
	ContactPath    string // default "/api/contact"; "-" disables
	Contact        contact.Config
	AllowedOrigins []string

	// Stripe / PayPal clients; nil means "read the environment" (STRIPE_*, PAYPAL_*).
	Stripe *stripe.Client
	PayPal *paypal.Client

	// Order hooks, passed to go-payments. OnEvent must be idempotent.
	OnOrderCreated func(ctx context.Context, provider, providerID string, o payments.Order) error
	OnEvent        payments.EventHandler

	Logger *log.Logger
}

// Shop is the assembled server.
type Shop struct {
	Handler  http.Handler
	Catalog  *catalog.Catalog
	Payments bool // false when no provider is configured
}

// New loads the catalog and builds the handler.
func New(cfg Config) (*Shop, error) {
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}
	if cfg.PaymentsPrefix == "" {
		cfg.PaymentsPrefix = "/payments"
	}
	if cfg.ContactPath == "" {
		cfg.ContactPath = "/api/contact"
	}
	if cfg.Rules.Description == "" {
		cfg.Rules.Description = cfg.Name
	}
	cat, err := catalog.Load(cfg.Dir, cfg.Languages...)
	if err != nil {
		return nil, err
	}
	s := &Shop{Catalog: cat}
	mux := http.NewServeMux()

	st, pp := cfg.Stripe, cfg.PayPal
	if st == nil {
		st = stripe.FromEnv()
	}
	if pp == nil {
		pp = paypal.FromEnv()
	}
	onCreated, onEvent := cfg.OnOrderCreated, cfg.OnEvent
	if onCreated == nil {
		onCreated = func(_ context.Context, provider, id string, o payments.Order) error {
			logger.Printf("order %s pending: %s %s %s %s", o.Reference, provider, id, payments.FormatDecimal(o.Total(), o.Currency), o.Currency)
			return nil
		}
	}
	if onEvent == nil {
		onEvent = func(_ context.Context, e payments.Event) error {
			logger.Printf("payment %s %s order=%s %s %s", e.Provider, e.Type, e.OrderReference, payments.FormatDecimal(e.Amount, e.Currency), e.Currency)
			return nil
		}
	}
	h, err := checkout.New(checkout.Config{
		Prefix: cfg.PaymentsPrefix, Pricer: cat.Pricer(cfg.Rules), Stripe: st, PayPal: pp,
		OnOrderCreated: onCreated, OnEvent: onEvent, AllowedOrigins: cfg.AllowedOrigins, Logger: logger,
	})
	if err != nil {
		logger.Printf("payments disabled: %v", err)
	} else {
		s.Payments = true
		mux.Handle(cfg.PaymentsPrefix+"/", h)
	}

	if cfg.ContactPath != "-" {
		cc := cfg.Contact
		if cc.SiteName == "" {
			cc.SiteName = cfg.Name
		}
		if cc.Logger == nil {
			cc.Logger = logger
		}
		mux.Handle(cfg.ContactPath, contact.Handler(cc))
	}
	mux.Handle("/", site.Handler(site.Config{Dir: cfg.Dir, Languages: cfg.Languages, DefaultLang: cfg.DefaultLang}))
	s.Handler = site.SecurityHeaders(mux)
	return s, nil
}

// ListenAndServe runs h with sane timeouts.
func ListenAndServe(addr string, h http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second}
	return srv.ListenAndServe()
}
