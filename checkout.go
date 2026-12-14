package shop

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"

	payments "github.com/CyrilGendarme/go-payments"
	"github.com/CyrilGendarme/go-shop/catalog"
	"github.com/CyrilGendarme/go-shop/orders"
)

// OrderSKU is the single cart item the payment page sends to go-payments:
// "@order|<reference>|<token>". The pricer below turns it into the stored order,
// so the amount charged is always the one computed at the delivery step.
const OrderSKU = "@order"

type cartIn struct {
	Lang     string              `json:"lang"`
	Items    []payments.CartItem `json:"items"`
	Country  string              `json:"country"`
	Method   string              `json:"method"`
	Email    string              `json:"email"`
	Shipping orders.Address      `json:"shipping"`
	Billing  *orders.Address     `json:"billing"`
	Notes    string              `json:"notes"`
	Terms    bool                `json:"accept_terms"`
	Website  string              `json:"website"` // honeypot
}

type lineOut struct {
	SKU        string `json:"sku"`
	Name       string `json:"name"`
	Options    string `json:"options,omitempty"`
	Quantity   int64  `json:"quantity"`
	UnitCents  int64  `json:"unit_cents"`
	TotalCents int64  `json:"total_cents"`
	URL        string `json:"url,omitempty"`
	Image      string `json:"image,omitempty"`
}

type methodOut struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	Description     string `json:"description,omitempty"`
	CostCents       int64  `json:"cost_cents"`
	RequiresAddress bool   `json:"requires_address"`
}

type quoteOut struct {
	Currency      string      `json:"currency"`
	Lines         []lineOut   `json:"lines"`
	Methods       []methodOut `json:"methods"`
	Method        string      `json:"method,omitempty"`
	SubtotalCents int64       `json:"subtotal_cents"`
	ShippingCents int64       `json:"shipping_cents"`
	TotalCents    int64       `json:"total_cents"`
}

type orderOut struct {
	Reference     string          `json:"reference"`
	Token         string          `json:"token,omitempty"`
	PaymentSKU    string          `json:"payment_sku,omitempty"`
	Status        orders.Status   `json:"status"`
	Currency      string          `json:"currency"`
	Email         string          `json:"email"`
	Lines         []lineOut       `json:"lines"`
	Shipping      orders.Address  `json:"shipping"`
	Billing       *orders.Address `json:"billing,omitempty"`
	Method        string          `json:"method"`
	MethodName    string          `json:"method_name"`
	SubtotalCents int64           `json:"subtotal_cents"`
	ShippingCents int64           `json:"shipping_cents"`
	TotalCents    int64           `json:"total_cents"`
	Created       time.Time       `json:"created"`
}

func linesOut(ls []orders.Line) []lineOut {
	out := make([]lineOut, 0, len(ls))
	for _, l := range ls {
		out = append(out, lineOut{SKU: l.SKU, Name: l.Name, Options: l.Options, Quantity: l.Quantity, UnitCents: l.UnitCents,
			TotalCents: l.UnitCents * l.Quantity, URL: l.URL, Image: l.Image})
	}
	return out
}

func toOrderOut(o *orders.Order, withToken bool) orderOut {
	out := orderOut{Reference: o.Reference, Status: o.Status, Currency: o.Currency, Email: o.Email, Lines: linesOut(o.Lines),
		Shipping: o.Shipping, Billing: o.Billing, Method: o.Method, MethodName: o.MethodName,
		SubtotalCents: o.SubtotalCents, ShippingCents: o.ShippingCents, TotalCents: o.TotalCents, Created: o.Created}
	if withToken {
		out.Token = o.Token
		out.PaymentSKU = strings.Join([]string{OrderSKU, o.Reference, o.Token}, catalog.Sep)
	}
	return out
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (s *Shop) quote(in cartIn) (catalog.Quote, quoteOut, error) {
	q, err := s.Catalog.Quote(in.Lang, in.Items, in.Country, in.Method, s.cfg.Rules)
	out := quoteOut{Currency: q.Currency, Method: q.Method.ID}
	var units int64
	for _, it := range q.Items {
		units += it.Quantity
		out.Lines = append(out.Lines, lineOut{SKU: it.SKU, Name: it.Name, Options: strings.Join(it.Options, " / "), Quantity: it.Quantity,
			UnitCents: it.UnitCents, TotalCents: it.UnitCents * it.Quantity, URL: it.Product.URL, Image: it.Image})
	}
	for _, m := range s.Catalog.Methods(in.Lang, in.Country) {
		out.Methods = append(out.Methods, methodOut{ID: m.ID, Title: m.Title, Description: m.Description,
			CostCents: m.ShippingCost(q.SubtotalCents, units), RequiresAddress: m.RequiresAddress})
	}
	out.SubtotalCents, out.TotalCents = q.SubtotalCents, q.SubtotalCents
	if err == nil {
		out.ShippingCents, out.TotalCents = q.ShippingCents, q.TotalCents
	}
	return q, out, err
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return false
	}
	return true
}

// handleQuote: POST {lang, items, country, method} → prices, delivery methods and totals.
// An unknown method still returns the lines and the methods (with an error message).
func (s *Shop) handleQuote(w http.ResponseWriter, r *http.Request) {
	var in cartIn
	if !decode(w, r, &in) {
		return
	}
	_, out, err := s.quote(in)
	if err != nil && len(out.Lines) == 0 {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		w.Header().Set("X-Quote-Error", strings.TrimPrefix(err.Error(), payments.ErrInvalidOrder.Error()+": "))
	}
	writeJSON(w, http.StatusOK, out)
}

func clean(a *orders.Address) {
	for _, f := range []*string{&a.FirstName, &a.LastName, &a.Company, &a.Line1, &a.Line2, &a.PostalCode, &a.City, &a.Country, &a.Phone} {
		*f = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(*f))
		if len(*f) > 200 {
			*f = (*f)[:200]
		}
	}
	a.Country = strings.ToUpper(a.Country)
}

// handleCheckout: POST the delivery form → a draft order and the payment SKU.
func (s *Shop) handleCheckout(w http.ResponseWriter, r *http.Request) {
	var in cartIn
	if !decode(w, r, &in) {
		return
	}
	if in.Website != "" {
		writeErr(w, http.StatusBadRequest, "invalid form")
		return
	}
	clean(&in.Shipping)
	if in.Billing != nil {
		clean(in.Billing)
	}
	if in.Country == "" {
		in.Country = in.Shipping.Country
	}
	in.Shipping.Country = strings.ToUpper(in.Country)
	rules := s.Catalog.File(in.Lang).Checkout
	addr, err := mail.ParseAddress(strings.TrimSpace(in.Email))
	var missing []string
	if err != nil {
		missing = append(missing, "email")
	}
	if in.Shipping.FirstName == "" && in.Shipping.LastName == "" {
		missing = append(missing, "name")
	}
	if rules.RequireTerms && !in.Terms {
		missing = append(missing, "accept_terms")
	}
	if rules.RequirePhone && in.Shipping.Phone == "" {
		missing = append(missing, "phone")
	}
	q, _, qerr := s.quote(in)
	if qerr != nil {
		writeErr(w, http.StatusUnprocessableEntity, strings.TrimPrefix(qerr.Error(), payments.ErrInvalidOrder.Error()+": "))
		return
	}
	if q.Method.RequiresAddress && (in.Shipping.Line1 == "" || in.Shipping.PostalCode == "" || in.Shipping.City == "") {
		missing = append(missing, "address")
	}
	if len(missing) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "missing or invalid fields", "fields": missing})
		return
	}
	notes := strings.TrimSpace(in.Notes)
	if len(notes) > 2000 {
		notes = notes[:2000]
	}
	now := time.Now().UTC()
	o := &orders.Order{
		Reference: orders.NewReference(s.Catalog.Info().ReferencePrefix), Token: orders.NewToken(), Lang: q.Lang, Currency: q.Currency,
		Email: addr.Address, Shipping: in.Shipping, Billing: in.Billing, Method: q.Method.ID, MethodName: q.Method.Title,
		SubtotalCents: q.SubtotalCents, ShippingCents: q.ShippingCents, TotalCents: q.TotalCents, Notes: notes,
		AcceptedTerms: in.Terms, Created: now,
	}
	for _, it := range q.Items {
		o.Lines = append(o.Lines, orders.Line{SKU: it.SKU, Name: it.Name, Options: strings.Join(it.Options, " / "), Quantity: it.Quantity,
			UnitCents: it.UnitCents, URL: it.Product.URL, Image: it.Image})
	}
	o.SetStatus(orders.Draft, "delivery details received")
	if err := s.Orders.Create(r.Context(), o); err != nil {
		s.log.Printf("shop: create order: %v", err)
		writeErr(w, http.StatusInternalServerError, "could not save the order")
		return
	}
	writeJSON(w, http.StatusCreated, toOrderOut(o, true))
}

// handleOrder: GET /orders/<ref>?token=… → the customer's own order (thank-you page).
func (s *Shop) handleOrder(w http.ResponseWriter, r *http.Request) {
	ref := strings.Trim(strings.TrimPrefix(r.URL.Path, s.cfg.APIPrefix+"/orders/"), "/")
	o, err := s.Orders.Get(r.Context(), ref)
	if err != nil || subtle.ConstantTimeCompare([]byte(o.Token), []byte(r.URL.Query().Get("token"))) != 1 {
		writeErr(w, http.StatusNotFound, "order not found")
		return
	}
	writeJSON(w, http.StatusOK, toOrderOut(o, false))
}

// pricer prices "@order|ref|token" carts from the order store; other carts are
// refused unless AllowDirectCart (then priced from the catalog, without delivery).
func (s *Shop) pricer() payments.Pricer {
	direct := s.Catalog.Pricer(s.cfg.Rules)
	return payments.PricerFunc(func(ctx context.Context, r *http.Request, cart payments.Cart) (payments.Order, error) {
		if len(cart.Items) == 1 && strings.HasPrefix(cart.Items[0].SKU, OrderSKU+catalog.Sep) {
			parts := strings.Split(cart.Items[0].SKU, catalog.Sep)
			if len(parts) != 3 {
				return payments.Order{}, fmt.Errorf("%w: bad order reference", payments.ErrInvalidOrder)
			}
			o, err := s.Orders.Get(ctx, parts[1])
			if err != nil || subtle.ConstantTimeCompare([]byte(o.Token), []byte(parts[2])) != 1 {
				return payments.Order{}, fmt.Errorf("%w: unknown order", payments.ErrInvalidOrder)
			}
			if !o.Payable() {
				return payments.Order{}, fmt.Errorf("%w: order %s is already %s", payments.ErrInvalidOrder, o.Reference, o.Status)
			}
			po := payments.Order{Reference: o.Reference, Currency: o.Currency, Shipping: o.ShippingCents, Email: o.Email,
				Description: strings.TrimSpace(s.cfg.Name + " " + o.Reference), Metadata: map[string]string{"lang": o.Lang}}
			if cart.Email != "" {
				po.Email = cart.Email
			}
			for _, l := range o.Lines {
				name := l.Name
				if l.Options != "" {
					name += " (" + l.Options + ")"
				}
				po.Items = append(po.Items, payments.LineItem{SKU: l.SKU, Name: name, Quantity: l.Quantity, UnitAmount: l.UnitCents})
			}
			return po, nil
		}
		if !s.cfg.AllowDirectCart {
			return payments.Order{}, fmt.Errorf("%w: complete the delivery step first", payments.ErrInvalidOrder)
		}
		return direct.Price(ctx, r, cart)
	})
}

func (s *Shop) onOrderCreated(ctx context.Context, provider, providerID string, po payments.Order) error {
	_, err := s.Orders.Update(ctx, po.Reference, func(o *orders.Order) error {
		o.Provider, o.PaymentID = provider, providerID
		if o.Status != orders.Paid {
			o.SetStatus(orders.Pending, provider+" "+providerID)
		}
		return nil
	})
	if errors.Is(err, orders.ErrNotFound) {
		err = nil // direct cart, no stored order
	}
	if err == nil && s.cfg.OnOrderCreated != nil {
		err = s.cfg.OnOrderCreated(ctx, provider, providerID, po)
	}
	return err
}

func (s *Shop) onEvent(ctx context.Context, e payments.Event) error {
	var status orders.Status
	switch e.Type {
	case payments.EventPaymentSucceeded:
		status = orders.Paid
	case payments.EventPaymentFailed:
		status = orders.Failed
	case payments.EventPaymentCanceled:
		status = orders.Canceled
	case payments.EventPaymentRefunded:
		status = orders.Refunded
	case payments.EventPaymentPending:
		status = orders.Pending
	}
	var notify bool
	o, err := s.Orders.Update(ctx, e.OrderReference, func(o *orders.Order) error {
		if status == "" || o.Status == status || (o.Status == orders.Paid || o.Status == orders.Shipped) && status != orders.Refunded {
			return nil // duplicate or late event
		}
		note := fmt.Sprintf("%s %s %s %s", e.Provider, e.PaymentID, payments.FormatDecimal(e.Amount, e.Currency), e.Currency)
		if status == orders.Paid && e.Amount != 0 && e.Amount != o.TotalCents {
			note += fmt.Sprintf(" — AMOUNT MISMATCH, order total %s", payments.FormatDecimal(o.TotalCents, o.Currency))
			s.log.Printf("shop: order %s: %s", o.Reference, note)
		}
		o.Provider = e.Provider
		if e.PaymentID != "" {
			o.PaymentID = e.PaymentID
		}
		o.SetStatus(status, note)
		if status == orders.Paid && !o.Notified {
			o.Notified, notify = true, true
		}
		return nil
	})
	switch {
	case errors.Is(err, orders.ErrNotFound):
		s.log.Printf("shop: payment event for unknown order %q (%s %s)", e.OrderReference, e.Provider, e.Type)
	case err != nil:
		return err
	case notify:
		s.sendOrderMails(o)
		if s.cfg.OnPaid != nil {
			if err := s.cfg.OnPaid(ctx, o); err != nil {
				s.log.Printf("shop: OnPaid %s: %v", o.Reference, err)
			}
		}
	}
	if s.cfg.OnEvent != nil {
		return s.cfg.OnEvent(ctx, e)
	}
	return nil
}

// Admin API, enabled when Config.AdminToken is set:
//
//	GET  <prefix>/admin/orders              all orders (newest first)
//	GET  <prefix>/admin/orders/<ref>        one order, with history
//	POST <prefix>/admin/orders/<ref>        {"status":"shipped","note":"tracking 123"}
func (s *Shop) handleAdmin(w http.ResponseWriter, r *http.Request) {
	auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if s.cfg.AdminToken == "" || subtle.ConstantTimeCompare([]byte(auth), []byte(s.cfg.AdminToken)) != 1 {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	ref := strings.Trim(strings.TrimPrefix(r.URL.Path, s.cfg.APIPrefix+"/admin/orders"), "/")
	switch {
	case ref == "" && r.Method == http.MethodGet:
		list, err := s.Orders.List(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, list)
	case ref != "" && r.Method == http.MethodGet:
		o, err := s.Orders.Get(r.Context(), ref)
		if err != nil {
			writeErr(w, http.StatusNotFound, "order not found")
			return
		}
		writeJSON(w, http.StatusOK, o)
	case ref != "" && r.Method == http.MethodPost:
		var in struct {
			Status orders.Status `json:"status"`
			Note   string        `json:"note"`
		}
		if !decode(w, r, &in) {
			return
		}
		o, err := s.Orders.Update(r.Context(), ref, func(o *orders.Order) error {
			o.SetStatus(in.Status, in.Note)
			return nil
		})
		if err != nil {
			writeErr(w, http.StatusNotFound, "order not found")
			return
		}
		writeJSON(w, http.StatusOK, o)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
