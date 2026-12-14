package shop

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	payments "github.com/CyrilGendarme/go-payments"
	shopmail "github.com/CyrilGendarme/go-shop/mail"
	"github.com/CyrilGendarme/go-shop/orders"
)

const testCatalog = `{"language":"%s","currency":"EUR",
 "shop":{"name":"Test Shop","email":"shop@example.com","url":"https://shop.example","reference_prefix":"TS"},
 "checkout":{"require_terms":true},
 "shipping":{"countries":["BE","FR"],"methods":[
   {"id":"standard","title":"Standard","price_cents":490,"free_from_cents":10000,"requires_address":true},
   {"id":"pickup","title":"Pickup","price_cents":0,"countries":["BE"],"requires_address":false}]},
 "products":{"tee":{"name":"%s","price_cents":2900,"url":"/tee/","options":[{"name":"Size","values":["S","M"]}]}}}`

func newShop(t *testing.T) (*Shop, *[]shopmail.Message) {
	dir := t.TempDir()
	for lang, name := range map[string]string{"fr": "T-shirt", "en": "Tee"} {
		os.MkdirAll(filepath.Join(dir, lang), 0o755)
		os.WriteFile(filepath.Join(dir, lang, "catalog.json"), []byte(strings.Replace(strings.Replace(testCatalog, "%s", lang, 1), "%s", name, 1)), 0o644)
	}
	var sent []shopmail.Message
	s, err := New(Config{Dir: dir, Languages: []string{"fr", "en"}, Orders: orders.NewMemStore(), Logger: log.New(io.Discard, "", 0),
		Mail: shopmail.SenderFunc(func(m shopmail.Message) error { sent = append(sent, m); return nil })})
	if err != nil {
		t.Fatal(err)
	}
	return s, &sent
}

func call(t *testing.T, h http.Handler, method, path, body string) (int, map[string]any) {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestCheckoutFlow(t *testing.T) {
	s, sent := newShop(t)
	code, q := call(t, s.Handler, "POST", "/api/shop/quote", `{"lang":"en","items":[{"sku":"tee|M","quantity":2}],"country":"BE","method":"standard"}`)
	if code != 200 || q["total_cents"].(float64) != 6290 || len(q["methods"].([]any)) != 2 {
		t.Fatalf("quote %d %v", code, q)
	}
	code, q = call(t, s.Handler, "POST", "/api/shop/quote", `{"lang":"en","items":[{"sku":"tee|M","quantity":1}],"country":"FR"}`)
	if code != 200 || len(q["methods"].([]any)) != 1 {
		t.Fatalf("quote FR %d %v", code, q)
	}
	body := `{"lang":"fr","items":[{"sku":"tee|M","quantity":2}],"method":"standard","email":"a@example.com",
	  "shipping":{"first_name":"Ann","last_name":"B","line1":"Rue 1","postal_code":"1000","city":"Bruxelles","country":"be"}`
	if code, _ := call(t, s.Handler, "POST", "/api/shop/checkout", body+`}`); code != 422 {
		t.Fatalf("terms not required: %d", code)
	}
	code, o := call(t, s.Handler, "POST", "/api/shop/checkout", body+`,"accept_terms":true}`)
	if code != 201 || o["total_cents"].(float64) != 6290 || !strings.HasPrefix(o["reference"].(string), "TS-") {
		t.Fatalf("checkout %d %v", code, o)
	}
	ref, token, sku := o["reference"].(string), o["token"].(string), o["payment_sku"].(string)
	if l := o["lines"].([]any)[0].(map[string]any); l["name"] != "T-shirt" {
		t.Errorf("line name %v", l["name"])
	}

	po, err := s.Pricer().Price(context.Background(), nil, payments.Cart{Items: []payments.CartItem{{SKU: sku, Quantity: 1}}})
	if err != nil || po.Total() != 6290 || po.Reference != ref || po.Shipping != 490 {
		t.Fatalf("pricer %v %+v", err, po)
	}
	if _, err := s.Pricer().Price(context.Background(), nil, payments.Cart{Items: []payments.CartItem{{SKU: "tee|M", Quantity: 1}}}); err == nil {
		t.Error("direct cart accepted")
	}
	if _, err := s.Pricer().Price(context.Background(), nil, payments.Cart{Items: []payments.CartItem{{SKU: OrderSKU + "|" + ref + "|bad", Quantity: 1}}}); err == nil {
		t.Error("bad token accepted")
	}
	if code, _ := call(t, s.Handler, "GET", "/api/shop/orders/"+ref+"?token=nope", ""); code != 404 {
		t.Error("order readable without token")
	}

	ev := payments.Event{Provider: "stripe", Type: payments.EventPaymentSucceeded, PaymentID: "pi_1", OrderReference: ref, Amount: 6290, Currency: "EUR"}
	s.HandleEvent(context.Background(), ev)
	s.HandleEvent(context.Background(), ev) // duplicate webhook
	if len(*sent) != 2 || (*sent)[0].To[0] != "a@example.com" || !strings.Contains((*sent)[0].Subject, "Commande") || (*sent)[1].To[0] != "shop@example.com" {
		t.Fatalf("mails %+v", *sent)
	}
	code, o = call(t, s.Handler, "GET", "/api/shop/orders/"+ref+"?token="+token, "")
	if code != 200 || o["status"] != "paid" || o["token"] != nil {
		t.Fatalf("order %d %v", code, o)
	}
	if _, err := s.Pricer().Price(context.Background(), nil, payments.Cart{Items: []payments.CartItem{{SKU: sku, Quantity: 1}}}); err == nil {
		t.Error("paid order can be paid again")
	}
}
