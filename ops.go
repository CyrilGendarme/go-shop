package shop

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	payments "github.com/CyrilGendarme/go-payments"
	"github.com/CyrilGendarme/go-shop/catalog"
	"github.com/CyrilGendarme/go-shop/coupons"
	"github.com/CyrilGendarme/go-shop/orders"
	"github.com/CyrilGendarme/go-shop/webhooks"
)

// Order operations shared by the admin panel and the order API.

// apiOrder is the order as sent to webhooks and the API (without the customer token).
func (s *Shop) apiOrder(o *orders.Order) *orders.Order {
	c := *o
	c.Token = ""
	return &c
}

// NewOrder is an order created by the API or the admin panel.
type NewOrder struct {
	ExternalID    string          `json:"external_id"`
	Lang          string          `json:"lang"`
	Email         string          `json:"email"`
	Items         []NewOrderItem  `json:"items"`
	Shipping      orders.Address  `json:"shipping"`
	Billing       *orders.Address `json:"billing"`
	Method        string          `json:"method"`         // delivery method id (empty = first available)
	ShippingCents *int64          `json:"shipping_cents"` // override the delivery price
	Coupon        string          `json:"coupon"`
	Notes         string          `json:"notes"`
	// Status "pending" (default: the customer pays through the payment link) or
	// "paid" (already paid elsewhere: marketplace, bank transfer, cash…).
	Status     orders.Status     `json:"status"`
	Payment    string            `json:"payment"` // payment reference / provider when paid elsewhere
	Tags       []string          `json:"tags"`
	Meta       map[string]string `json:"meta"`
	SendEmails *bool             `json:"send_emails"` // default true
}

// NewOrderItem is a line of NewOrder. UnitCents overrides the catalog price;
// Name makes a custom line (no catalog product) when SKU is not in the catalog.
type NewOrderItem struct {
	SKU       string `json:"sku"`
	Quantity  int64  `json:"quantity"`
	UnitCents *int64 `json:"unit_cents"`
	Name      string `json:"name"`
}

// CreateOrder prices and stores an order from the API or the admin panel.
func (s *Shop) CreateOrder(ctx context.Context, in NewOrder, source, author string) (*orders.Order, error) {
	if in.ExternalID != "" {
		if list, _, err := orders.Find(ctx, s.Orders, orders.Query{Drafts: true}); err == nil {
			for _, o := range list {
				if o.ExternalID == in.ExternalID && o.Source == source {
					return o, nil // idempotent
				}
			}
		}
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(in.Email))
	if err != nil {
		return nil, fmt.Errorf("email: %w", err)
	}
	if len(in.Items) == 0 {
		return nil, errors.New("items: at least one")
	}
	clean(&in.Shipping)
	if in.Billing != nil {
		clean(in.Billing)
	}
	lang := s.Catalog.Lang(in.Lang)
	cur := s.Catalog.Currency()
	o := &orders.Order{Reference: orders.NewReference(s.Catalog.Info().ReferencePrefix), Token: orders.NewToken(), Lang: lang,
		Currency: cur, Email: addr.Address, Shipping: in.Shipping, Billing: in.Billing, Notes: strings.TrimSpace(in.Notes),
		Created: time.Now().UTC(), Source: source, ExternalID: in.ExternalID, Tags: in.Tags, Meta: in.Meta}
	var catItems []payments.CartItem
	for _, it := range in.Items {
		if it.Quantity < 1 || it.Quantity > 999 {
			return nil, fmt.Errorf("items: bad quantity for %q", it.SKU)
		}
		ci, err := s.Catalog.Item(lang, it.SKU, it.Quantity, 999)
		switch {
		case err == nil:
			l := orders.Line{SKU: it.SKU, Name: ci.Name, Options: strings.Join(ci.Options, " / "), Quantity: it.Quantity,
				UnitCents: ci.UnitCents, URL: ci.Product.URL, Image: ci.Image}
			if it.UnitCents != nil {
				l.UnitCents = *it.UnitCents
			}
			o.Lines = append(o.Lines, l)
			catItems = append(catItems, payments.CartItem{SKU: it.SKU, Quantity: it.Quantity})
		case it.Name != "" && it.UnitCents != nil:
			o.Lines = append(o.Lines, orders.Line{SKU: it.SKU, Name: it.Name, Quantity: it.Quantity, UnitCents: *it.UnitCents})
		default:
			return nil, fmt.Errorf("items: %s", strings.TrimPrefix(err.Error(), payments.ErrInvalidOrder.Error()+": "))
		}
	}
	// Delivery: the shop's method for the country, unless overridden.
	country := in.Shipping.Country
	if country == "" {
		return nil, errors.New("shipping.country is required")
	}
	ms := s.Catalog.Methods(lang, country)
	var method = in.Method
	if method == "" && len(ms) > 0 {
		method = ms[0].ID
	}
	for _, m := range ms {
		if m.ID == method {
			o.Method, o.MethodName = m.ID, m.Title
		}
	}
	if o.Method == "" && in.ShippingCents == nil {
		return nil, fmt.Errorf("method: %q does not deliver to %s", method, country)
	}
	if in.ShippingCents != nil {
		o.ShippingCents = *in.ShippingCents
		if o.Method == "" {
			o.Method, o.MethodName = method, method
		}
	} else if len(catItems) > 0 {
		q, err := s.Catalog.Quote(lang, catItems, country, o.Method, s.cfg.Rules)
		if errors.Is(err, catalog.ErrUndeliverable) {
			return nil, fmt.Errorf("items: %s", strings.TrimPrefix(err.Error(), payments.ErrInvalidOrder.Error()+": "))
		}
		if err == nil {
			o.ShippingCents = q.ShippingCents
		}
	}
	o.Recalculate()
	if code := coupons.Normalize(in.Coupon); code != "" {
		var cl []coupons.Line
		for _, l := range o.Lines {
			cl = append(cl, coupons.Line{Product: strings.SplitN(l.SKU, "|", 2)[0], TotalCents: l.UnitCents * l.Quantity})
		}
		r, err := s.Coupons.Apply(code, o.Email, cl)
		if err != nil {
			return nil, fmt.Errorf("coupon: %w", err)
		}
		o.DiscountCode, o.DiscountCents = r.Code, r.DiscountCents
		if r.FreeShipping {
			o.DiscountCents += o.ShippingCents
		}
		o.Recalculate()
	}
	o.SetStatus(orders.Pending, fmt.Sprintf("created by %s (%s)", source, author))
	paid := in.Status == orders.Paid
	if paid {
		o.Provider = "manual"
		if in.Payment != "" {
			o.PaymentID = in.Payment
		}
	}
	if in.SendEmails != nil && !*in.SendEmails {
		if o.Meta == nil {
			o.Meta = map[string]string{}
		}
		o.Meta["quiet"] = "1" // no confirmation email
	}
	if err := s.Orders.Create(ctx, o); err != nil {
		return nil, err
	}
	s.Webhooks.Send(webhooks.OrderCreated, o.Reference, s.apiOrder(o))
	if paid {
		return s.MarkPaid(ctx, o.Reference, strings.TrimSpace("paid outside the site "+in.Payment), author)
	}
	return o, nil
}

// MarkPaid records a payment received outside go-payments (bank transfer, cash…)
// and runs the paid workflow (stock, invoice, emails, suppliers).
func (s *Shop) MarkPaid(ctx context.Context, ref, note, author string) (*orders.Order, error) {
	first := false
	o, err := s.Orders.Update(ctx, ref, func(o *orders.Order) error {
		if o.Status.IsPaid() {
			return fmt.Errorf("order %s is already paid", ref)
		}
		if o.Provider == "" {
			o.Provider = "manual"
		}
		o.SetStatus(orders.Paid, strings.TrimSpace(note+" "+by(author)))
		first, o.Notified = !o.Notified, true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if first {
		s.runPaid(ctx, o)
	}
	return s.Orders.Get(ctx, ref)
}

// runPaid runs afterPaid, without the customer emails for quiet orders (API/admin
// orders created with send_emails false).
func (s *Shop) runPaid(ctx context.Context, o *orders.Order) { s.afterPaid(ctx, o.Reference) }

func by(author string) string {
	if author == "" {
		return ""
	}
	return "(" + author + ")"
}

// SetStatus changes the status of an order; notify emails the customer for the
// statuses that have an email (shipped, delivered, canceled, refunded, on hold).
func (s *Shop) SetStatus(ctx context.Context, ref string, status orders.Status, note string, notify bool, author string) (*orders.Order, error) {
	if !status.Valid() {
		return nil, fmt.Errorf("unknown status %q", status)
	}
	var old orders.Status
	o, err := s.Orders.Update(ctx, ref, func(o *orders.Order) error {
		old = o.Status
		if old == status {
			return nil
		}
		if status == orders.Canceled || status == orders.Refunded {
			s.putBackStock(o, string(status))
		}
		if status == orders.Delivered && o.DeliveredAt.IsZero() {
			o.DeliveredAt = time.Now().UTC()
		}
		o.SetStatus(status, strings.TrimSpace(note+" "+by(author)))
		return nil
	})
	if err != nil || old == status {
		return o, err
	}
	if status.IsPaid() && !old.IsPaid() && old != orders.Refunded && !o.Notified {
		// Marked paid by hand: run the paid workflow.
		_, _ = s.Orders.Update(ctx, ref, func(o *orders.Order) error { o.Notified = true; return nil })
		s.runPaid(ctx, o)
		o, _ = s.Orders.Get(ctx, ref)
	}
	if notify {
		switch status {
		case orders.Shipped:
			s.sendStatusMail(o, mailShipped, o.Tracking())
		case orders.Delivered:
			s.sendStatusMail(o, mailDelivered, nil)
		case orders.Canceled:
			s.sendStatusMail(o, mailCanceled, nil)
		case orders.OnHold:
			s.sendStatusMail(o, mailOnHold, nil)
		case orders.Processing:
			s.sendStatusMail(o, mailProcessing, nil)
		}
	}
	s.Webhooks.Send(webhooks.OrderStatus, ref, map[string]any{"order": s.apiOrder(o), "from": old, "to": status})
	if status == orders.Canceled {
		s.Webhooks.Send(webhooks.OrderCanceled, ref, s.apiOrder(o))
	}
	return o, nil
}

// AddShipment records a parcel (carrier + tracking number), marks the order shipped
// when it covers the whole order, and emails the customer when notify.
func (s *Shop) AddShipment(ctx context.Context, ref string, sh orders.Shipment, notify bool, author string) (*orders.Order, error) {
	sh.TrackingNumber = strings.TrimSpace(sh.TrackingNumber)
	sh.Carrier = strings.TrimSpace(sh.Carrier)
	if sh.TrackingURL == "" {
		sh.TrackingURL = TrackingURL(sh.Carrier, sh.TrackingNumber)
	}
	sh.ID = orders.NewToken()[:8]
	sh.Created = time.Now().UTC()
	o, err := s.Orders.Update(ctx, ref, func(o *orders.Order) error {
		if !o.Status.IsPaid() && o.Status != orders.Pending {
			return fmt.Errorf("order %s is %s", ref, o.Status)
		}
		o.Shipments = append(o.Shipments, sh)
		if len(sh.SKUs) == 0 && o.Status != orders.Shipped && o.Status != orders.Delivered {
			o.SetStatus(orders.Shipped, strings.TrimSpace(sh.Carrier+" "+sh.TrackingNumber+" "+by(author)))
		} else {
			o.AddNote(author, "shipment "+sh.Carrier+" "+sh.TrackingNumber+" ("+strings.Join(sh.SKUs, ", ")+")")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if notify {
		s.sendStatusMail(o, mailShipped, &sh)
	}
	s.Webhooks.Send(webhooks.OrderShipped, ref, map[string]any{"order": s.apiOrder(o), "shipment": sh})
	s.trackSoon(ref)
	return o, nil
}

// RefundRequest is a refund from the admin panel or the API.
type RefundRequest struct {
	AmountCents int64  `json:"amount_cents"` // 0 = everything not refunded yet
	Reason      string `json:"reason"`
	Restock     bool   `json:"restock"`
	Manual      bool   `json:"manual"` // record only: the money was sent back another way
	Notify      bool   `json:"notify"`
}

// Refund sends money back through the payment provider (Stripe or PayPal) or
// records a manual refund, then updates the status (refunded / partially refunded).
func (s *Shop) Refund(ctx context.Context, ref string, rr RefundRequest, author string) (*orders.Order, error) {
	o, err := s.Orders.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	if !o.Status.IsPaid() {
		return nil, fmt.Errorf("order %s is %s: nothing to refund", ref, o.Status)
	}
	left := o.TotalCents - o.RefundedCents
	amount := rr.AmountCents
	if amount <= 0 {
		amount = left
	}
	if amount > left || amount <= 0 {
		return nil, fmt.Errorf("refund: at most %s %s", payments.FormatDecimal(left, o.Currency), o.Currency)
	}
	rec := orders.Refund{AmountCents: amount, Reason: rr.Reason, Restocked: rr.Restock, Manual: rr.Manual, Time: time.Now().UTC(), Provider: o.Provider}
	if !rr.Manual {
		id, err := s.providerRefund(ctx, o, amount)
		if err != nil {
			return nil, err
		}
		rec.ID = id
	}
	o, err = s.Orders.Update(ctx, ref, func(o *orders.Order) error {
		o.Refunds = append(o.Refunds, rec)
		o.RefundedCents += amount
		if rr.Restock {
			s.putBackStock(o, "refund")
		}
		st := orders.PartiallyRefunded
		if o.RefundedCents >= o.TotalCents {
			st = orders.Refunded
		}
		o.SetStatus(st, strings.TrimSpace(fmt.Sprintf("refund %s %s %s %s", payments.FormatDecimal(amount, o.Currency), o.Currency, rr.Reason, by(author))))
		return nil
	})
	if err != nil {
		return nil, err
	}
	if rr.Notify {
		s.sendRefundMail(o, amount)
	}
	s.Webhooks.Send(webhooks.OrderRefunded, ref, map[string]any{"order": s.apiOrder(o), "refund": rec})
	return o, nil
}

func (s *Shop) providerRefund(ctx context.Context, o *orders.Order, amount int64) (string, error) {
	key := "refund-" + o.Reference + "-" + fmt.Sprint(len(o.Refunds)+1)
	switch o.Provider {
	case payments.ProviderStripe:
		if s.stripe == nil || o.PaymentID == "" {
			return "", errors.New("refund: Stripe is not configured or the payment id is missing (use a manual refund)")
		}
		r, err := s.stripe.Refund(ctx, o.PaymentID, amount, key)
		if err != nil {
			return "", err
		}
		return r.ID, nil
	case payments.ProviderPayPal:
		if s.paypal == nil || o.PaymentID == "" {
			return "", errors.New("refund: PayPal is not configured or the capture id is missing (use a manual refund)")
		}
		r, err := s.paypal.RefundCapture(ctx, o.PaymentID, amount, o.Currency, key)
		if err != nil {
			return "", err
		}
		return r.ID, nil
	}
	return "", fmt.Errorf("refund: payment by %q cannot be refunded automatically (use a manual refund)", o.Provider)
}

// EditOrder applies admin edits: addresses, email, notes, tags, lines and prices.
type EditOrder struct {
	Email         *string            `json:"email"`
	Shipping      *orders.Address    `json:"shipping"`
	Billing       *orders.Address    `json:"billing"`
	Notes         *string            `json:"notes"`
	Tags          *[]string          `json:"tags"`
	Lines         *[]orders.Line     `json:"lines"`
	ShippingCents *int64             `json:"shipping_cents"`
	DiscountCents *int64             `json:"discount_cents"`
	Meta          *map[string]string `json:"meta"`
}

// Edit changes an order (the totals are recalculated when lines or prices change).
func (s *Shop) Edit(ctx context.Context, ref string, e EditOrder, author string) (*orders.Order, error) {
	o, err := s.Orders.Update(ctx, ref, func(o *orders.Order) error {
		var what []string
		if e.Email != nil {
			a, err := mail.ParseAddress(*e.Email)
			if err != nil {
				return fmt.Errorf("email: %w", err)
			}
			o.Email = a.Address
			what = append(what, "email")
		}
		if e.Shipping != nil {
			clean(e.Shipping)
			o.Shipping = *e.Shipping
			what = append(what, "shipping address")
		}
		if e.Billing != nil {
			clean(e.Billing)
			if e.Billing.Name() == "" && e.Billing.Line1 == "" {
				o.Billing = nil
			} else {
				o.Billing = e.Billing
			}
			what = append(what, "billing address")
		}
		if e.Notes != nil {
			o.Notes = *e.Notes
			what = append(what, "notes")
		}
		if e.Tags != nil {
			o.Tags = *e.Tags
		}
		if e.Meta != nil {
			o.Meta = *e.Meta
		}
		money := false
		if e.Lines != nil {
			if o.Status.IsPaid() && o.StockTaken {
				s.putBackStock(o, "edit")
				defer s.takeStock(o)
			}
			o.Lines = *e.Lines
			money = true
		}
		if e.ShippingCents != nil {
			o.ShippingCents = *e.ShippingCents
			money = true
		}
		if e.DiscountCents != nil {
			o.DiscountCents = *e.DiscountCents
			money = true
		}
		if money {
			for _, l := range o.Lines {
				if l.Quantity < 1 || l.UnitCents < 0 {
					return fmt.Errorf("line %s: bad quantity or price", l.SKU)
				}
			}
			before := o.TotalCents
			o.Recalculate()
			what = append(what, fmt.Sprintf("items/prices (total %s → %s)", payments.FormatDecimal(before, o.Currency), payments.FormatDecimal(o.TotalCents, o.Currency)))
		}
		if len(what) > 0 {
			o.AddNote(author, "edited: "+strings.Join(what, ", "))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.Webhooks.Send(webhooks.OrderUpdated, ref, s.apiOrder(o))
	return o, nil
}

// Delete removes an unpaid order (drafts, tests). Paid orders must be kept (accounting).
func (s *Shop) Delete(ctx context.Context, ref string) error {
	o, err := s.Orders.Get(ctx, ref)
	if err != nil {
		return err
	}
	if o.Status.IsPaid() || o.Status == orders.Refunded || o.InvoiceNumber != "" {
		return fmt.Errorf("order %s has a payment or an invoice: cancel or refund it instead", ref)
	}
	return s.Orders.Delete(ctx, ref)
}
