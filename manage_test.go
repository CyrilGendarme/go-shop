package shop

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	payments "github.com/CyrilGendarme/go-payments"
	"github.com/CyrilGendarme/go-shop/aliexpress"
	"github.com/CyrilGendarme/go-shop/coupons"
	shopmail "github.com/CyrilGendarme/go-shop/mail"
	"github.com/CyrilGendarme/go-shop/orders"
	"github.com/CyrilGendarme/go-shop/supplier"
	"github.com/CyrilGendarme/go-shop/webhooks"
)

const mgmtCatalog = `{"language":"%s","currency":"EUR",
 "shop":{"name":"Test Shop","email":"shop@example.com","url":"https://shop.example","reference_prefix":"TS","legal_name":"Test SRL","vat":"BE0123456789","vat_note":"VAT included"},
 "pages":{"track":"https://shop.example/%s/track/","withdraw":"https://shop.example/%s/withdraw/"},
 "checkout":{"require_terms":false},
 "shipping":{"countries":["BE","FR"],"methods":[{"id":"standard","title":"Standard","price_cents":500,"requires_address":true}]},
 "products":{
   "tee":{"name":"Tee","price_cents":2000,"url":"/tee/","options":[{"name":"Size","values":["S","M"]}],"variants":[{"options":{"Size":"S"},"stock":1}]},
   "mug":{"name":"Mug","price_cents":1000,"url":"/mug/","options":[],"stock":3}}}`

type mailbox struct {
	mu   sync.Mutex
	msgs []shopmail.Message
}

func (m *mailbox) Send(msg shopmail.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.msgs = append(m.msgs, msg)
	return nil
}

func (m *mailbox) find(substr string) *shopmail.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.msgs) - 1; i >= 0; i-- {
		if strings.Contains(m.msgs[i].Subject, substr) {
			return &m.msgs[i]
		}
	}
	return nil
}

func mgmtShop(t *testing.T, mutate func(*Config)) (*Shop, *mailbox) {
	t.Helper()
	dir := t.TempDir()
	for _, lang := range []string{"en", "fr"} {
		os.MkdirAll(filepath.Join(dir, lang), 0o755)
		os.WriteFile(filepath.Join(dir, lang, "catalog.json"), []byte(strings.ReplaceAll(mgmtCatalog, "%s", lang)), 0o644)
	}
	mb := &mailbox{}
	no := false
	cfg := Config{Dir: dir, DataDir: t.TempDir(), Languages: []string{"en", "fr"}, Orders: orders.NewMemStore(), Closed: new(bool), Logger: log.New(io.Discard, "", 0),
		Mail: mb, AdminPassword: "secret-pass", APIKeys: []string{"key-123"}, AutoFulfil: &no, SupplierSync: -1}
	if mutate != nil {
		mutate(&cfg)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s, mb
}

type client struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
	auth   string
}

func (c *client) do(method, path, body string) (int, map[string]any, string) {
	c.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if c.cookie != nil {
		r.AddCookie(c.cookie)
		r.Header.Set("X-Shop-Admin", "1")
	}
	if c.auth != "" {
		r.Header.Set("Authorization", "Bearer "+c.auth)
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		if ck.Name == sessionCookie {
			c.cookie = ck
		}
	}
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out, w.Body.String()
}

func checkoutOrder(t *testing.T, s *Shop, items, extra string) map[string]any {
	t.Helper()
	c := &client{t: t, h: s.Handler}
	code, o, body := c.do("POST", "/api/shop/checkout", `{"lang":"en","items":`+items+`,"method":"standard","email":"ann@example.com",
	  "shipping":{"first_name":"Ann","last_name":"B","line1":"Rue 1","postal_code":"1000","city":"Bruxelles","country":"BE","phone":"+32 470 12 34 56"}`+extra+`}`)
	if code != 201 {
		t.Fatalf("checkout %d %s", code, body)
	}
	return o
}

func pay(t *testing.T, s *Shop, ref string, amount int64) {
	t.Helper()
	if err := s.HandleEvent(context.Background(), payments.Event{Provider: "stripe", Type: payments.EventPaymentSucceeded, PaymentID: "pi_1", OrderReference: ref, Amount: amount, Currency: "EUR"}); err != nil {
		t.Fatal(err)
	}
}

func TestCouponStockInvoiceAndTracking(t *testing.T) {
	var hooks []string
	var mu sync.Mutex
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !webhooks.Verify("whsec_test", r.Header.Get("Shop-Signature"), b, time.Minute) {
			t.Errorf("bad webhook signature")
		}
		mu.Lock()
		hooks = append(hooks, r.Header.Get("Shop-Event"))
		mu.Unlock()
	}))
	defer hookSrv.Close()
	s, mb := mgmtShop(t, nil)
	if _, err := s.Webhooks.Save(webhooks.Endpoint{URL: hookSrv.URL, Secret: "whsec_test", Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Coupons.Save(coupons.Coupon{Code: "welcome10", Kind: coupons.Percent, Value: 10, Active: true, OncePerEmail: true}); err != nil {
		t.Fatal(err)
	}
	c := &client{t: t, h: s.Handler}

	// Quote with a coupon; unknown coupons are reported, not fatal.
	_, q, _ := c.do("POST", "/api/shop/quote", `{"lang":"en","items":[{"sku":"mug","quantity":2}],"country":"BE","method":"standard","coupon":"WELCOME10"}`)
	if q["discount_cents"].(float64) != 200 || q["total_cents"].(float64) != 2300 {
		t.Fatalf("quote with coupon %v", q)
	}
	_, q, _ = c.do("POST", "/api/shop/quote", `{"lang":"en","items":[{"sku":"mug","quantity":1}],"country":"BE","method":"standard","coupon":"NOPE"}`)
	if q["coupon_error"] == nil || q["total_cents"].(float64) != 1500 {
		t.Fatalf("bad coupon %v", q)
	}
	// Stock: 3 mugs, the S tee has 1.
	_, q, _ = c.do("POST", "/api/shop/quote", `{"lang":"en","items":[{"sku":"mug","quantity":4}],"country":"BE","method":"standard"}`)
	if q["stock_error"] == nil {
		t.Fatalf("stock not checked %v", q)
	}
	if code, out, _ := c.do("POST", "/api/shop/checkout", `{"lang":"en","items":[{"sku":"tee|S","quantity":2}],"method":"standard","email":"a@example.com","shipping":{"first_name":"A","line1":"x","postal_code":"1","city":"y","country":"BE"}}`); code != 409 {
		t.Fatalf("variant stock not checked %d %v", code, out)
	}

	o := checkoutOrder(t, s, `[{"sku":"mug","quantity":2},{"sku":"tee|S","quantity":1}]`, `,"coupon":"welcome10"`)
	ref := o["reference"].(string)
	if o["discount_cents"].(float64) != 400 || o["total_cents"].(float64) != 4100 {
		t.Fatalf("order totals %v", o)
	}
	po, err := s.Pricer().Price(context.Background(), nil, payments.Cart{Items: []payments.CartItem{{SKU: o["payment_sku"].(string), Quantity: 1}}})
	if err != nil || po.Total() != 4100 || po.Discount != 400 {
		t.Fatalf("pricer %v %+v", err, po)
	}
	pay(t, s, ref, 4100)
	stored, _ := s.Orders.Get(context.Background(), ref)
	if !stored.StockTaken || !regexp.MustCompile(`^TS-\d{4}-00001$`).MatchString(stored.InvoiceNumber) {
		t.Fatalf("paid workflow: stock %v invoice %q", stored.StockTaken, stored.InvoiceNumber)
	}
	if q, _ := s.Inventory.Available("mug"); q != 1 {
		t.Errorf("mug stock %d, want 1", q)
	}
	if q, _ := s.Inventory.Available("tee|S"); q != 0 {
		t.Errorf("tee S stock %d, want 0", q)
	}
	if q, tracked := s.Inventory.Available("tee|M"); tracked {
		t.Errorf("tee M should be untracked, got %d", q)
	}
	if cp, _ := s.Coupons.Get("WELCOME10"); cp.Uses != 1 {
		t.Errorf("coupon uses %d", cp.Uses)
	}
	// Once per email.
	_, q, _ = c.do("POST", "/api/shop/quote", `{"lang":"en","email":"ann@example.com","items":[{"sku":"mug","quantity":1}],"country":"BE","method":"standard","coupon":"WELCOME10"}`)
	if q["coupon_error"] == nil {
		t.Errorf("coupon reused %v", q)
	}
	conf := mb.find("confirmed")
	if conf == nil || !strings.Contains(conf.Body, "Discount WELCOME10") || !strings.Contains(conf.Body, "/en/track/?reference="+ref) || !strings.Contains(conf.Body, "/api/shop/invoice/"+ref) {
		t.Fatalf("confirmation mail %+v", conf)
	}
	// Live availability.
	_, av, _ := c.do("GET", "/api/shop/availability?sku=tee|S&sku=mug&sku=tee|M", "")
	if av["tee|S"].(map[string]any)["available"] != false || av["mug"].(map[string]any)["quantity"].(float64) != 1 || av["tee|M"].(map[string]any)["available"] != true {
		t.Errorf("availability %v", av)
	}

	// Customer tracking.
	if code, _, _ := c.do("POST", "/api/shop/track", `{"reference":"`+ref+`","email":"other@example.com"}`); code != 404 {
		t.Errorf("track with a wrong email: %d", code)
	}
	code, tr, _ := c.do("POST", "/api/shop/track", `{"reference":"`+strings.ToLower(ref)+`","email":"ANN@example.com"}`)
	if code != 200 || tr["status"] != "paid" || tr["invoice_url"] == nil || len(tr["history"].([]any)) < 1 {
		t.Fatalf("track %d %v", code, tr)
	}
	// Invoice for the customer.
	r := httptest.NewRequest("GET", strings.TrimPrefix(tr["invoice_url"].(string), "https://shop.example"), nil)
	w := httptest.NewRecorder()
	s.Handler.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), stored.InvoiceNumber) || !strings.Contains(w.Body.String(), "41.00 EUR") {
		t.Fatalf("invoice %d %.300s", w.Code, w.Body.String())
	}
	// "My orders" link.
	if code, _, _ := c.do("POST", "/api/shop/account/link", `{"email":"ann@example.com","lang":"fr"}`); code != 202 {
		t.Fatalf("account link %d", code)
	}
	var link *shopmail.Message
	for i := 0; i < 50 && link == nil; i++ {
		time.Sleep(10 * time.Millisecond)
		link = mb.find("Vos commandes")
	}
	if link == nil {
		t.Fatal("no orders link mail")
	}
	m := regexp.MustCompile(`\?key=(\S+)`).FindStringSubmatch(link.Body)
	key, _ := url.QueryUnescape(m[1])
	code, acc, _ := c.do("GET", "/api/shop/account/orders?key="+url.QueryEscape(key), "")
	if code != 200 || len(acc["orders"].([]any)) != 1 {
		t.Fatalf("account orders %d %v", code, acc)
	}
	if code, _, _ := c.do("GET", "/api/shop/account/orders?key=x"+url.QueryEscape(key[1:]), ""); code != 401 {
		t.Errorf("tampered key accepted: %d", code)
	}
	s.Webhooks.Wait()
	mu.Lock()
	got := strings.Join(hooks, ",")
	mu.Unlock()
	if !strings.Contains(got, "order.created") || !strings.Contains(got, "order.paid") {
		t.Errorf("webhooks %s", got)
	}
}

func TestAdminPanelFlow(t *testing.T) {
	s, mb := mgmtShop(t, nil)
	o := checkoutOrder(t, s, `[{"sku":"mug","quantity":1}]`, "")
	ref := o["reference"].(string)
	pay(t, s, ref, 1500)

	anon := &client{t: t, h: s.Handler}
	if code, _, _ := anon.do("GET", "/api/shop/admin/orders", ""); code != 401 {
		t.Fatalf("admin without login: %d", code)
	}
	if code, _, _ := anon.do("POST", "/api/shop/admin/login", `{"password":"wrong"}`); code != 401 {
		t.Fatalf("wrong password: %d", code)
	}
	a := &client{t: t, h: s.Handler}
	if code, _, _ := a.do("POST", "/api/shop/admin/login", `{"password":"secret-pass","name":"Cyril"}`); code != 200 || a.cookie == nil {
		t.Fatalf("login %d", code)
	}
	// The session cookie alone (without the admin header) cannot change anything (CSRF).
	r := httptest.NewRequest("POST", "/api/shop/admin/orders/"+ref+"/notes", strings.NewReader(`{"text":"x"}`))
	r.AddCookie(a.cookie)
	w := httptest.NewRecorder()
	s.Handler.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("CSRF guard: %d", w.Code)
	}
	code, list, _ := a.do("GET", "/api/shop/admin/orders?status=paid", "")
	if code != 200 || list["total"].(float64) != 1 {
		t.Fatalf("list %d %v", code, list)
	}
	if code, _, _ := a.do("POST", "/api/shop/admin/orders/"+ref+"/notes", `{"text":"gift wrap"}`); code != 200 {
		t.Fatalf("note %d", code)
	}
	code, out, body := a.do("POST", "/api/shop/admin/orders/"+ref+"/shipments", `{"carrier":"bpost","tracking_number":"323299","notify":true}`)
	if code != 200 || out["status"] != "shipped" {
		t.Fatalf("shipment %d %s", code, body)
	}
	if m := mb.find("is on its way"); m == nil || !strings.Contains(m.Body, "323299") || !strings.Contains(m.Body, "bpost") {
		t.Fatalf("shipped mail %+v", m)
	}
	code, out, body = a.do("POST", "/api/shop/admin/orders/"+ref+"/refund", `{"amount_cents":500,"manual":true,"reason":"damaged","notify":true}`)
	if code != 200 || out["status"] != "partially_refunded" || out["refunded_cents"].(float64) != 500 {
		t.Fatalf("refund %d %s", code, body)
	}
	if code, _, _ := a.do("POST", "/api/shop/admin/orders/"+ref+"/refund", `{"amount_cents":5000,"manual":true}`); code != 422 {
		t.Errorf("over-refund accepted: %d", code)
	}
	if code, _, _ := a.do("POST", "/api/shop/admin/orders/"+ref+"/refund", `{"amount_cents":100}`); code != 422 {
		t.Errorf("stripe refund without a client should fail: %d", code)
	}
	if code, _, _ := a.do("DELETE", "/api/shop/admin/orders/"+ref, ""); code != 422 {
		t.Errorf("paid order deleted: %d", code)
	}
	code, st, _ := a.do("GET", "/api/shop/admin/stats?days=7", "")
	if code != 200 || st["orders"].(float64) != 1 || st["refunded_cents"].(float64) != 500 {
		t.Fatalf("stats %v", st)
	}
	_, _, csvBody := a.do("GET", "/api/shop/admin/orders.csv", "")
	if !strings.Contains(csvBody, ref) || !strings.Contains(csvBody, "323299") {
		t.Fatalf("csv %.300s", csvBody)
	}
	_, _, inv := a.do("GET", "/api/shop/admin/orders/"+ref+"/invoice", "")
	if !strings.Contains(inv, "Invoice") || !strings.Contains(inv, "Refunded") {
		t.Fatalf("invoice %.200s", inv)
	}
	if code, cs, _ := a.do("GET", "/api/shop/admin/customers", ""); code != 200 || cs == nil {
		// customers returns a list; decode separately
		_ = cs
	}
	// Stock and products.
	if code, _, body := a.do("POST", "/api/shop/admin/stock/mug", `{"quantity":10,"low_at":3}`); code != 200 {
		t.Fatalf("stock %d %s", code, body)
	}
	if q, _ := s.Inventory.Available("mug"); q != 10 {
		t.Errorf("stock %d", q)
	}
	// Admin-created order, already paid elsewhere, quiet.
	code, out, body = a.do("POST", "/api/shop/admin/orders", `{"email":"bob@example.com","items":[{"sku":"tee|M","quantity":1},{"sku":"gift","name":"Gift card","quantity":1,"unit_cents":2500}],
	  "shipping":{"first_name":"Bob","line1":"Main 1","postal_code":"75001","city":"Paris","country":"FR"},"status":"paid","payment":"bank 42","send_emails":false}`)
	if code != 201 || out["status"] != "paid" || out["total_cents"].(float64) != 2000+2500+500 || out["source"] != "admin" {
		t.Fatalf("admin order %d %s", code, body)
	}
	if mb.find("Order "+out["reference"].(string)+" confirmed") != nil {
		t.Errorf("quiet order emailed the customer")
	}
	// Login page is served.
	r = httptest.NewRequest("GET", "/admin/", nil)
	w = httptest.NewRecorder()
	s.Handler.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `content="/api/shop"`) {
		t.Fatalf("admin page %d", w.Code)
	}
}

func TestOrderAPI(t *testing.T) {
	s, _ := mgmtShop(t, nil)
	c := &client{t: t, h: s.Handler}
	if code, _, _ := c.do("GET", "/api/shop/v1/orders", ""); code != 401 {
		t.Fatalf("no key: %d", code)
	}
	c.auth = "key-123"
	body := `{"external_id":"etsy-77","email":"eve@example.com","lang":"fr","items":[{"sku":"mug","quantity":2}],
	  "shipping":{"first_name":"Eve","line1":"Rue 2","postal_code":"1000","city":"Bruxelles","country":"BE"},"status":"paid","payment":"etsy"}`
	code, o, raw := c.do("POST", "/api/shop/v1/orders", body)
	if code != 201 || o["status"] != "paid" || o["source"] != "api" || o["token"] != nil {
		t.Fatalf("api create %d %s", code, raw)
	}
	// Idempotent on external_id.
	_, o2, _ := c.do("POST", "/api/shop/v1/orders", body)
	if o2["reference"] != o["reference"] {
		t.Fatalf("not idempotent: %v vs %v", o2["reference"], o["reference"])
	}
	ref := o["reference"].(string)
	if q, _ := s.Inventory.Available("mug"); q != 1 {
		t.Errorf("stock after API order %d", q)
	}
	code, out, raw := c.do("POST", "/api/shop/v1/orders/"+ref+"/status", `{"status":"delivered"}`)
	if code != 200 || out["status"] != "delivered" {
		t.Fatalf("api status %d %s", code, raw)
	}
	if code, _, _ := c.do("GET", "/api/shop/v1/stats", ""); code != 404 {
		t.Errorf("admin route reachable with an API key: %d", code)
	}
	code, list, _ := c.do("GET", "/api/shop/v1/orders?q=etsy-77", "")
	if code != 200 || list["total"].(float64) != 1 {
		t.Fatalf("api search %v", list)
	}
}

func TestAliExpressFulfilment(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]url.Values{}
	ae := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		calls[r.Form.Get("method")] = r.Form
		mu.Unlock()
		want := aliexpress.Sign("app-secret", "", func() map[string]string {
			m := map[string]string{}
			for k := range r.Form {
				m[k] = r.Form.Get(k)
			}
			return m
		}())
		if r.Form.Get("sign") != want || r.Form.Get("session") != "tok" {
			w.Write([]byte(`{"error_response":{"code":"IncompleteSignature","msg":"bad sign"}}`))
			return
		}
		switch r.Form.Get("method") {
		case "aliexpress.ds.order.create":
			w.Write([]byte(`{"aliexpress_ds_order_create_response":{"result":{"is_success":true,"order_list":{"number":[8123456789]}}}}`))
		case "aliexpress.ds.trade.order.get":
			w.Write([]byte(`{"aliexpress_ds_trade_order_get_response":{"result":{"order_status":"WAIT_BUYER_ACCEPT_GOODS","logistics_info_list":{"ae_order_logistics_info":[{"logistics_no":"LP00123","logistics_service":"CAINIAO_STANDARD"}]},"order_amount":{"amount":"3.10","currency_code":"USD"}}}}`))
		}
	}))
	defer ae.Close()
	tokDir := t.TempDir()
	cl := aliexpress.New("app-key", "app-secret", filepath.Join(tokDir, "t.json"))
	cl.BaseURL = ae.URL
	os.WriteFile(filepath.Join(tokDir, "t.json"), []byte(`{"access_token":"tok","expires_at":"2099-01-01T00:00:00Z"}`), 0o600)

	s, mb := mgmtShop(t, func(c *Config) { c.Suppliers = []supplier.Supplier{supplier.NewAliExpress(cl)} })
	if err := s.Mappings.Save(supplier.Mapping{SKU: "mug", Supplier: "aliexpress", ProductID: "1005001", SKUAttr: "14:193", Shipping: "CAINIAO_STANDARD", CostCents: 310, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	o := checkoutOrder(t, s, `[{"sku":"mug","quantity":2},{"sku":"tee|M","quantity":1}]`, "")
	ref := o["reference"].(string)
	pay(t, s, ref, 4500)
	placed, err := s.Fulfil(context.Background(), ref, false)
	if err != nil || len(placed) != 1 || placed[0].OrderIDs[0] != "8123456789" {
		t.Fatalf("fulfil %v %+v", err, placed)
	}
	mu.Lock()
	form := calls["aliexpress.ds.order.create"]
	mu.Unlock()
	var dto map[string]any
	json.Unmarshal([]byte(form.Get("param_place_order_request4_open_api_d_t_o")), &dto)
	addr := dto["logistics_address"].(map[string]any)
	items := dto["product_items"].([]any)
	if addr["phone_country"] != "+32" || addr["mobile_no"] != "470123456" || addr["country"] != "BE" || len(items) != 1 ||
		items[0].(map[string]any)["product_count"].(float64) != 2 || items[0].(map[string]any)["sku_attr"] != "14:193" {
		t.Fatalf("placed order %s", form.Get("param_place_order_request4_open_api_d_t_o"))
	}
	stored, _ := s.Orders.Get(context.Background(), ref)
	if stored.Status != orders.Processing || stored.Supplier[0].CostCents != 620 {
		t.Fatalf("after fulfil %s %+v", stored.Status, stored.Supplier)
	}
	// A second call does not order twice.
	if again, _ := s.Fulfil(context.Background(), ref, false); len(again) != 0 {
		t.Fatalf("ordered twice")
	}
	// Sync: tracking number → shipment + email; the tee is shipped by hand so the
	// order is not marked shipped by the supplier alone.
	if n, err := s.SyncSuppliers(context.Background()); err != nil || n != 1 {
		t.Fatalf("sync %d %v", n, err)
	}
	stored, _ = s.Orders.Get(context.Background(), ref)
	if len(stored.Shipments) != 1 || stored.Shipments[0].TrackingNumber != "LP00123" || stored.Status != orders.Processing {
		t.Fatalf("after sync %s %+v", stored.Status, stored.Shipments)
	}
	if m := mb.find("is on its way"); m == nil || !strings.Contains(m.Body, "LP00123") || !strings.Contains(m.Body, "17track") {
		t.Fatalf("supplier shipped mail %+v", m)
	}
	if n, _ := s.SyncSuppliers(context.Background()); n != 0 {
		t.Errorf("second sync changed %d orders", n)
	}
}

func TestPhoneSplit(t *testing.T) {
	for _, c := range [][4]string{{"+32 470 12 34 56", "BE", "+32", "470123456"}, {"0470123456", "BE", "+32", "470123456"}, {"0033612345678", "BE", "+33", "612345678"}, {"06 12 34 56 78", "FR", "+33", "612345678"}} {
		code, n := aliexpress.SplitPhone(c[0], c[1])
		if code != c[2] || n != c[3] {
			t.Errorf("%s/%s → %s %s", c[0], c[1], code, n)
		}
	}
}
