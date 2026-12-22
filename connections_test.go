package shop

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CyrilGendarme/go-shop/orders"
	"github.com/CyrilGendarme/go-shop/supplier"
	"github.com/CyrilGendarme/go-shop/tracking"
)

type fakeTracker struct {
	mu     sync.Mutex
	status string
	ids    []string // ids given with the parcels
}

func (f *fakeTracker) Name() string                         { return "17track" }
func (f *fakeTracker) Test(context.Context) (string, error) { return "ok", nil }
func (f *fakeTracker) Track(_ context.Context, ps []tracking.Parcel) (map[string]tracking.Info, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]tracking.Info{}
	for _, p := range ps {
		f.ids = append(f.ids, p.ID)
		out[p.Number] = tracking.Info{Number: p.Number, ID: p.Number, Status: f.status, ETA: "2030-01-02", Events: []orders.TrackEvent{{Time: time.Now(), Text: "Scan " + f.status}}}
	}
	return out, nil
}
func (f *fakeTracker) Webhook(h http.Header, b []byte) ([]tracking.Info, error) {
	if h.Get("Sign") != "good" {
		return nil, tracking.ErrSignature
	}
	return []tracking.Info{{Number: string(b), ID: string(b), Status: tracking.Delivered}}, nil
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timeout: " + what)
}

func TestConnections(t *testing.T) {
	t.Setenv("SHOP_ALLOW_PRIVATE_URLS", "1")
	var mu sync.Mutex
	var placed []map[string]any
	status := `{"id":"X1","status":"dispatched","tracking_number":"TRK1","carrier":"bpost"}`
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("X-Key") != "s3cret" {
			w.WriteHeader(401)
			io.WriteString(w, `{"message":"who are you"}`)
			return
		}
		switch {
		case r.Method == "POST":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			placed = append(placed, b)
			io.WriteString(w, `{"data":{"order_id":"X1"}}`)
		case strings.HasPrefix(r.URL.Path, "/orders/"):
			io.WriteString(w, status)
		default:
			io.WriteString(w, `{"items":[{"id":7,"name":"Mug","price":"3.10"}]}`)
		}
	}))
	defer apiSrv.Close()

	s, mb := mgmtShop(t, nil)
	c := &client{t: t, h: s.Handler}
	if code, _, b := c.do("GET", "/api/shop/admin/suppliers/connections", ""); code != 401 {
		t.Fatalf("open to all: %d %s", code, b)
	}
	c.do("POST", "/api/shop/admin/login", `{"password":"secret-pass"}`)

	save := func(extra string) (int, map[string]any, string) {
		return c.do("POST", "/api/shop/admin/suppliers/connections", `{"kind":"custom","name":"My ERP","enabled":true`+extra+`}`)
	}
	vals := `"order_url":"` + apiSrv.URL + `/orders","auth":"header","auth_name":"X-Key","id_path":"data.order_id","status_url":"` + apiSrv.URL + `/orders/{id}","status_map":"shipped=dispatched","products_url":"` + apiSrv.URL + `/products","products_path":"items"`
	code, out, body := save(`,"values":{"auth_value":"s3cret",` + vals + `}`)
	if code != 200 || strings.Contains(body, "s3cret") || !strings.Contains(body, `"auth_value":true`) {
		t.Fatalf("save %d %s", code, body)
	}
	id := out["connection"].(map[string]any)["id"].(string)
	if id != "custom-my-erp" {
		t.Fatal(id)
	}
	if _, _, body = c.do("GET", "/api/shop/admin/suppliers/connections", ""); strings.Contains(body, "s3cret") {
		t.Fatal("the key is sent to the browser")
	}
	// Saving with an empty key keeps it, but not for another server.
	if code, _, body = save(`,"id":"` + id + `","values":{` + vals + `}`); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if code, _, body = save(`,"id":"` + id + `","values":{` + strings.ReplaceAll(vals, apiSrv.URL, "https://evil.example") + `}`); code/100 != 4 {
		t.Fatalf("key moved to another server: %d %s", code, body)
	}
	if code, _, body = c.do("POST", "/api/shop/admin/suppliers/connections/"+id+"/test", `{}`); code != 200 || !strings.Contains(body, "1 products") {
		t.Fatalf("test %d %s", code, body)
	}
	if code, _, body = c.do("GET", "/api/shop/admin/suppliers/connections/"+id+"/products", ""); code != 200 || !strings.Contains(body, `"Mug"`) {
		t.Fatalf("products %d %s", code, body)
	}
	if code, _, body = c.do("POST", "/api/shop/admin/suppliers/mappings/bulk", `[{"sku":"mug","supplier":"`+id+`","product_id":"7"}]`); code != 200 {
		t.Fatalf("link %d %s", code, body)
	}
	if code, _, _ = c.do("DELETE", "/api/shop/admin/suppliers/connections/"+id, ""); code != 409 {
		t.Fatalf("deleted while linked: %d", code)
	}

	// A paid order goes to the API once, even with two callers.
	ref := checkoutOrder(t, s, `[{"sku":"mug","quantity":1}]`, "")["reference"].(string)
	pay(t, s, ref, 1500)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = s.Fulfil(context.Background(), ref, false) }()
	}
	wg.Wait()
	mu.Lock()
	n := len(placed)
	mu.Unlock()
	if n != 1 {
		t.Fatalf("placed %d times", n)
	}
	ft := &fakeTracker{status: tracking.InTransit}
	s.conns.mu.Lock()
	s.conns.trackers = []tracker{{ft, false}}
	s.conns.mu.Unlock()
	if n, err := s.SyncSuppliers(context.Background()); err != nil || n != 1 {
		t.Fatalf("sync %d %v", n, err)
	}
	get := func() *orders.Order { o, _ := s.Orders.Get(context.Background(), ref); return o }
	o := get()
	if o.Status != orders.Shipped || len(o.Shipments) != 1 || o.Shipments[0].TrackingNumber != "TRK1" {
		t.Fatalf("%s %+v", o.Status, o.Shipments)
	}
	if m := mb.find("is on its way"); m == nil || !strings.Contains(m.Body, "TRK1") {
		t.Fatal("no shipped mail")
	}
	waitFor(t, "first tracking", func() bool { return get().Shipments[0].Status == tracking.InTransit })

	// The customer sees the scans, not who supplies the shop.
	b, _ := json.Marshal(toOrderOut(get(), false))
	if !strings.Contains(string(b), "Scan in_transit") || strings.Contains(string(b), id) || strings.Contains(string(b), "17track\"") {
		t.Fatalf("customer view %s", b)
	}
	if _, err := s.SyncTracking(context.Background()); err != nil {
		t.Fatal(err)
	}
	ft.mu.Lock()
	if last := ft.ids[len(ft.ids)-1]; last != "TRK1" {
		t.Fatalf("registered again: %q", ft.ids)
	}
	ft.status = tracking.Delivered
	ft.mu.Unlock()
	if _, err := s.SyncTracking(context.Background()); err != nil || get().Status != orders.Delivered {
		t.Fatalf("%v %s", err, get().Status)
	}
	if mb.find("delivered") != nil {
		t.Fatal("delivery mail although it is off")
	}
}

func TestConnectionWebhooks(t *testing.T) {
	t.Setenv("SHOP_ALLOW_PRIVATE_URLS", "1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"id":"Z9"}`) }))
	defer srv.Close()
	s, mb := mgmtShop(t, nil)
	c := &client{t: t, h: s.Handler}
	c.do("POST", "/api/shop/admin/login", `{"password":"secret-pass"}`)
	if code, _, b := c.do("POST", "/api/shop/admin/suppliers/connections", `{"kind":"custom","name":"A","enabled":true,"values":{"auth":"none","order_url":"`+srv.URL+`"}}`); code != 200 {
		t.Fatal(b)
	}
	c.do("POST", "/api/shop/admin/suppliers/connections", `{"kind":"17track","enabled":true,"values":{"token":"k"}}`)
	s.conns.mu.Lock()
	s.conns.trackers = []tracker{{&fakeTracker{status: tracking.Pending}, true}}
	s.conns.mu.Unlock()
	if err := s.Mappings.Save(supplier.Mapping{SKU: "mug", Supplier: "custom-a", ProductID: "1"}); err != nil {
		t.Fatal(err)
	}
	ref := checkoutOrder(t, s, `[{"sku":"mug","quantity":1}]`, "")["reference"].(string)
	pay(t, s, ref, 1500)
	if _, err := s.Fulfil(context.Background(), ref, false); err != nil {
		t.Fatal(err)
	}
	hook := func(id string) string {
		_, out, _ := c.do("POST", "/api/shop/admin/suppliers/connections/"+id+"/webhook", `{}`)
		u, err := url.Parse(out["url"].(string))
		if err != nil || u.Host != "shop.example" {
			t.Fatalf("%v %v", err, out)
		}
		return u.RequestURI()
	}
	send := func(path, sign, body string) int {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Sign", sign)
		w := httptest.NewRecorder()
		s.Handler.ServeHTTP(w, r)
		return w.Code
	}
	get := func() *orders.Order { o, _ := s.Orders.Get(context.Background(), ref); return o }
	if code := send("/api/shop/hooks/custom-a?key=nope", "", `{}`); code != 404 {
		t.Fatalf("wrong key %d", code)
	}
	if code := send(hook("custom-a"), "", `{"id":"Z9","status":"shipped","tracking_number":"T5"}`); code != 200 {
		t.Fatalf("%d", code)
	}
	waitFor(t, "shipment", func() bool { return get().Status == orders.Shipped && len(get().Shipments) == 1 })
	if code := send(hook("17track"), "bad", "T5"); code != 401 {
		t.Fatalf("bad signature %d", code)
	}
	if code := send(hook("17track"), "good", "T5"); code != 200 {
		t.Fatalf("%d", code)
	}
	waitFor(t, "delivered", func() bool { return get().Status == orders.Delivered })
	waitFor(t, "delivery mail", func() bool { return mb.find("delivered") != nil })
}

func TestPrintLinksNeedAVariant(t *testing.T) {
	s, _ := mgmtShop(t, nil)
	for _, m := range []supplier.Mapping{{SKU: "tee", Supplier: "printful", ProductID: "1", SKUAttr: "2"}, {SKU: "tee|M", Supplier: "printful", ProductID: "1"}} {
		if s.saveMapping(m) == nil {
			t.Errorf("accepted %+v", m)
		}
	}
	if err := s.saveMapping(supplier.Mapping{SKU: "tee|M", Supplier: "printful", ProductID: "1", SKUAttr: "2"}); err != nil {
		t.Error(err)
	}
}
