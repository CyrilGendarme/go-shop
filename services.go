package shop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/CyrilGendarme/go-shop/aliexpress"
	"github.com/CyrilGendarme/go-shop/coupons"
	"github.com/CyrilGendarme/go-shop/inventory"
	"github.com/CyrilGendarme/go-shop/orders"
	"github.com/CyrilGendarme/go-shop/supplier"
	"github.com/CyrilGendarme/go-shop/webhooks"
)

// setupServices opens the stores kept in DataDir and the suppliers.
func (s *Shop) setupServices() error {
	cfg := &s.cfg
	dir := cfg.DataDir
	if dir == "" {
		dir = os.Getenv("SHOP_DATA_DIR")
	}
	if dir == "" {
		dir = filepath.Join(env("ORDERS_DIR", ordersDir(cfg.OrdersDir)), "shop-data")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	s.dataDir = dir
	if cfg.AdminPassword == "" {
		cfg.AdminPassword = os.Getenv("SHOP_ADMIN_PASSWORD")
	}
	if cfg.AdminPath == "" {
		cfg.AdminPath = env("SHOP_ADMIN_PATH", "/admin")
	}
	cfg.AdminPath = "/" + strings.Trim(cfg.AdminPath, "/")
	if len(cfg.APIKeys) == 0 {
		for _, k := range strings.Split(os.Getenv("SHOP_API_KEYS"), ",") {
			if k = strings.TrimSpace(k); k != "" {
				cfg.APIKeys = append(cfg.APIKeys, k)
			}
		}
	}
	if cfg.AutoFulfil == nil {
		v := os.Getenv("SHOP_AUTO_FULFIL") != "0" && os.Getenv("SHOP_AUTO_FULFIL") != "false"
		cfg.AutoFulfil = &v
	}
	if cfg.SupplierSync == 0 {
		cfg.SupplierSync = 3 * time.Hour
		if d, err := time.ParseDuration(os.Getenv("SHOP_SUPPLIER_SYNC")); err == nil {
			cfg.SupplierSync = d
		}
	}
	if cfg.InvoicePrefix == "" {
		cfg.InvoicePrefix = env("SHOP_INVOICE_PREFIX", s.Catalog.Info().ReferencePrefix)
	}
	if cfg.InvoicePrefix == "" {
		cfg.InvoicePrefix = "INV"
	}

	secret := cfg.Secret
	if secret == "" {
		secret = os.Getenv("SHOP_SECRET")
	}
	if secret == "" {
		p := filepath.Join(dir, "secret")
		if b, err := os.ReadFile(p); err == nil && len(b) >= 32 {
			secret = strings.TrimSpace(string(b))
		} else {
			b := make([]byte, 32)
			_, _ = rand.Read(b)
			secret = hex.EncodeToString(b)
			if err := os.WriteFile(p, []byte(secret), 0o600); err != nil {
				return err
			}
		}
	}
	s.secret = []byte(secret)

	s.Inventory = inventory.Open(filepath.Join(dir, "stock.json"))
	s.Inventory.Fallback = s.Catalog.Stock
	if cfg.LowStockAt == 0 {
		if n, err := strconv.ParseInt(os.Getenv("SHOP_LOW_STOCK"), 10, 64); err == nil && n > 0 {
			cfg.LowStockAt = n
		}
	}
	if cfg.LowStockAt > 0 {
		s.Inventory.DefaultLowAt = cfg.LowStockAt
	}
	s.Coupons = coupons.Open(filepath.Join(dir, "coupons.json"))
	s.Webhooks = webhooks.FromEnv(filepath.Join(dir, "webhooks.json"), s.log)
	s.Mappings = supplier.OpenMappings(filepath.Join(dir, "suppliers.json"))
	s.invoices = &orders.Counter{Path: filepath.Join(dir, "counters.json")}

	s.suppliers = map[string]supplier.Supplier{}
	list := cfg.Suppliers
	if list == nil {
		if c := aliexpress.FromEnv(filepath.Join(dir, "aliexpress-token.json")); c != nil {
			s.AliExpress = c
			ae := supplier.NewAliExpress(c)
			ae.TryToPay = os.Getenv("ALIEXPRESS_AUTO_PAY") == "1" || os.Getenv("ALIEXPRESS_AUTO_PAY") == "true"
			ae.PayCurrency = env("ALIEXPRESS_PAY_CURRENCY", "USD")
			ae.Memo = os.Getenv("ALIEXPRESS_ORDER_MEMO")
			list = append(list, ae)
		}
	}
	s.setupEditor()
	for _, sp := range list {
		s.suppliers[sp.Name()] = sp
		if ae, ok := sp.(*supplier.AliExpress); ok && s.AliExpress == nil {
			s.AliExpress = ae.Client
		}
	}
	return nil
}

// routes registers the order-management endpoints.
func (s *Shop) routes(mux *http.ServeMux) {
	p := s.cfg.APIPrefix
	mux.HandleFunc(p+"/track", s.handleTrack)
	mux.HandleFunc(p+"/account/link", s.handleAccountLink)
	mux.HandleFunc(p+"/account/orders", s.handleAccountOrders)
	s.accountRoutes(mux)
	mux.HandleFunc(p+"/availability", s.handleAvailability)
	mux.HandleFunc(p+"/coupon", s.handleCoupon)
	mux.HandleFunc(p+"/invoice/", s.handleCustomerInvoice)
	mux.Handle(p+"/v1/", http.StripPrefix(p+"/v1", http.HandlerFunc(s.handleAPI)))
	mux.Handle(p+"/admin/", http.StripPrefix(p+"/admin", http.HandlerFunc(s.handleAdminAPI)))
	if s.cfg.AdminPath != "/-" {
		mux.Handle(s.cfg.AdminPath+"/", http.StripPrefix(s.cfg.AdminPath, s.adminUI()))
		mux.HandleFunc(s.cfg.AdminPath, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, s.cfg.AdminPath+"/", http.StatusMovedPermanently)
		})
	}
}

// startBackground starts the supplier sync loop.
func (s *Shop) startBackground() {
	if len(s.suppliers) == 0 || s.cfg.SupplierSync < 0 {
		return
	}
	go func() {
		time.Sleep(time.Minute)
		for {
			if n, err := s.SyncSuppliers(context.Background()); err != nil {
				s.log.Printf("shop: supplier sync: %v", err)
			} else if n > 0 {
				s.log.Printf("shop: supplier sync updated %d orders", n)
			}
			time.Sleep(s.cfg.SupplierSync)
		}
	}()
}

// stockLines returns the canonical SKUs and quantities of an order.
func (s *Shop) stockLines(o *orders.Order) []inventory.Line {
	var out []inventory.Line
	for _, l := range o.Lines {
		out = append(out, inventory.Line{SKU: s.Catalog.Canonical(l.SKU), Quantity: l.Quantity})
	}
	return out
}

// takeStock decrements the stock once for a paid order.
func (s *Shop) takeStock(o *orders.Order) {
	if o.StockTaken {
		return
	}
	low, err := s.Inventory.Adjust(s.stockLines(o), -1, "order "+o.Reference)
	if err != nil {
		s.log.Printf("shop: stock %s: %v", o.Reference, err)
		return
	}
	o.StockTaken = true
	if len(low) > 0 {
		s.lowStockAlert(low)
	}
}

// putBackStock re-adds the stock of a canceled or refunded order.
func (s *Shop) putBackStock(o *orders.Order, reason string) {
	if !o.StockTaken {
		return
	}
	if _, err := s.Inventory.Adjust(s.stockLines(o), +1, reason+" "+o.Reference); err != nil {
		s.log.Printf("shop: restock %s: %v", o.Reference, err)
		return
	}
	o.StockTaken = false
}

// afterPaid runs once per order when the payment succeeded: stock, coupon,
// invoice number, emails, webhook, suppliers, OnPaid.
func (s *Shop) afterPaid(ctx context.Context, ref string) {
	o, err := s.Orders.Update(ctx, ref, func(o *orders.Order) error {
		s.takeStock(o)
		if o.InvoiceNumber == "" {
			s.assignInvoice(o)
		}
		return nil
	})
	if err != nil {
		s.log.Printf("shop: after payment %s: %v", ref, err)
		return
	}
	if o.DiscountCode != "" {
		if err := s.Coupons.Redeem(o.DiscountCode, o.Email); err != nil && !errors.Is(err, coupons.ErrUnknown) {
			s.log.Printf("shop: coupon %s: %v", o.DiscountCode, err)
		}
	}
	s.sendOrderMails(o)
	s.Webhooks.Send(webhooks.OrderPaid, o.Reference, s.apiOrder(o))
	if *s.cfg.AutoFulfil && len(s.suppliers) > 0 {
		go func() {
			if _, err := s.Fulfil(context.Background(), o.Reference, false); err != nil {
				s.log.Printf("shop: supplier %s: %v", o.Reference, err)
			}
		}()
	}
	if s.cfg.OnPaid != nil {
		if err := s.cfg.OnPaid(ctx, o); err != nil {
			s.log.Printf("shop: OnPaid %s: %v", o.Reference, err)
		}
	}
}

func (s *Shop) assignInvoice(o *orders.Order) {
	now := time.Now().UTC()
	n, err := s.invoices.Next("invoice-" + strconv.Itoa(now.Year()))
	if err != nil {
		s.log.Printf("shop: invoice number %s: %v", o.Reference, err)
		return
	}
	o.InvoiceNumber = fmt.Sprintf("%s-%d-%05d", s.cfg.InvoicePrefix, now.Year(), n)
	o.InvoiceDate = now
}

// Fulfil places the supplier orders of a paid order: every mapped line that has no
// supplier order yet (retry = also lines whose last attempt failed). It returns the
// supplier orders placed or failed now.
func (s *Shop) Fulfil(ctx context.Context, ref string, retry bool) ([]orders.SupplierOrder, error) {
	o, err := s.Orders.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	if !o.Status.IsPaid() {
		return nil, fmt.Errorf("order %s is %s, not paid", ref, o.Status)
	}
	done := map[string]bool{}
	for _, so := range o.Supplier {
		if so.Status != supplier.Failed || !retry {
			for _, sku := range so.SKUs {
				done[sku] = true
			}
		}
	}
	groups := map[string][]supplier.Item{}
	for _, l := range o.Lines {
		if done[l.SKU] {
			continue
		}
		c := s.Catalog.Canonical(l.SKU)
		if m, ok := s.Mappings.Find(c); ok {
			groups[m.Supplier] = append(groups[m.Supplier], supplier.Item{Line: l, Canonical: c, Mapping: m})
		}
	}
	var out []orders.SupplierOrder
	var errs []string
	for name, items := range groups {
		sp, ok := s.suppliers[name]
		if !ok {
			errs = append(errs, "supplier "+name+" is not configured")
			continue
		}
		so, perr := sp.Place(ctx, o, items)
		if so.Supplier == "" {
			so.Supplier = name
		}
		out = append(out, so)
		if perr != nil {
			errs = append(errs, name+": "+perr.Error())
		}
		o, err = s.Orders.Update(ctx, ref, func(o *orders.Order) error {
			if retry {
				// Replace the failed attempt for these SKUs.
				kept := o.Supplier[:0]
				for _, old := range o.Supplier {
					if !(old.Status == supplier.Failed && old.Supplier == name) {
						kept = append(kept, old)
					}
				}
				o.Supplier = kept
			}
			o.Supplier = append(o.Supplier, so)
			if perr == nil {
				o.AddNote("system", fmt.Sprintf("ordered at %s: %s", name, strings.Join(so.OrderIDs, ", ")))
				if o.Status == orders.Paid {
					o.SetStatus(orders.Processing, "ordered at "+name)
				}
			} else {
				o.AddNote("system", fmt.Sprintf("%s order failed: %v", name, perr))
			}
			return nil
		})
		if err != nil {
			return out, err
		}
		if perr == nil {
			s.Webhooks.Send(webhooks.SupplierPlaced, ref, map[string]any{"order": s.apiOrder(o), "supplier_order": so})
		} else {
			s.Webhooks.Send(webhooks.SupplierFailed, ref, map[string]any{"order": s.apiOrder(o), "supplier_order": so})
			s.adminMail("Supplier order failed: "+ref, fmt.Sprintf("The %s order for %s could not be placed:\n\n%v\n\nOpen the order in the admin panel to fix it and retry.", name, ref, perr))
		}
	}
	if len(errs) > 0 {
		return out, errors.New(strings.Join(errs, "; "))
	}
	return out, nil
}

// SyncSuppliers refreshes open supplier orders: tracking numbers become shipments
// (the customer gets the "shipped" email), finished orders become delivered.
func (s *Shop) SyncSuppliers(ctx context.Context) (int, error) {
	list, err := s.Orders.List(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, o := range list {
		changed, err := s.syncOrder(ctx, o.Reference)
		if err != nil {
			s.log.Printf("shop: supplier sync %s: %v", o.Reference, err)
		}
		if changed {
			n++
		}
	}
	return n, nil
}

func (s *Shop) syncOrder(ctx context.Context, ref string) (bool, error) {
	o, err := s.Orders.Get(ctx, ref)
	if err != nil {
		return false, err
	}
	if !o.Status.IsPaid() {
		return false, nil
	}
	var updated []orders.SupplierOrder
	changed := false
	for _, so := range o.Supplier {
		sp, ok := s.suppliers[so.Supplier]
		if !ok || !supplier.Open(so) || len(so.OrderIDs) == 0 {
			updated = append(updated, so)
			continue
		}
		nso, err := sp.Refresh(ctx, so)
		if err != nil {
			return false, err
		}
		if nso.Status != so.Status || nso.TrackingNumber != so.TrackingNumber {
			changed = true
		}
		updated = append(updated, nso)
	}
	if !changed {
		return false, nil
	}
	var newShipments []orders.Shipment
	o, err = s.Orders.Update(ctx, ref, func(o *orders.Order) error {
		o.Supplier = updated
		allShipped, allDelivered := len(updated) > 0, len(updated) > 0
		for _, so := range updated {
			if so.TrackingNumber != "" && !hasTracking(o, so.TrackingNumber) {
				sh := orders.Shipment{ID: orders.NewToken()[:8], Carrier: so.Carrier, TrackingNumber: so.TrackingNumber,
					TrackingURL: TrackingURL(so.Carrier, so.TrackingNumber), SKUs: so.SKUs, Supplier: so.Supplier, Created: time.Now().UTC()}
				o.Shipments = append(o.Shipments, sh)
				newShipments = append(newShipments, sh)
			}
			allShipped = allShipped && (so.Status == supplier.Shipped || so.Status == supplier.Delivered)
			allDelivered = allDelivered && so.Status == supplier.Delivered
		}
		switch {
		case allDelivered && o.Status != orders.Delivered && mappedAll(s, o):
			o.DeliveredAt = time.Now().UTC()
			o.SetStatus(orders.Delivered, "delivered (supplier)")
		case allShipped && o.Status != orders.Shipped && o.Status != orders.Delivered && mappedAll(s, o):
			o.SetStatus(orders.Shipped, "shipped by the supplier")
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	for _, sh := range newShipments {
		s.sendStatusMail(o, mailShipped, &sh)
		s.Webhooks.Send(webhooks.OrderShipped, o.Reference, map[string]any{"order": s.apiOrder(o), "shipment": sh})
	}
	return true, nil
}

// mappedAll: every line of the order is handled by a supplier order.
func mappedAll(s *Shop, o *orders.Order) bool {
	have := map[string]bool{}
	for _, so := range o.Supplier {
		for _, sku := range so.SKUs {
			have[sku] = true
		}
	}
	for _, l := range o.Lines {
		if !have[l.SKU] {
			return false
		}
	}
	return true
}

func hasTracking(o *orders.Order, number string) bool {
	for _, sh := range o.Shipments {
		if sh.TrackingNumber == number {
			return true
		}
	}
	return false
}

// TrackingURL returns a tracking page for a carrier and number (17track when the
// carrier is unknown: it recognizes most numbers, including AliExpress/Cainiao).
func TrackingURL(carrier, number string) string {
	if number == "" {
		return ""
	}
	n := strings.TrimSpace(strings.SplitN(number, ",", 2)[0])
	c := strings.ToLower(carrier)
	switch {
	case strings.Contains(c, "dhl"):
		return "https://www.dhl.com/global-en/home/tracking/tracking-parcel.html?tracking-id=" + n
	case strings.Contains(c, "bpost"):
		return "https://track.bpost.cloud/btr/web/#/search?itemCode=" + n
	case strings.Contains(c, "postnl"):
		return "https://jouw.postnl.nl/track-and-trace/" + n
	case strings.Contains(c, "colissimo") || strings.Contains(c, "la poste"):
		return "https://www.laposte.fr/outils/suivre-vos-envois?code=" + n
	case strings.Contains(c, "ups"):
		return "https://www.ups.com/track?tracknum=" + n
	case strings.Contains(c, "gls"):
		return "https://gls-group.com/track/" + n
	case strings.Contains(c, "dpd"):
		return "https://tracking.dpd.de/status/en_US/parcel/" + n
	case strings.Contains(c, "fedex"):
		return "https://www.fedex.com/fedextrack/?trknbr=" + n
	case strings.Contains(c, "mondial"):
		return "https://www.mondialrelay.fr/suivi-de-colis/?numeroExpedition=" + n
	}
	return "https://t.17track.net/en#nums=" + n
}

// lowStockAlert emails the shop and sends the stock.low webhook.
func (s *Shop) lowStockAlert(skus []string) {
	var b strings.Builder
	for _, k := range skus {
		q, _ := s.Inventory.Available(k)
		fmt.Fprintf(&b, "  %s: %d left\n", k, q)
	}
	s.adminMail("Low stock", "These products reached their alert level:\n\n"+b.String()+"\nUpdate the stock in the admin panel.")
	s.Webhooks.Send(webhooks.StockLow, strings.Join(skus, ","), map[string]any{"skus": skus})
}
