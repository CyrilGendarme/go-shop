package orders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Shipment is a parcel sent to the customer.
type Shipment struct {
	ID             string    `json:"id"`
	Carrier        string    `json:"carrier,omitempty"`
	TrackingNumber string    `json:"tracking_number,omitempty"`
	TrackingURL    string    `json:"tracking_url,omitempty"`
	SKUs           []string  `json:"skus,omitempty"` // empty = the whole order
	Supplier       string    `json:"supplier,omitempty"`
	Created        time.Time `json:"created"`

	// Set by a tracking service (17TRACK, AfterShip) or the supplier.
	Status    string       `json:"status,omitempty"` // tracking.Status
	ETA       string       `json:"eta,omitempty"`    // expected delivery day, 2006-01-02
	Events    []TrackEvent `json:"events,omitempty"` // newest first
	TrackedBy string       `json:"tracked_by,omitempty"`
	TrackedID string       `json:"tracked_id,omitempty"`
	Checked   time.Time    `json:"checked,omitempty"`
}

// TrackEvent is a scan of a parcel by the carrier.
type TrackEvent struct {
	Time     time.Time `json:"time"`
	Text     string    `json:"text"`
	Location string    `json:"location,omitempty"`
}

// Parcel is a parcel reported by a supplier.
type Parcel struct {
	Carrier string       `json:"carrier,omitempty"`
	Number  string       `json:"number"`
	URL     string       `json:"url,omitempty"`
	Events  []TrackEvent `json:"events,omitempty"`
}

// Refund is money sent back to the customer.
type Refund struct {
	ID          string    `json:"id,omitempty"` // provider refund id
	Provider    string    `json:"provider,omitempty"`
	AmountCents int64     `json:"amount_cents"`
	Reason      string    `json:"reason,omitempty"`
	Restocked   bool      `json:"restocked,omitempty"`
	Manual      bool      `json:"manual,omitempty"` // recorded only (bank transfer, cash…)
	Time        time.Time `json:"time"`
}

// SupplierOrder is an order placed at a supplier (AliExpress…) for some lines.
type SupplierOrder struct {
	Supplier       string    `json:"supplier"`
	OrderIDs       []string  `json:"order_ids,omitempty"`
	SKUs           []string  `json:"skus,omitempty"`
	Status         string    `json:"status"` // placed, failed, shipped, delivered, canceled, or the supplier's own status
	Error          string    `json:"error,omitempty"`
	Carrier        string    `json:"carrier,omitempty"`
	TrackingNumber string    `json:"tracking_number,omitempty"` // every number, comma separated
	Parcels        []Parcel  `json:"parcels,omitempty"`
	CostCents      int64     `json:"cost_cents,omitempty"`
	Currency       string    `json:"currency,omitempty"`
	Created        time.Time `json:"created"`
	Updated        time.Time `json:"updated"`
}

// Note is an internal note of the shop team (never shown to the customer).
type Note struct {
	Time   time.Time `json:"time"`
	Author string    `json:"author,omitempty"`
	Text   string    `json:"text"`
}

// AddNote appends an internal note.
func (o *Order) AddNote(author, text string) {
	o.AdminNotes = append(o.AdminNotes, Note{Time: time.Now().UTC(), Author: author, Text: text})
}

// Units is the number of items ordered.
func (o *Order) Units() int64 {
	var n int64
	for _, l := range o.Lines {
		n += l.Quantity
	}
	return n
}

// Recalculate sets the subtotal and total from the lines, shipping and discount.
func (o *Order) Recalculate() {
	o.SubtotalCents = 0
	for _, l := range o.Lines {
		o.SubtotalCents += l.UnitCents * l.Quantity
	}
	o.TotalCents = o.SubtotalCents + o.ShippingCents - o.DiscountCents
	if o.TotalCents < 0 {
		o.TotalCents = 0
	}
}

// Tracking returns the latest shipment, if any.
func (o *Order) Tracking() *Shipment {
	if len(o.Shipments) == 0 {
		return nil
	}
	return &o.Shipments[len(o.Shipments)-1]
}

// HasTag reports whether the order carries tag t.
func (o *Order) HasTag(t string) bool {
	for _, x := range o.Tags {
		if strings.EqualFold(x, t) {
			return true
		}
	}
	return false
}

// Query filters a list of orders (admin panel, API).
type Query struct {
	Status   []Status  // any of these (empty = all but drafts unless Drafts)
	Drafts   bool      // include drafts when Status is empty
	Search   string    // reference, email, name, city, SKU, tracking number, supplier id
	Email    string    // exact customer email (case-insensitive)
	From, To time.Time // created between (To exclusive); zero = open
	Tag      string
	Supplier string // has a supplier order at this supplier ("none" = none yet, "failed" = refused by one)
	Offset   int
	Limit    int // 0 = all
}

// Match reports whether o passes the filters of q.
func (q Query) Match(o *Order) bool {
	if len(q.Status) > 0 {
		ok := false
		for _, s := range q.Status {
			ok = ok || o.Status == s
		}
		if !ok {
			return false
		}
	} else if !q.Drafts && o.Status == Draft {
		return false
	}
	if q.Email != "" && !strings.EqualFold(q.Email, o.Email) {
		return false
	}
	if !q.From.IsZero() && o.Created.Before(q.From) || !q.To.IsZero() && !o.Created.Before(q.To) {
		return false
	}
	if q.Tag != "" && !o.HasTag(q.Tag) {
		return false
	}
	if q.Supplier != "" {
		has := false
		for _, so := range o.Supplier {
			has = has || so.Supplier == q.Supplier || q.Supplier == "failed" && so.Status == "failed"
		}
		if q.Supplier == "none" {
			has = len(o.Supplier) == 0
		}
		if !has {
			return false
		}
	}
	if s := strings.ToLower(strings.TrimSpace(q.Search)); s != "" {
		hay := []string{o.Reference, o.Email, o.Shipping.Name(), o.Shipping.City, o.Shipping.Company, o.Shipping.Phone, o.ExternalID, o.PaymentID, o.InvoiceNumber, o.DiscountCode}
		for _, l := range o.Lines {
			hay = append(hay, l.SKU, l.Name)
		}
		for _, sh := range o.Shipments {
			hay = append(hay, sh.TrackingNumber)
		}
		for _, so := range o.Supplier {
			hay = append(hay, so.OrderIDs...)
			hay = append(hay, so.TrackingNumber)
		}
		if !strings.Contains(strings.ToLower(strings.Join(hay, "\x00")), s) {
			return false
		}
	}
	return true
}

// Find lists the orders matching q (newest first) and the total before paging.
func Find(ctx context.Context, st Store, q Query) ([]*Order, int, error) {
	all, err := st.List(ctx)
	if err != nil {
		return nil, 0, err
	}
	var out []*Order
	for _, o := range all {
		if q.Match(o) {
			out = append(out, o)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	total := len(out)
	if q.Offset > 0 {
		if q.Offset >= len(out) {
			out = nil
		} else {
			out = out[q.Offset:]
		}
	}
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, total, nil
}

// Delete implements Store.
func (s *FileStore) Delete(_ context.Context, ref string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.path(ref)
	if err != nil {
		return err
	}
	if err := os.Remove(p); errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	return nil
}

// Delete implements Store.
func (s *MemStore) Delete(_ context.Context, ref string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[ref]; !ok {
		return ErrNotFound
	}
	delete(s.m, ref)
	return nil
}

// Counter hands out gap-free numbers (invoice numbers) and keeps them in a file.
type Counter struct {
	Path string
	mu   sync.Mutex
}

// Next returns the next number for key (e.g. the year), starting at 1.
func (c *Counter) Next(key string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := map[string]int{}
	if b, err := os.ReadFile(c.Path); err == nil {
		if err := json.Unmarshal(b, &m); err != nil {
			return 0, fmt.Errorf("orders: counter %s: %w", c.Path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	m[key]++
	b, _ := json.MarshalIndent(m, "", "  ")
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o700); err != nil {
		return 0, err
	}
	tmp := c.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return 0, err
	}
	return m[key], os.Rename(tmp, c.Path)
}
