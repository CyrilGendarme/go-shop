package shop

import (
	"context"
	"crypto/subtle"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	payments "github.com/CyrilGendarme/go-payments"
	"github.com/CyrilGendarme/go-shop/coupons"
	"github.com/CyrilGendarme/go-shop/orders"
	"github.com/CyrilGendarme/go-shop/supplier"
	"github.com/CyrilGendarme/go-shop/webhooks"
)

// Admin API (<prefix>/admin/…, admin token or panel session) and order API
// (<prefix>/v1/…, SHOP_API_KEYS). Both share the routes of manage; the order API
// only reaches orders, products and stock. See README "Order management".

const sessionCookie = "goshop_admin"

var loginLimit = newLimiter(10, 15*time.Minute)

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return r.Header.Get("X-API-Key")
}

func eq(a, b string) bool { return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// adminAuth returns the author name of an authenticated admin request.
func (s *Shop) adminAuth(r *http.Request) (string, bool) {
	if t := bearer(r); t != "" {
		return "admin-token", eq(t, s.cfg.AdminToken)
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return "", false
	}
	v, ok := s.verify(c.Value)
	if !ok || !strings.HasPrefix(v, "admin:") {
		return "", false
	}
	// Cookie sessions: state-changing calls need the custom header (CSRF).
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Shop-Admin") != "1" {
		return "", false
	}
	return strings.TrimPrefix(v, "admin:"), true
}

func (s *Shop) adminEnabled() bool { return s.cfg.AdminToken != "" || s.cfg.AdminPassword != "" }

func secure(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// handleAdminAPI serves <prefix>/admin/….
func (s *Shop) handleAdminAPI(w http.ResponseWriter, r *http.Request) {
	if !s.adminEnabled() {
		writeErr(w, http.StatusNotFound, "admin disabled: set SHOP_ADMIN_PASSWORD or SHOP_ADMIN_TOKEN")
		return
	}
	switch r.URL.Path {
	case "/login":
		s.handleLogin(w, r)
		return
	case "/logout":
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteStrictMode})
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	case "/aliexpress/callback":
		s.handleAliExpressCallback(w, r)
		return
	}
	who, ok := s.adminAuth(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	s.manage(w, r, who, true)
}

func (s *Shop) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
		Name     string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !loginLimit.allow(clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts, wait 15 minutes")
		return
	}
	if !eq(in.Password, s.cfg.AdminPassword) && !eq(in.Password, s.cfg.AdminToken) {
		time.Sleep(500 * time.Millisecond)
		writeErr(w, http.StatusUnauthorized, "wrong password")
		return
	}
	name := oneLine(in.Name, 40)
	if name == "" {
		name = "admin"
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: s.sign("admin:"+name, 12*time.Hour), Path: "/", MaxAge: 12 * 3600,
		HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteStrictMode})
	writeJSON(w, http.StatusOK, map[string]string{"name": name})
}

// handleAPI serves <prefix>/v1/… for other systems (SHOP_API_KEYS).
func (s *Shop) handleAPI(w http.ResponseWriter, r *http.Request) {
	key := bearer(r)
	ok := false
	for _, k := range s.cfg.APIKeys {
		ok = ok || eq(key, k)
	}
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized: send Authorization: Bearer <SHOP_API_KEYS key>")
		return
	}
	s.manage(w, r, "api", false)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusUnprocessableEntity
	if err == orders.ErrNotFound {
		code = http.StatusNotFound
	}
	writeErr(w, code, err.Error())
}

func parseQuery(v url.Values) orders.Query {
	q := orders.Query{Search: v.Get("q"), Email: v.Get("email"), Tag: v.Get("tag"), Supplier: v.Get("supplier"), Drafts: v.Get("drafts") == "1"}
	for _, st := range strings.Split(v.Get("status"), ",") {
		if st != "" {
			q.Status = append(q.Status, orders.Status(st))
		}
	}
	if t, err := time.Parse("2006-01-02", v.Get("from")); err == nil {
		q.From = t
	}
	if t, err := time.Parse("2006-01-02", v.Get("to")); err == nil {
		q.To = t.AddDate(0, 0, 1)
	}
	q.Offset, _ = strconv.Atoi(v.Get("offset"))
	q.Limit, _ = strconv.Atoi(v.Get("limit"))
	if q.Limit == 0 {
		q.Limit = 50
	}
	if q.Limit > 1000 {
		q.Limit = 1000
	}
	return q
}

// manage routes the shared admin / API calls. full = admin panel (everything).
func (s *Shop) manage(w http.ResponseWriter, r *http.Request, who string, full bool) {
	ctx := r.Context()
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	m := r.Method
	route := parts[0]
	switch {
	case route == "orders" && len(parts) == 1 && m == http.MethodGet:
		list, total, err := orders.Find(ctx, s.Orders, parseQuery(r.URL.Query()))
		if err != nil {
			fail(w, err)
			return
		}
		if list == nil {
			list = []*orders.Order{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"orders": list, "total": total})
	case route == "orders.csv" && full:
		s.exportCSV(w, r)
	case route == "orders" && len(parts) == 1 && m == http.MethodPost:
		var in NewOrder
		if !readJSON(w, r, &in) {
			return
		}
		src := "api"
		if full {
			src = "admin"
		}
		o, err := s.CreateOrder(ctx, in, src, who)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, s.withPayLink(o))
	case route == "orders" && len(parts) == 2 && parts[1] == "bulk" && m == http.MethodPost && full:
		var in struct {
			Refs   []string      `json:"refs"`
			Status orders.Status `json:"status"`
			Notify bool          `json:"notify"`
			Delete bool          `json:"delete"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		res := map[string]string{}
		for _, ref := range in.Refs {
			var err error
			if in.Delete {
				err = s.Delete(ctx, ref)
			} else {
				_, err = s.SetStatus(ctx, ref, in.Status, "bulk", in.Notify, who)
			}
			res[ref] = "ok"
			if err != nil {
				res[ref] = err.Error()
			}
		}
		writeJSON(w, http.StatusOK, res)
	case route == "orders" && len(parts) >= 2:
		s.manageOrder(w, r, parts[1], parts[2:], who, full)
	case route == "products" && m == http.MethodGet:
		writeJSON(w, http.StatusOK, s.productList(r.URL.Query().Get("lang")))
	case route == "stock" && len(parts) == 1 && m == http.MethodGet:
		list, err := s.Inventory.List()
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	case route == "stock" && len(parts) == 2 && parts[1] == "history":
		h, _ := s.Inventory.History(r.URL.Query().Get("sku"), 200)
		writeJSON(w, http.StatusOK, h)
	case route == "stock" && len(parts) >= 2 && (m == http.MethodPost || m == http.MethodPut):
		sku, _ := url.PathUnescape(strings.Join(parts[1:], "/"))
		var in struct {
			Quantity *int64 `json:"quantity"`
			Delta    int64  `json:"delta"`
			LowAt    int64  `json:"low_at"`
			Untrack  bool   `json:"untrack"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		var err error
		switch {
		case in.Untrack:
			err = s.Inventory.Set(sku, -1, 0, who)
		case in.Quantity != nil:
			err = s.Inventory.Set(sku, *in.Quantity, in.LowAt, who)
		default:
			cur, _ := s.Inventory.Available(sku)
			err = s.Inventory.Set(sku, cur+in.Delta, in.LowAt, who)
		}
		if err != nil {
			fail(w, err)
			return
		}
		q, tracked := s.Inventory.Available(sku)
		writeJSON(w, http.StatusOK, map[string]any{"sku": sku, "quantity": q, "tracked": tracked})
	case !full:
		writeErr(w, http.StatusNotFound, "not found")

	// ----- admin panel only -----
	case route == "me":
		writeJSON(w, http.StatusOK, map[string]any{"name": who, "shop": s.cfg.Name, "currency": s.Catalog.Currency(),
			"languages": s.Catalog.Languages(), "statuses": orders.Statuses, "events": webhooks.AllEvents,
			"suppliers": s.supplierNames(), "site": s.Catalog.Info().URL, "editor": s.Editor != nil})
	case route == "stats":
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		writeJSON(w, http.StatusOK, s.stats(ctx, days))
	case route == "customers":
		writeJSON(w, http.StatusOK, s.customers(ctx, r.URL.Query().Get("q")))
	case route == "coupons" && len(parts) == 1 && m == http.MethodGet:
		list, err := s.Coupons.List()
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	case route == "coupons" && len(parts) == 1 && m == http.MethodPost:
		var c coupons.Coupon
		if !readJSON(w, r, &c) {
			return
		}
		out, err := s.Coupons.Save(c)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	case route == "coupons" && len(parts) == 2 && m == http.MethodDelete:
		if err := s.Coupons.Delete(parts[1]); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case route == "suppliers":
		s.manageSuppliers(w, r, parts[1:], who)
	case route == "webhooks":
		s.manageWebhooks(w, r, parts[1:])
	case route == "site":
		s.manageSite(w, r, parts[1:], who)
	case route == "withdrawals":
		writeJSON(w, http.StatusOK, s.withdrawals())
	case route == "settings":
		writeJSON(w, http.StatusOK, s.settings())
	case route == "catalog" && len(parts) == 2 && parts[1] == "reload" && m == http.MethodPost:
		if err := s.Catalog.Reload(); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"products": s.Catalog.Len()})
	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}

// withPayLink adds the payment page link to an unpaid order (send it to the customer).
func (s *Shop) withPayLink(o *orders.Order) map[string]any {
	b, _ := json.Marshal(s.apiOrder(o))
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	delete(out, "token")
	if u := s.trackURL(o); u != "" {
		out["tracking_url"] = u
	}
	if u := s.invoiceURL(o); u != "" {
		out["invoice_url"] = u
	}
	return out
}

func (s *Shop) manageOrder(w http.ResponseWriter, r *http.Request, ref string, rest []string, who string, full bool) {
	ctx := r.Context()
	m := r.Method
	action := ""
	if len(rest) > 0 {
		action = rest[0]
	}
	var o *orders.Order
	var err error
	switch {
	case action == "" && m == http.MethodGet:
		o, err = s.Orders.Get(ctx, ref)
	case action == "" && (m == http.MethodPost || m == http.MethodPatch):
		var in EditOrder
		if !readJSON(w, r, &in) {
			return
		}
		if !full && in.Lines != nil {
			writeErr(w, http.StatusForbidden, "lines can only be edited in the admin panel")
			return
		}
		o, err = s.Edit(ctx, ref, in, who)
	case action == "" && m == http.MethodDelete && full:
		if err := s.Delete(ctx, ref); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	case action == "status" && m == http.MethodPost:
		var in struct {
			Status orders.Status `json:"status"`
			Note   string        `json:"note"`
			Notify bool          `json:"notify"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		o, err = s.SetStatus(ctx, ref, in.Status, in.Note, in.Notify, who)
	case action == "cancel" && m == http.MethodPost:
		var in struct {
			Note   string `json:"note"`
			Notify bool   `json:"notify"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		o, err = s.SetStatus(ctx, ref, orders.Canceled, in.Note, in.Notify, who)
	case action == "paid" && m == http.MethodPost:
		var in struct {
			Note string `json:"note"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		o, err = s.MarkPaid(ctx, ref, in.Note, who)
	case action == "shipments" && m == http.MethodPost:
		var in struct {
			orders.Shipment
			Notify bool `json:"notify"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		o, err = s.AddShipment(ctx, ref, in.Shipment, in.Notify, who)
	case action == "refund" && m == http.MethodPost:
		var in RefundRequest
		if !readJSON(w, r, &in) {
			return
		}
		o, err = s.Refund(ctx, ref, in, who)
	case action == "notes" && m == http.MethodPost:
		var in struct {
			Text string `json:"text"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		if strings.TrimSpace(in.Text) == "" {
			writeErr(w, http.StatusUnprocessableEntity, "empty note")
			return
		}
		o, err = s.Orders.Update(ctx, ref, func(o *orders.Order) error { o.AddNote(who, strings.TrimSpace(in.Text)); return nil })
	case action == "fulfil" && m == http.MethodPost:
		var in struct {
			Retry bool `json:"retry"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		_, ferr := s.Fulfil(ctx, ref, in.Retry)
		o, err = s.Orders.Get(ctx, ref)
		if err == nil && ferr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": ferr.Error(), "order": o})
			return
		}
	case action == "sync" && m == http.MethodPost:
		_, serr := s.syncOrder(ctx, ref)
		o, err = s.Orders.Get(ctx, ref)
		if err == nil && serr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": serr.Error(), "order": o})
			return
		}
	case action == "resend" && m == http.MethodPost && full:
		var in struct {
			Kind string `json:"kind"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		o, err = s.Orders.Get(ctx, ref)
		if err == nil {
			switch in.Kind {
			case "confirmation":
				s.sendOrderMails(o)
			case "shipped":
				s.sendStatusMail(o, mailShipped, o.Tracking())
			case "delivered":
				s.sendStatusMail(o, mailDelivered, nil)
			case "canceled":
				s.sendStatusMail(o, mailCanceled, nil)
			default:
				err = fmt.Errorf("kind: confirmation, shipped, delivered or canceled")
			}
			if err == nil {
				o, err = s.Orders.Update(ctx, ref, func(o *orders.Order) error { o.AddNote(who, "email sent: "+in.Kind); return nil })
			}
		}
	case action == "invoice" && m == http.MethodGet && full:
		o, err = s.Orders.Get(ctx, ref)
		if err == nil && o.InvoiceNumber == "" {
			if !o.Status.IsPaid() && o.Status != orders.Refunded {
				err = fmt.Errorf("no invoice: the order is not paid")
			} else {
				o, err = s.Orders.Update(ctx, ref, func(o *orders.Order) error { s.assignInvoice(o); return nil })
			}
		}
		if err == nil {
			s.writeInvoice(w, o)
			return
		}
	default:
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.withPayLink(o))
}

func (s *Shop) exportCSV(w http.ResponseWriter, r *http.Request) {
	q := parseQuery(r.URL.Query())
	q.Limit, q.Offset = 0, 0
	list, _, err := orders.Find(r.Context(), s.Orders, q)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="orders-%s.csv"`, time.Now().Format("2006-01-02")))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"reference", "created", "paid_at", "status", "email", "name", "company", "address", "postal_code", "city", "country", "phone",
		"items", "units", "subtotal", "shipping", "discount", "discount_code", "total", "refunded", "currency", "method", "provider", "payment_id",
		"invoice", "tracking", "supplier_orders", "source", "lang", "notes"})
	dec := func(c int64, cur string) string { return payments.FormatDecimal(c, cur) }
	for _, o := range list {
		var items, track, sup []string
		for _, l := range o.Lines {
			n := l.Name
			if l.Options != "" {
				n += " (" + l.Options + ")"
			}
			items = append(items, fmt.Sprintf("%d× %s [%s]", l.Quantity, n, l.SKU))
		}
		for _, sh := range o.Shipments {
			track = append(track, strings.TrimSpace(sh.Carrier+" "+sh.TrackingNumber))
		}
		for _, so := range o.Supplier {
			sup = append(sup, so.Supplier+":"+strings.Join(so.OrderIDs, "+")+":"+so.Status)
		}
		paid := ""
		if !o.PaidAt.IsZero() {
			paid = o.PaidAt.Format(time.RFC3339)
		}
		_ = cw.Write([]string{o.Reference, o.Created.Format(time.RFC3339), paid, string(o.Status), o.Email, o.Shipping.Name(), o.Shipping.Company,
			strings.TrimSpace(o.Shipping.Line1 + " " + o.Shipping.Line2), o.Shipping.PostalCode, o.Shipping.City, o.Shipping.Country, o.Shipping.Phone,
			strings.Join(items, "; "), strconv.FormatInt(o.Units(), 10), dec(o.SubtotalCents, o.Currency), dec(o.ShippingCents, o.Currency),
			dec(o.DiscountCents, o.Currency), o.DiscountCode, dec(o.TotalCents, o.Currency), dec(o.RefundedCents, o.Currency), o.Currency,
			o.MethodName, o.Provider, o.PaymentID, o.InvoiceNumber, strings.Join(track, "; "), strings.Join(sup, "; "), o.Source, o.Lang, o.Notes})
	}
	cw.Flush()
}

// productRow is a product (or variant) with its stock and supplier mapping.
type productRow struct {
	SKU        string            `json:"sku"`
	Product    string            `json:"product"`
	Name       string            `json:"name"`
	Options    string            `json:"options,omitempty"`
	PriceCents int64             `json:"price_cents"`
	URL        string            `json:"url,omitempty"`
	Image      string            `json:"image,omitempty"`
	Disabled   bool              `json:"disabled,omitempty"`
	Stock      *int64            `json:"stock"`
	StockKey   string            `json:"stock_key,omitempty"`
	Mapping    *supplier.Mapping `json:"mapping,omitempty"`
	Sold30     int64             `json:"sold_30d"`
}

func (s *Shop) productList(lang string) []productRow {
	sold := map[string]int64{}
	if list, _, err := orders.Find(context.Background(), s.Orders, orders.Query{From: time.Now().AddDate(0, 0, -30)}); err == nil {
		for _, o := range list {
			if o.Status.IsPaid() {
				for _, l := range o.Lines {
					sold[s.Catalog.Canonical(l.SKU)] += l.Quantity
				}
			}
		}
	}
	out := []productRow{}
	for key, p := range s.Catalog.Products(lang) {
		combos := [][]string{{}}
		for _, o := range p.Options {
			var next [][]string
			for _, c := range combos {
				for _, v := range o.Values {
					next = append(next, append(append([]string(nil), c...), v))
				}
			}
			combos = next
		}
		if len(combos) > 200 {
			combos = [][]string{{}}
		}
		for _, c := range combos {
			sku := strings.Join(append([]string{key}, c...), "|")
			if len(c) == 0 && len(p.Options) > 0 {
				sku = key
			}
			canon := s.Catalog.Canonical(sku)
			row := productRow{SKU: canon, Product: key, Name: p.Name, Options: strings.Join(c, " / "), PriceCents: p.PriceCents, URL: p.URL,
				Image: p.Image, Disabled: p.Disabled, Sold30: sold[canon]}
			if it, err := s.Catalog.Item(lang, sku, 1, 1); err == nil {
				row.PriceCents = it.UnitCents
				if it.Image != "" {
					row.Image = it.Image
				}
			} else if len(c) > 0 {
				row.Disabled = true
			}
			if q, tracked := s.Inventory.Available(canon); tracked {
				row.Stock = &q
				row.StockKey = s.Inventory.KeyFor(canon)
				if row.StockKey == "" {
					row.StockKey, _, _ = s.Catalog.Stock(canon)
				}
			}
			if mp, ok := s.Mappings.Find(canon); ok {
				row.Mapping = &mp
			}
			out = append(out, row)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SKU < out[j].SKU })
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Stats is the dashboard summary.
type Stats struct {
	Days          int              `json:"days"`
	Currency      string           `json:"currency"`
	RevenueCents  int64            `json:"revenue_cents"`
	RefundedCents int64            `json:"refunded_cents"`
	Orders        int              `json:"orders"`
	AverageCents  int64            `json:"average_cents"`
	CostCents     int64            `json:"supplier_cost_cents"`
	ByStatus      map[string]int   `json:"by_status"`
	ToShip        int              `json:"to_ship"`
	SupplierIssue int              `json:"supplier_issues"`
	Abandoned     int              `json:"abandoned"` // drafts in the period
	PerDay        []DayStat        `json:"per_day"`
	TopProducts   []TopProduct     `json:"top_products"`
	ByCountry     map[string]int64 `json:"by_country"`
	LowStock      []string         `json:"low_stock"`
}

// DayStat is one day of the dashboard chart.
type DayStat struct {
	Day          string `json:"day"`
	Orders       int    `json:"orders"`
	RevenueCents int64  `json:"revenue_cents"`
}

// TopProduct is a best seller.
type TopProduct struct {
	Name         string `json:"name"`
	Units        int64  `json:"units"`
	RevenueCents int64  `json:"revenue_cents"`
}

func (s *Shop) stats(ctx context.Context, days int) Stats {
	if days <= 0 || days > 730 {
		days = 30
	}
	from := time.Now().UTC().AddDate(0, 0, -days+1).Truncate(24 * time.Hour)
	st := Stats{Days: days, Currency: s.Catalog.Currency(), ByStatus: map[string]int{}, ByCountry: map[string]int64{}}
	all, _ := s.Orders.List(ctx)
	perDay := map[string]*DayStat{}
	for d := 0; d < days; d++ {
		k := from.AddDate(0, 0, d).Format("2006-01-02")
		perDay[k] = &DayStat{Day: k}
	}
	top := map[string]*TopProduct{}
	for _, o := range all {
		st.ByStatus[string(o.Status)]++
		if o.Status == orders.Paid || o.Status == orders.Processing {
			st.ToShip++
		}
		for _, so := range o.Supplier {
			if so.Status == supplier.Failed && o.Status.IsPaid() {
				st.SupplierIssue++
				break
			}
		}
		if o.Created.Before(from) {
			continue
		}
		if o.Status == orders.Draft {
			st.Abandoned++
			continue
		}
		if !o.Status.IsPaid() && o.Status != orders.Refunded {
			continue
		}
		st.Orders++
		st.RevenueCents += o.TotalCents
		st.RefundedCents += o.RefundedCents
		st.ByCountry[o.Shipping.Country] += o.TotalCents - o.RefundedCents
		for _, so := range o.Supplier {
			st.CostCents += so.CostCents
		}
		if d := perDay[o.Created.UTC().Format("2006-01-02")]; d != nil {
			d.Orders++
			d.RevenueCents += o.TotalCents - o.RefundedCents
		}
		for _, l := range o.Lines {
			t := top[l.Name]
			if t == nil {
				t = &TopProduct{Name: l.Name}
				top[l.Name] = t
			}
			t.Units += l.Quantity
			t.RevenueCents += l.UnitCents * l.Quantity
		}
	}
	if st.Orders > 0 {
		st.AverageCents = st.RevenueCents / int64(st.Orders)
	}
	for d := 0; d < days; d++ {
		st.PerDay = append(st.PerDay, *perDay[from.AddDate(0, 0, d).Format("2006-01-02")])
	}
	for _, t := range top {
		st.TopProducts = append(st.TopProducts, *t)
	}
	sort.Slice(st.TopProducts, func(i, j int) bool { return st.TopProducts[i].RevenueCents > st.TopProducts[j].RevenueCents })
	if len(st.TopProducts) > 10 {
		st.TopProducts = st.TopProducts[:10]
	}
	if list, err := s.Inventory.List(); err == nil {
		for _, e := range list {
			if e.Low {
				st.LowStock = append(st.LowStock, fmt.Sprintf("%s (%d)", e.SKU, e.Quantity))
			}
		}
	}
	return st
}

// Customer is a customer aggregated from the orders (by email).
type Customer struct {
	Email      string    `json:"email"`
	Name       string    `json:"name"`
	Country    string    `json:"country"`
	Phone      string    `json:"phone,omitempty"`
	Orders     int       `json:"orders"`
	SpentCents int64     `json:"spent_cents"`
	First      time.Time `json:"first_order"`
	Last       time.Time `json:"last_order"`
	Lang       string    `json:"lang"`
}

func (s *Shop) customers(ctx context.Context, search string) []Customer {
	all, _ := s.Orders.List(ctx)
	by := map[string]*Customer{}
	search = strings.ToLower(strings.TrimSpace(search))
	for _, o := range all {
		if o.Status == orders.Draft {
			continue
		}
		k := strings.ToLower(o.Email)
		c := by[k]
		if c == nil {
			c = &Customer{Email: o.Email, First: o.Created}
			by[k] = c
		}
		if o.Created.After(c.Last) {
			c.Last, c.Name, c.Country, c.Phone, c.Lang = o.Created, o.Shipping.Name(), o.Shipping.Country, o.Shipping.Phone, o.Lang
		}
		if o.Created.Before(c.First) {
			c.First = o.Created
		}
		if o.Status.IsPaid() || o.Status == orders.Refunded {
			c.Orders++
			c.SpentCents += o.TotalCents - o.RefundedCents
		}
	}
	out := []Customer{}
	for _, c := range by {
		if search == "" || strings.Contains(strings.ToLower(c.Email+" "+c.Name+" "+c.Country), search) {
			out = append(out, *c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Last.After(out[j].Last) })
	return out
}

func (s *Shop) withdrawals() []map[string]any {
	out := []map[string]any{}
	if s.withdrawDir == "" {
		return out
	}
	files, _ := filepath.Glob(filepath.Join(s.withdrawDir, "*.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	for i, f := range files {
		if i >= 200 {
			break
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var m map[string]any
		if json.Unmarshal(b, &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func (s *Shop) settings() map[string]any {
	info := s.Catalog.Info()
	ae := map[string]any{"configured": false}
	if c := s.aliExpress(); c != nil {
		ae["configured"], ae["token"] = true, c.Status()
	}
	_, smtp := os.LookupEnv("SMTP_HOST")
	return map[string]any{
		"shop": info, "currency": s.Catalog.Currency(), "languages": s.Catalog.Languages(), "products": s.Catalog.Len(),
		"payments":   map[string]bool{"enabled": s.Payments, "stripe": s.stripe != nil, "paypal": s.paypal != nil},
		"mail":       map[string]any{"smtp": smtp, "orders_to": firstNonEmpty(s.cfg.OrdersTo, info.Email)},
		"api":        map[string]any{"keys": len(s.cfg.APIKeys), "base": strings.TrimRight(info.URL, "/") + s.cfg.APIPrefix + "/v1"},
		"aliexpress": ae, "auto_fulfil": *s.cfg.AutoFulfil, "supplier_sync": s.cfg.SupplierSync.String(),
		"data_dir": s.dataDir, "invoice_prefix": s.cfg.InvoicePrefix, "low_stock_at": s.Inventory.DefaultLowAt,
		"webhooks": len(s.Webhooks.Endpoints()), "track_page": s.Catalog.File("").Pages["track"] != "",
	}
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func (s *Shop) manageSuppliers(w http.ResponseWriter, r *http.Request, parts []string, who string) {
	m := r.Method
	p := strings.Join(parts, "/")
	ae := s.aliExpress()
	switch {
	case len(parts) > 0 && parts[0] == "connections":
		s.manageConnections(w, r, parts[1:])
	case p == "tracking/sync" && m == http.MethodPost:
		n, err := s.SyncTracking(r.Context())
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"updated": n})
	case p == "mappings/bulk" && m == http.MethodPost:
		var in []supplier.Mapping
		if !readJSON(w, r, &in) {
			return
		}
		for _, x := range in {
			if err := s.saveMapping(x); err != nil {
				fail(w, err)
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]int{"saved": len(in)})
	case p == "mappings" && m == http.MethodGet:
		list, err := s.Mappings.List()
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	case p == "mappings" && m == http.MethodPost:
		var in supplier.Mapping
		if !readJSON(w, r, &in) {
			return
		}
		if err := s.saveMapping(in); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, in)
	case strings.HasPrefix(p, "mappings/") && m == http.MethodDelete:
		sku, _ := url.PathUnescape(strings.TrimPrefix(p, "mappings/"))
		if err := s.Mappings.Delete(sku); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case p == "sync" && m == http.MethodPost:
		n, err := s.SyncSuppliers(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"updated": n})
	case p == "aliexpress/connect":
		if ae == nil {
			writeErr(w, http.StatusNotFound, "save the AliExpress app key and secret first")
			return
		}
		cb := s.callbackURL(r)
		writeJSON(w, http.StatusOK, map[string]string{"url": ae.AuthorizeURL(cb, s.sign("aliexpress:"+who, 30*time.Minute)), "callback": cb})
	case p == "aliexpress/disconnect" && m == http.MethodPost:
		if ae != nil {
			_ = ae.Disconnect()
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}

// aliexpressID accepts a product id or a product URL (…/item/1005001234567890.html).
func aliexpressID(v string) string {
	v = strings.TrimSpace(v)
	if i := strings.Index(v, "/item/"); i >= 0 {
		v = v[i+6:]
	}
	if i := strings.IndexAny(v, ".?/"); i >= 0 {
		v = v[:i]
	}
	return v
}

func (s *Shop) callbackURL(r *http.Request) string {
	base := strings.TrimRight(s.Catalog.Info().URL, "/")
	if base == "" {
		scheme := "http"
		if secure(r) {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	return base + s.cfg.APIPrefix + "/admin/aliexpress/callback"
}

func (s *Shop) handleAliExpressCallback(w http.ResponseWriter, r *http.Request) {
	q, ae := r.URL.Query(), s.aliExpress()
	if v, ok := s.verify(q.Get("state")); !ok || !strings.HasPrefix(v, "aliexpress:") || ae == nil {
		http.Error(w, "invalid or expired request: start again from the admin panel", http.StatusBadRequest)
		return
	}
	if _, err := ae.Exchange(r.Context(), q.Get("code")); err != nil {
		http.Error(w, "AliExpress: "+err.Error(), http.StatusBadGateway)
		return
	}
	http.Redirect(w, r, s.cfg.AdminPath+"/#suppliers", http.StatusFound)
}

func (s *Shop) manageWebhooks(w http.ResponseWriter, r *http.Request, parts []string) {
	m := r.Method
	switch {
	case len(parts) == 0 && m == http.MethodGet:
		writeJSON(w, http.StatusOK, s.Webhooks.Endpoints())
	case len(parts) == 0 && m == http.MethodPost:
		var in webhooks.Endpoint
		if !readJSON(w, r, &in) {
			return
		}
		out, err := s.Webhooks.Save(in)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	case len(parts) == 1 && parts[0] == "log":
		writeJSON(w, http.StatusOK, s.Webhooks.Log(200))
	case len(parts) == 1 && m == http.MethodDelete:
		if err := s.Webhooks.Delete(parts[0]); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case len(parts) == 2 && parts[1] == "test" && m == http.MethodPost:
		writeJSON(w, http.StatusOK, s.Webhooks.Test(parts[0]))
	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}
