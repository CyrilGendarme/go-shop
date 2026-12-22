package supplier

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/CyrilGendarme/go-shop/orders"
)

type rec struct {
	mu    sync.Mutex
	calls []string // "METHOD path body"
}

func (r *rec) count(prefix string) (n int, last map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.calls {
		if strings.HasPrefix(c, prefix) {
			n++
			last = nil
			if i := strings.Index(c, " {"); i > 0 {
				_ = json.Unmarshal([]byte(c[i+1:]), &last)
			}
		}
	}
	return
}

func fake(t *testing.T, answer func(call string, h http.Header) (int, string)) (*rec, string) {
	r := &rec{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		b, _ := io.ReadAll(q.Body)
		call := q.Method + " " + q.URL.RequestURI()
		r.mu.Lock()
		r.calls = append(r.calls, call+" "+string(b))
		r.mu.Unlock()
		code, body := answer(call, q.Header)
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return r, s.URL
}

func testOrder() *orders.Order {
	return &orders.Order{Reference: "TS-1", Currency: "EUR", Email: "ann@example.com",
		Shipping: orders.Address{FirstName: "Ann", LastName: "B", Line1: "Rue 1", PostalCode: "1000", City: "Bruxelles", Country: "BE", Phone: "+32470123456"}}
}

func one(m Mapping) []Item {
	return []Item{{Line: orders.Line{SKU: "tee|M", Name: "Tee", Quantity: 2, UnitCents: 2000}, Canonical: "tee|M", Mapping: m}}
}

func TestPrintful(t *testing.T) {
	made := false
	r, u := fake(t, func(call string, h http.Header) (int, string) {
		if h.Get("Authorization") != "Bearer k" {
			return 401, `{"code":401,"result":"no","error":{"message":"bad token"}}`
		}
		switch {
		case strings.HasPrefix(call, "GET /orders/@"):
			if !made {
				return 404, `{"code":404,"error":{"message":"Not found"}}`
			}
			return 200, `{"result":{"id":77,"status":"draft"}}`
		case strings.HasPrefix(call, "POST /orders"):
			made = true
			return 200, `{"result":{"id":77,"status":"draft"}}`
		case call == "GET /orders/77":
			return 200, `{"result":{"id":77,"status":"fulfilled","costs":{"currency":"EUR","total":"12.34"},"shipments":[{"carrier":"DPD","tracking_number":123456789012,"tracking_url":"https://t/1"},{"carrier":"DPD","tracking_number":"B2"}]}}`
		}
		return 500, call
	})
	p := &Printful{Token: "k", BaseURL: u}
	so, err := p.Place(context.Background(), testOrder(), one(Mapping{SKU: "tee|M", ProductID: "5", SKUAttr: "4001"}))
	if err != nil || so.OrderIDs[0] != "77" || so.Status != Placed {
		t.Fatalf("%v %+v", err, so)
	}
	_, b := r.count("POST /orders")
	if it := b["items"].([]any)[0].(map[string]any); it["sync_variant_id"] != 4001.0 || it["quantity"] != 2.0 || b["external_id"] == "" || b["recipient"].(map[string]any)["country_code"] != "BE" {
		t.Fatalf("%v", b)
	}
	if n, _ := r.count("POST /orders?confirm"); n != 0 {
		t.Fatal("a draft was confirmed")
	}
	// The same lines again (a retry after a timeout) find the order.
	if so, err = p.Place(context.Background(), testOrder(), one(Mapping{SKU: "tee|M", ProductID: "5", SKUAttr: "4001"})); err != nil || so.OrderIDs[0] != "77" {
		t.Fatalf("%v %+v", err, so)
	}
	if n, _ := r.count("POST"); n != 1 {
		t.Fatalf("ordered %d times", n)
	}
	so, err = p.Refresh(context.Background(), so)
	if err != nil || so.Status != Shipped || so.CostCents != 1234 || len(so.Parcels) != 2 || so.Parcels[0].Number != "123456789012" {
		t.Fatalf("%v %+v", err, so)
	}
	if _, err := (&Printful{Token: "bad", BaseURL: u}).Test(context.Background()); err == nil || !strings.Contains(err.Error(), "bad token") {
		t.Fatalf("test %v", err)
	}
}

func TestPrintify(t *testing.T) {
	r, u := fake(t, func(call string, h http.Header) (int, string) {
		switch {
		case strings.HasPrefix(call, "GET /v1/shops/9/orders.json"):
			return 200, `{"data":[]}`
		case call == "POST /v1/shops/9/orders.json":
			return 200, `{"id":"abc"}`
		case strings.HasSuffix(call, "send_to_production.json"):
			return 200, `{}`
		case call == "GET /v1/shops/9/orders/abc.json":
			return 200, `{"status":"fulfilled","total_price":900,"total_shipping":400,"total_tax":0,"shipments":[{"carrier":"usps","number":"N1","url":"https://t","delivered_at":"2026-01-02 10:00:00"}]}`
		}
		return 500, call
	})
	for _, auto := range []bool{false, true} {
		p := &Printify{Token: "k", ShopID: "9", BaseURL: u, AutoSubmit: auto}
		so, err := p.Place(context.Background(), testOrder(), one(Mapping{ProductID: "p1", SKUAttr: "33"}))
		if err != nil || so.OrderIDs[0] != "abc" {
			t.Fatalf("%v %+v", err, so)
		}
		n, _ := r.count("POST /v1/shops/9/orders/abc/send_to_production")
		if (n == 1) != auto {
			t.Fatalf("auto %v: sent %d", auto, n)
		}
		so, err = p.Refresh(context.Background(), so)
		if err != nil || so.Status != Delivered || so.CostCents != 1300 || so.Parcels[0].Number != "N1" {
			t.Fatalf("%v %+v", err, so)
		}
	}
}

func TestGelato(t *testing.T) {
	r, u := fake(t, func(call string, h http.Header) (int, string) {
		switch {
		case h.Get("X-API-KEY") != "k":
			return 401, `{}`
		case call == "POST /v4/orders:search":
			return 200, `{"orders":[]}`
		case call == "POST /v4/orders":
			return 200, `{"id":"g1"}`
		case call == "GET /v4/orders/g1":
			return 200, `{"id":"g1","fulfillmentStatus":"shipped","shipment":{"shipmentMethodName":"bpost","packages":[{"trackingCode":"G1","trackingUrl":"https://t"}]},"receipts":[{"currency":"EUR","totalInclVat":9.5}]}`
		}
		return 500, call
	})
	g := &Gelato{APIKey: "k", BaseURL: u}
	if _, err := g.Place(context.Background(), testOrder(), one(Mapping{ProductID: "uid"})); err == nil {
		t.Fatal("ordered without a print file")
	}
	so, err := g.Place(context.Background(), testOrder(), one(Mapping{ProductID: "uid", PrintFile: "https://f/x.pdf"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, b := r.count("POST /v4/orders {"); b["orderType"] != "draft" || b["currency"] != "EUR" {
		t.Fatalf("%v", b)
	}
	so, err = g.Refresh(context.Background(), so)
	if err != nil || so.Status != Shipped || so.CostCents != 950 || so.Parcels[0].Number != "G1" {
		t.Fatalf("%v %+v", err, so)
	}
}

func TestParcelNewsLeavesTheOldValue(t *testing.T) {
	old := orders.SupplierOrder{Parcels: []orders.Parcel{{Number: "1"}}}
	n := old
	addParcel(&n, orders.Parcel{Number: "1", Events: []orders.TrackEvent{{Text: "x"}}})
	if len(old.Parcels[0].Events) != 0 || len(n.Parcels[0].Events) != 1 {
		t.Fatal("the old value changed")
	}
}
