package shop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSendcloud answers like API v3: a letter, a pickup point and a return that must be
// ignored, then two carriers. No offer for LU.
func fakeSendcloud(t *testing.T, base *float64) *httptest.Server {
	var mu sync.Mutex
	busy := true // the first call is refused: too many requests
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if u, p, _ := r.BasicAuth(); u != "pub" || p != "sec" {
			w.WriteHeader(401)
			io.WriteString(w, `{"errors":[{"status":"401","detail":"Invalid"}]}`)
			return
		}
		if busy {
			busy = false
			w.WriteHeader(429)
			return
		}
		var in struct {
			From   map[string]string `json:"from_address"`
			To     map[string]string `json:"to_address"`
			Quotes bool              `json:"calculate_quotes"`
			Parcel []struct {
				Weight struct{ Value, Unit string }
			} `json:"parcels"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || r.URL.Path != "/shipping-options" || !in.Quotes || in.From["country_code"] != "BE" || len(in.Parcel) != 1 || in.Parcel[0].Weight.Unit != "kg" {
			t.Errorf("request %+v %v %s", in, err, r.URL)
		}
		if in.To["country_code"] == "LU" {
			io.WriteString(w, `{"data":[],"message":"none"}`)
			return
		}
		price := *base
		if in.To["country_code"] != "BE" {
			price *= 2
		}
		opt := func(code, carrier, last, form string, returns bool, p float64) string {
			return fmt.Sprintf(`{"code":%q,"name":%q,"carrier":{"code":%q,"name":%q},"functionalities":{"last_mile":%q,"form_factor":%q,"b2c":true,"b2b":null,"returns":%v},
			 "quotes":[{"weight":{"min":{"value":"0.001","unit":"kg"},"max":{"value":"1.001","unit":"kg"}},"lead_time":24,"price":{"breakdown":[],"total":{"value":"%.2f","currency":"EUR"},"converted_price":null}},
			  {"weight":{"min":{"value":"1.001","unit":"kg"},"max":{"value":"30","unit":"kg"}},"lead_time":null,"price":{"total":{"value":"%.2f","currency":"EUR"}}}]}`,
				code, code, carrier, strings.ToUpper(carrier), last, form, returns, p, p+3)
		}
		io.WriteString(w, `{"message":null,"data":[`+strings.Join([]string{
			opt("bpost:letter", "bpost", "home_delivery", "letter", false, 0.5),
			opt("dpd:shop", "dpd", "service_point", "parcel", false, 1),
			opt("dpd:return", "dpd", "home_delivery", "parcel", true, 1),
			opt("dpd:home", "dpd", "home_delivery", "parcel", false, price+1),
			opt("bpost:home", "bpost", "home_delivery", "parcel", false, price),
			`{"code":"x:none","name":"no price","carrier":{"code":"x","name":"X"},"functionalities":{"last_mile":null},"quotes":[]}`,
			`{"code":"x:null","name":"null","carrier":{"code":"x","name":"X"},"functionalities":{},"quotes":null}`,
		}, ",")+`]}`)
	}))
}

func TestDeliverySync(t *testing.T) {
	base := 4.0
	srv := fakeSendcloud(t, &base)
	defer srv.Close()
	t.Setenv("SENDCLOUD_BASE_URL", srv.URL)
	t.Setenv("SHOP_BUILD_CMD", "-")
	site := t.TempDir()
	os.WriteFile(filepath.Join(site, "hugo.toml"), nil, 0o644)
	os.MkdirAll(filepath.Join(site, "content"), 0o755)
	os.MkdirAll(filepath.Join(site, "data"), 0o755)
	yml := filepath.Join(site, "data", "shop.yaml")
	os.WriteFile(yml, []byte("shipping:\n  countries: [BE, FR, LU, NL]\n  methods:\n    - {id: std, title: Std, price: 10}\n"), 0o644)
	s, mb := mgmtShop(t, func(c *Config) { c.SiteDir = site })
	c := &client{t: t, h: s.Handler}
	const adm = "/api/shop/admin"
	if code, _, _ := c.do("POST", adm+"/site/delivery/rates", `{"grams":500}`); code != 401 {
		t.Fatalf("open to all: %d", code)
	}
	c.do("POST", adm+"/login", `{"password":"secret-pass"}`)
	if code, _, b := c.do("POST", adm+"/site/delivery/rates", `{"grams":500}`); code != 502 || !strings.Contains(b, "no shipping platform") {
		t.Fatalf("%d %s", code, b)
	}
	conn := func(id, secret string) (int, string) {
		code, _, b := c.do("POST", adm+"/suppliers/connections", `{"id":"`+id+`","kind":"sendcloud","enabled":true,"values":{"public_key":"pub","secret_key":"`+secret+`"}}`)
		return code, b
	}
	if code, b := conn("", "wrong"); code != 200 || strings.Contains(b, "wrong") {
		t.Fatalf("%d %s", code, b)
	}
	if code, _, b := c.do("POST", adm+"/suppliers/connections/sendcloud/test", `{}`); code != 502 || !strings.Contains(b, "refuses the keys") {
		t.Fatalf("%d %s", code, b)
	}
	conn("sendcloud", "sec")
	if code, _, b := c.do("POST", adm+"/suppliers/connections/sendcloud/test", `{}`); code != 200 || !strings.Contains(b, "BPOST, DPD") {
		t.Fatalf("%d %s", code, b)
	}

	// Prices to review: cheapest, one carrier, VAT + extra + rounding, heavier parcel.
	rates := func(body string) ratesAnswer {
		t.Helper()
		var a ratesAnswer
		code, _, b := c.do("POST", adm+"/site/delivery/rates", body)
		if code != 200 || json.Unmarshal([]byte(b), &a) != nil {
			t.Fatalf("%d %s", code, b)
		}
		return a
	}
	a := rates(`{"grams":500}`)
	if a.Prices["BE"] != 4 || a.Prices["FR"] != 8 || a.Rates["BE"].Carrier != "bpost" || a.Rates["BE"].Hours != 24 || strings.Join(a.Missing, ",") != "LU" || len(a.Carriers) != 2 {
		t.Fatalf("%+v", a)
	}
	if a = rates(`{"grams":2000,"carrier":"dpd","vat":21,"extra_cents":100,"round_cents":50}`); a.Prices["BE"] != 11 { // (5+3)*1.21+1 = 10.68
		t.Fatalf("%+v", a)
	}
	for _, bad := range []string{`{}`, `{"grams":500,"vat":-1}`, `{"grams":500,"round_cents":-1}`} {
		if code, _, _ := c.do("POST", adm+"/site/delivery/rates", bad); code == 200 {
			t.Error(bad, "accepted")
		}
	}

	// A list that follows Sendcloud: BE and FR have a price, NL is free, LU has no offer.
	list := `{"old_id":%q,"profile":{"id":"%s","title":{"*":"Shirt"},"prices":{"BE":4,"FR":8,"NL":0,"LU":9,"*":30}},"sync":{"grams":500,"auto":true}}`
	if code, _, b := c.do("POST", adm+"/site/delivery", fmt.Sprintf(list, "", "tee")); code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	if code, _, b := c.do("POST", adm+"/site/delivery", fmt.Sprintf(list, "tee", "shirt")); code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	due := func() {
		s.deliverySyncs.file.Update(func(m *map[string]deliverySync) error {
			if len(*m) != 1 {
				t.Fatalf("syncs %+v", *m)
			}
			d := (*m)["shirt"]
			d.Checked = time.Time{}
			(*m)["shirt"] = d
			return nil
		})
	}
	prices := func() string { b, _ := os.ReadFile(yml); return string(b) }
	base = 5
	if n, err := s.SyncDelivery(context.Background()); n != 0 || err != nil { // checked on saving
		t.Fatal(n, err)
	}
	due()
	if n, err := s.SyncDelivery(context.Background()); n != 1 || err != nil || !strings.Contains(prices(), "prices: {BE: 5, FR: 10, LU: 9, NL: 0, '*': 30}") {
		t.Fatalf("%d %v\n%s", n, err, prices())
	}
	// A jump: nothing changes, one email.
	base = 50
	for i := 0; i < 2; i++ {
		due()
		if n, err := s.SyncDelivery(context.Background()); n != 0 || err == nil || !strings.Contains(prices(), "BE: 5,") {
			t.Fatalf("%d %v\n%s", n, err, prices())
		}
	}
	mails := 0
	for _, m := range mb.msgs {
		if strings.Contains(m.Subject, "Delivery prices not updated") {
			mails++
		}
	}
	if mails != 1 {
		t.Errorf("%d emails", mails)
	}
	if _, _, b := c.do("GET", adm+"/site/delivery", ""); !strings.Contains(b, `"platform":"Sendcloud"`) || !strings.Contains(b, "more than half") {
		t.Error(b)
	}
	if code, _, b := c.do("DELETE", adm+"/site/delivery/shirt", ""); code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	if m, _ := s.deliverySyncs.file.Read(); len(m) != 0 {
		t.Errorf("%+v", m)
	}
}
