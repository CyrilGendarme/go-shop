package shop

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	shopmail "github.com/CyrilGendarme/go-shop/mail"
	"github.com/CyrilGendarme/go-shop/orders"
)

// Customer side: order tracking, "my orders" sign-in links, live availability,
// coupon check and invoices.

// sign returns a signed, expiring value: base64(value|unix).base64(hmac).
func (s *Shop) sign(value string, ttl time.Duration) string {
	payload := value + "|" + strconv.FormatInt(time.Now().Add(ttl).Unix(), 10)
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// verify returns the value of a token made by sign, if valid and not expired.
func (s *Shop) verify(tok string) (string, bool) {
	p, sig, ok := strings.Cut(tok, ".")
	if !ok {
		return "", false
	}
	payload, err1 := base64.RawURLEncoding.DecodeString(p)
	got, err2 := base64.RawURLEncoding.DecodeString(sig)
	if err1 != nil || err2 != nil {
		return "", false
	}
	m := hmac.New(sha256.New, s.secret)
	m.Write(payload)
	if !hmac.Equal(got, m.Sum(nil)) {
		return "", false
	}
	i := strings.LastIndexByte(string(payload), '|')
	if i < 0 {
		return "", false
	}
	exp, err := strconv.ParseInt(string(payload[i+1:]), 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", false
	}
	return string(payload[:i]), true
}

// limiter allows n hits per key and window (in memory).
type limiter struct {
	mu     sync.Mutex
	n      int
	window time.Duration
	hits   map[string][]time.Time
}

func newLimiter(n int, window time.Duration) *limiter {
	return &limiter{n: n, window: window, hits: map[string][]time.Time{}}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	var kept []time.Time
	for _, t := range l.hits[key] {
		if now.Sub(t) < l.window {
			kept = append(kept, t)
		}
	}
	if len(l.hits) > 10000 {
		l.hits = map[string][]time.Time{}
	}
	if len(kept) >= l.n {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	return true
}

var (
	trackLimit = newLimiter(30, 10*time.Minute)
	linkLimit  = newLimiter(3, 15*time.Minute)
)

func clientIP(r *http.Request) string {
	if ip := r.Header.Get("CF-Connecting-IP"); ip != "" {
		return ip
	}
	if f := r.Header.Get("X-Forwarded-For"); f != "" {
		return strings.TrimSpace(strings.Split(f, ",")[0])
	}
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	return h
}

func (s *Shop) customerOrder(o *orders.Order) orderOut {
	out := toOrderOut(o, false)
	out.InvoiceURL = s.invoiceURL(o)
	return out
}

// handleTrack: POST {reference, email} or GET ?reference=…&token=… → the order with its
// status history and shipments (tracking page).
func (s *Shop) handleTrack(w http.ResponseWriter, r *http.Request) {
	if !trackLimit.allow(clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts, try again later")
		return
	}
	var in struct {
		Reference string `json:"reference"`
		Email     string `json:"email"`
		Token     string `json:"token"`
	}
	if r.Method == http.MethodGet {
		in.Reference, in.Token = r.URL.Query().Get("reference"), r.URL.Query().Get("token")
	} else if !decode(w, r, &in) {
		return
	}
	ref := strings.ToUpper(strings.TrimSpace(in.Reference))
	o, err := s.Orders.Get(r.Context(), ref)
	ok := err == nil && o.Status != orders.Draft
	if ok {
		if in.Token != "" {
			ok = subtle.ConstantTimeCompare([]byte(o.Token), []byte(in.Token)) == 1
		} else {
			ok = strings.EqualFold(strings.TrimSpace(in.Email), o.Email)
		}
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "no order with this reference and email")
		return
	}
	out := s.customerOrder(o)
	out.Token = o.Token // lets the page reload the order and open the invoice
	writeJSON(w, http.StatusOK, out)
}

// handleAccountLink: POST {email, lang} → emails a link to the customer's order list.
// Always answers 202 (no way to learn whether an email has orders).
func (s *Shop) handleAccountLink(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email   string `json:"email"`
		Lang    string `json:"lang"`
		Website string `json:"website"`
	}
	if !decode(w, r, &in) {
		return
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(in.Email))
	if err != nil || in.Website != "" {
		writeErr(w, http.StatusUnprocessableEntity, "invalid email")
		return
	}
	email := strings.ToLower(addr.Address)
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
	if !linkLimit.allow(email) || !linkLimit.allow("ip:"+clientIP(r)) {
		return
	}
	list, _, err := orders.Find(r.Context(), s.Orders, orders.Query{Email: email})
	if err != nil || len(list) == 0 || s.mailer == nil {
		return
	}
	lang := s.Catalog.Lang(in.Lang)
	page := s.Catalog.File(lang).Pages["track"]
	if page == "" {
		return
	}
	t := statusTextFor(lang)
	mt, ok := MailText[lang]
	if !ok {
		mt = MailText["en"]
	}
	link := page + "?key=" + url.QueryEscape(s.sign("orders:"+email, 24*time.Hour))
	body := fmt.Sprintf(mt.Hello, list[0].Shipping.FirstName) + "\n\n" + t.LinkIntro + "\n" + link + "\n\n" + t.LinkIgnore + "\n\n" + mt.Thanks + "\n" + s.cfg.Name + "\n"
	go func() {
		if err := s.mailer.Send(shopmail.Message{To: []string{addr.Address}, Subject: fmt.Sprintf(t.LinkSubject, s.cfg.Name), Body: body}); err != nil {
			s.log.Printf("shop: orders link: %v", err)
		}
	}()
}

// handleAccountOrders: GET ?key=… (from the emailed link) → the customer's orders.
func (s *Shop) handleAccountOrders(w http.ResponseWriter, r *http.Request) {
	v, ok := s.verify(r.URL.Query().Get("key"))
	if !ok || !strings.HasPrefix(v, "orders:") {
		writeErr(w, http.StatusUnauthorized, "this link expired: ask for a new one")
		return
	}
	email := strings.TrimPrefix(v, "orders:")
	list, _, err := orders.Find(r.Context(), s.Orders, orders.Query{Email: email})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not read the orders")
		return
	}
	out := []orderOut{}
	for _, o := range list {
		oo := s.customerOrder(o)
		oo.Token = o.Token
		out = append(out, oo)
	}
	writeJSON(w, http.StatusOK, map[string]any{"email": email, "orders": out})
}

// handleAvailability: GET ?sku=a&sku=b (or none for every tracked product) → stock
// per SKU, for product pages built before the stock changed.
func (s *Shop) handleAvailability(w http.ResponseWriter, r *http.Request) {
	type av struct {
		Available bool  `json:"available"`
		Quantity  int64 `json:"quantity,omitempty"`
		Tracked   bool  `json:"tracked"`
	}
	out := map[string]av{}
	skus := r.URL.Query()["sku"]
	if len(skus) == 0 {
		for k := range s.Catalog.Products("") {
			skus = append(skus, k)
		}
		if list, err := s.Inventory.List(); err == nil {
			for _, e := range list {
				skus = append(skus, e.SKU)
			}
		}
	}
	for i, sku := range skus {
		if i >= 500 {
			break
		}
		q, tracked := s.Inventory.Available(s.Catalog.Canonical(sku))
		a := av{Available: !tracked || q > 0, Tracked: tracked}
		if tracked && q > 0 && q <= 5 {
			a.Quantity = q // "only 3 left"
		}
		out[sku] = a
	}
	w.Header().Set("Cache-Control", "public, max-age=30")
	writeJSON(w, http.StatusOK, out)
}

// handleCoupon: POST {code, items, lang, email} → the discount (delivery page).
func (s *Shop) handleCoupon(w http.ResponseWriter, r *http.Request) {
	var in cartIn
	if !decode(w, r, &in) {
		return
	}
	_, out, _ := s.quote(in)
	if out.CouponError != "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": out.CouponError})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// invoiceURL is the customer's invoice link (once the order has an invoice number).
func (s *Shop) invoiceURL(o *orders.Order) string {
	if o.InvoiceNumber == "" {
		return ""
	}
	base := strings.TrimRight(s.Catalog.Info().URL, "/")
	return base + s.cfg.APIPrefix + "/invoice/" + o.Reference + "?token=" + o.Token
}

// handleCustomerInvoice: GET /invoice/<ref>?token=… → printable HTML invoice.
func (s *Shop) handleCustomerInvoice(w http.ResponseWriter, r *http.Request) {
	ref := strings.Trim(strings.TrimPrefix(r.URL.Path, s.cfg.APIPrefix+"/invoice/"), "/")
	o, err := s.Orders.Get(r.Context(), ref)
	if err != nil || o.InvoiceNumber == "" || subtle.ConstantTimeCompare([]byte(o.Token), []byte(r.URL.Query().Get("token"))) != 1 {
		http.NotFound(w, r)
		return
	}
	s.writeInvoice(w, o)
}
