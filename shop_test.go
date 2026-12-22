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
	"github.com/CyrilGendarme/go-shop/catalog"
	shopmail "github.com/CyrilGendarme/go-shop/mail"
	"github.com/CyrilGendarme/go-shop/orders"
)

const testCatalog = `{"language":"%s","currency":"EUR",
 "shop":{"name":"Test Shop","email":"shop@example.com","url":"https://shop.example","reference_prefix":"TS","legal_name":"Test SRL","address":"Rue 1, 1000 Bruxelles, Belgique","vat":"BE0123456789"},
 "pages":{"withdraw":"https://shop.example/%s/withdraw/","returns":"https://shop.example/returns/","terms":"https://shop.example/terms/"},
 "checkout":{"require_terms":true},
 "shipping":{"countries":["BE","FR"],"methods":[
   {"id":"standard","title":"Standard","price_cents":490,"free_from_cents":10000,"requires_address":true},
   {"id":"pickup","title":"Pickup","price_cents":0,"countries":["BE"],"requires_address":false}]},
 "products":{"tee":{"name":"%s","price_cents":2900,"url":"/tee/","options":[{"name":"Size","values":["S","M"]}]}}}`

func newShop(t *testing.T) (*Shop, *[]shopmail.Message) {
	dir := t.TempDir()
	for lang, name := range map[string]string{"fr": "T-shirt", "en": "Tee"} {
		os.MkdirAll(filepath.Join(dir, lang), 0o755)
		os.WriteFile(filepath.Join(dir, lang, "catalog.json"), []byte(strings.Replace(strings.Replace(strings.Replace(testCatalog, "%s", lang, 1), "%s", lang, 1), "%s", name, 1)), 0o644)
	}
	var sent []shopmail.Message
	open := false // no payment keys in tests: keep the shop open
	s, err := New(Config{Dir: dir, DataDir: t.TempDir(), Languages: []string{"fr", "en"}, Orders: orders.NewMemStore(), Closed: &open, Logger: log.New(io.Discard, "", 0),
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
	for _, want := range []string{"Se rétracter du contrat ici: https://shop.example/fr/withdraw/", "Test SRL, Rue 1", "BE0123456789", "14 jours"} {
		if !strings.Contains((*sent)[0].Body, want) {
			t.Errorf("confirmation mail lacks %q:\n%s", want, (*sent)[0].Body)
		}
	}
	code, o = call(t, s.Handler, "GET", "/api/shop/orders/"+ref+"?token="+token, "")
	if code != 200 || o["status"] != "paid" || o["token"] != nil {
		t.Fatalf("order %d %v", code, o)
	}
	if _, err := s.Pricer().Price(context.Background(), nil, payments.Cart{Items: []payments.CartItem{{SKU: sku, Quantity: 1}}}); err == nil {
		t.Error("paid order can be paid again")
	}
}

func TestDeliveryProfile(t *testing.T) {
	s, _ := newShop(t)
	f := s.Catalog.File("en")
	f.Shipping.Profiles = append(f.Shipping.Profiles, catalog.Profile{ID: "big", Prices: map[string]int64{"BE": 1500}})
	p := f.Products["tee"]
	p.DeliveryProfile = "big"
	f.Products["tee"] = p
	b, _ := json.Marshal(f)
	for _, l := range []string{"fr", "en"} {
		os.WriteFile(filepath.Join(s.cfg.Dir, l, "catalog.json"), b, 0o644)
	}
	if err := s.Catalog.Reload(); err != nil {
		t.Fatal(err)
	}
	_, q := call(t, s.Handler, "POST", "/api/shop/quote", `{"lang":"en","items":[{"sku":"tee|M","quantity":1}],"country":"BE","method":"standard"}`)
	if q["shipping_cents"].(float64) != 1500 || q["methods"].([]any)[0].(map[string]any)["cost_cents"].(float64) != 1500 {
		t.Fatalf("quote %v", q)
	}
	code, q := call(t, s.Handler, "POST", "/api/shop/quote", `{"lang":"en","items":[{"sku":"tee|M","quantity":1}],"country":"FR","method":"standard"}`)
	if code != 200 || q["methods"] != nil || len(q["undeliverable"].([]any)) != 1 {
		t.Fatalf("quote FR %d %v", code, q)
	}
	body := `{"lang":"en","items":[{"sku":"tee|M","quantity":1}],"method":"standard","email":"a@example.com","accept_terms":true,
	  "shipping":{"first_name":"Ann","last_name":"B","line1":"Rue 1","postal_code":"1000","city":"Ville","country":"%s"}}`
	if code, o := call(t, s.Handler, "POST", "/api/shop/checkout", strings.Replace(body, "%s", "BE", 1)); code != 201 || o["shipping_cents"].(float64) != 1500 || o["total_cents"].(float64) != 4400 {
		t.Fatalf("checkout BE %d %v", code, o)
	}
	if code, o := call(t, s.Handler, "POST", "/api/shop/checkout", strings.Replace(body, "%s", "FR", 1)); code != 422 || !strings.Contains(o["error"].(string), "not delivered") {
		t.Fatalf("checkout FR %d %v", code, o)
	}
}

func TestWithdraw(t *testing.T) {
	s, sent := newShop(t)
	body := `{"lang":"fr","items":[{"sku":"tee|M","quantity":1}],"method":"standard","email":"A@example.com","accept_terms":true,
	  "shipping":{"first_name":"Ann","last_name":"B","line1":"Rue 1","postal_code":"1000","city":"Bruxelles","country":"BE"}}`
	_, o := call(t, s.Handler, "POST", "/api/shop/checkout", body)
	ref := o["reference"].(string)
	if code, _ := call(t, s.Handler, "POST", "/api/shop/withdraw", `{"lang":"fr","name":"Ann B","email":"a@example.com"}`); code != 422 {
		t.Fatalf("withdrawal without reference or note: %d", code)
	}
	code, out := call(t, s.Handler, "POST", "/api/shop/withdraw", `{"lang":"fr","reference":"`+strings.ToLower(ref)+`","name":"Ann B","email":"a@example.com"}`)
	if code != 200 || out["received_at"] == nil {
		t.Fatalf("withdraw %d %v", code, out)
	}
	got, _ := s.Orders.Get(context.Background(), ref)
	if len(got.Withdrawals) != 1 || got.Withdrawals[0].Name != "Ann B" {
		t.Fatalf("withdrawal not recorded: %+v", got.Withdrawals)
	}
	if len(*sent) != 2 || (*sent)[0].To[0] != "a@example.com" || !strings.Contains((*sent)[0].Body, "Reçue le") || !strings.Contains((*sent)[0].Subject, "Rétractation") {
		t.Fatalf("acknowledgement %+v", *sent)
	}
	// Unknown reference: still acknowledged, not attached.
	if code, _ := call(t, s.Handler, "POST", "/api/shop/withdraw", `{"lang":"en","reference":"XX-1","name":"Bob","email":"b@example.com","note":"blue vase, ordered 1 Dec"}`); code != 200 || len(*sent) != 4 {
		t.Fatalf("unknown ref %d %d", code, len(*sent))
	}
}
