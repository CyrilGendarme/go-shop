// Package orders stores shop orders: created as drafts by the delivery step,
// then moved through pending → paid (or failed / canceled / refunded) by the
// go-payments events. FileStore keeps one JSON file per order, which is enough
// for a small shop and easy to back up; implement Store for a database.
package orders

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Status of an order.
type Status string

const (
	Draft    Status = "draft"    // delivery details saved, not paid yet
	Pending  Status = "pending"  // payment started at the provider
	Paid     Status = "paid"     // payment succeeded: ship it
	Failed   Status = "failed"   // payment failed (the customer can retry)
	Canceled Status = "canceled" // payment canceled
	Refunded Status = "refunded"
	Shipped  Status = "shipped" // set by the shop owner
	// Statuses of the fulfilment workflow (admin panel, supplier sync).
	Processing Status = "processing" // paid, being prepared (or ordered at the supplier)
	OnHold     Status = "on_hold"    // paid, waiting (stock, question to the customer…)
	Delivered  Status = "delivered"  // the carrier delivered the parcel
	// PartiallyRefunded: part of the amount went back to the customer.
	PartiallyRefunded Status = "partially_refunded"
)

// Statuses lists every status, in workflow order.
var Statuses = []Status{Draft, Pending, Paid, Processing, OnHold, Shipped, Delivered, Failed, Canceled, PartiallyRefunded, Refunded}

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	for _, x := range Statuses {
		if x == s {
			return true
		}
	}
	return false
}

// IsPaid reports whether the money was received (and not entirely refunded).
func (s Status) IsPaid() bool {
	switch s {
	case Paid, Processing, OnHold, Shipped, Delivered, PartiallyRefunded:
		return true
	}
	return false
}

// Address of the customer.
type Address struct {
	FirstName  string `json:"first_name"`
	LastName   string `json:"last_name"`
	Company    string `json:"company,omitempty"`
	Line1      string `json:"line1"`
	Line2      string `json:"line2,omitempty"`
	PostalCode string `json:"postal_code"`
	City       string `json:"city"`
	Region     string `json:"region,omitempty"` // state / province, when the country needs one
	Country    string `json:"country"`          // ISO 3166-1 alpha-2
	Phone      string `json:"phone,omitempty"`
}

// Name is "First Last".
func (a Address) Name() string { return strings.TrimSpace(a.FirstName + " " + a.LastName) }

// Lines formats the address for an email.
func (a Address) Lines() string {
	var b []string
	for _, s := range []string{a.Name(), a.Company, a.Line1, a.Line2, strings.TrimSpace(a.PostalCode + " " + a.City), a.Country, a.Phone} {
		if s != "" {
			b = append(b, s)
		}
	}
	return strings.Join(b, "\n")
}

// Line is a priced cart line.
type Line struct {
	SKU       string `json:"sku"`
	Name      string `json:"name"`
	Options   string `json:"options,omitempty"`
	Quantity  int64  `json:"quantity"`
	UnitCents int64  `json:"unit_cents"`
	URL       string `json:"url,omitempty"`
	Image     string `json:"image,omitempty"`
}

// Change is one entry of the order history.
type Change struct {
	Time   time.Time `json:"time"`
	Status Status    `json:"status"`
	Note   string    `json:"note,omitempty"`
}

// Order is everything the shop needs to ship and account for a sale.
type Order struct {
	Reference string `json:"reference"`
	// Token lets the customer's browser read its own order (thank-you page).
	Token    string `json:"token"`
	Status   Status `json:"status"`
	Lang     string `json:"lang"`
	Currency string `json:"currency"`
	Email    string `json:"email"`

	Lines         []Line   `json:"lines"`
	Shipping      Address  `json:"shipping"`
	Billing       *Address `json:"billing,omitempty"` // nil = same as shipping
	Method        string   `json:"method"`
	MethodName    string   `json:"method_name"`
	SubtotalCents int64    `json:"subtotal_cents"`
	ShippingCents int64    `json:"shipping_cents"`
	TotalCents    int64    `json:"total_cents"`
	Notes         string   `json:"notes,omitempty"`
	AcceptedTerms bool     `json:"accepted_terms"`

	Provider  string    `json:"provider,omitempty"`
	PaymentID string    `json:"payment_id,omitempty"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	PaidAt    time.Time `json:"paid_at,omitempty"`
	History   []Change  `json:"history"`
	// Withdrawals are the consumer's withdrawal statements (EU right of withdrawal).
	Withdrawals []Withdrawal `json:"withdrawals,omitempty"`
	// Notified is set once the confirmation emails went out (they are sent once).
	Notified bool `json:"notified,omitempty"`

	// Discount code applied at checkout and its value (already deducted from TotalCents).
	DiscountCode  string `json:"discount_code,omitempty"`
	DiscountCents int64  `json:"discount_cents,omitempty"`

	// Source of the order: "web" (checkout), "api" (order API) or "admin".
	Source     string `json:"source,omitempty"`
	ExternalID string `json:"external_id,omitempty"` // id in the system that sent it (API)

	Shipments     []Shipment        `json:"shipments,omitempty"`
	DeliveredAt   time.Time         `json:"delivered_at,omitempty"`
	Refunds       []Refund          `json:"refunds,omitempty"`
	RefundedCents int64             `json:"refunded_cents,omitempty"`
	Supplier      []SupplierOrder   `json:"supplier_orders,omitempty"`
	AdminNotes    []Note            `json:"admin_notes,omitempty"`
	InvoiceNumber string            `json:"invoice_number,omitempty"`
	InvoiceDate   time.Time         `json:"invoice_date,omitempty"`
	Tags          []string          `json:"tags,omitempty"`
	Meta          map[string]string `json:"meta,omitempty"`
	// StockTaken is set when the ordered quantities were taken from the stock.
	StockTaken bool `json:"stock_taken,omitempty"`
}

// Withdrawal is a withdrawal statement sent through the shop's withdrawal form.
type Withdrawal struct {
	Time  time.Time `json:"time"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
	Note  string    `json:"note,omitempty"`
}

// SetStatus changes the status and records it.
func (o *Order) SetStatus(s Status, note string) {
	now := time.Now().UTC()
	o.Status, o.Updated = s, now
	if s == Paid && o.PaidAt.IsZero() {
		o.PaidAt = now
	}
	o.History = append(o.History, Change{Time: now, Status: s, Note: note})
}

// Payable reports whether the customer may (still) pay this order.
func (o *Order) Payable() bool {
	return o.Status == Draft || o.Status == Pending || o.Status == Failed || o.Status == Canceled
}

// ErrNotFound is returned by Get and Update for an unknown reference.
var ErrNotFound = errors.New("orders: not found")

// Store persists orders.
type Store interface {
	Create(ctx context.Context, o *Order) error
	Get(ctx context.Context, ref string) (*Order, error)
	// Update loads the order, calls fn and saves the result atomically.
	Update(ctx context.Context, ref string, fn func(*Order) error) (*Order, error)
	List(ctx context.Context) ([]*Order, error)
	// Delete removes an order (admin: abandoned drafts, test orders).
	Delete(ctx context.Context, ref string) error
}

// NewReference returns an order reference such as "GM-20261214-8F3A2C".
func NewReference(prefix string) string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	ref := time.Now().UTC().Format("20060102") + "-" + strings.ToUpper(hex.EncodeToString(b))
	if prefix != "" {
		ref = prefix + "-" + ref
	}
	return ref
}

// NewToken returns a random secret.
func NewToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var validRef = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)

// ValidReference rejects anything that is not a plain reference (also guards file paths).
func ValidReference(ref string) bool { return validRef.MatchString(ref) }

// FileStore keeps <Dir>/<reference>.json.
type FileStore struct {
	Dir string
	mu  sync.Mutex
}

// NewFileStore creates the directory if needed.
func NewFileStore(dir string) (*FileStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &FileStore{Dir: dir}, nil
}

func (s *FileStore) path(ref string) (string, error) {
	if !ValidReference(ref) {
		return "", ErrNotFound
	}
	return filepath.Join(s.Dir, ref+".json"), nil
}

func (s *FileStore) read(ref string) (*Order, error) {
	p, err := s.path(ref)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var o Order
	if err := json.Unmarshal(b, &o); err != nil {
		return nil, fmt.Errorf("orders: %s: %w", ref, err)
	}
	return &o, nil
}

func (s *FileStore) write(o *Order) error {
	p, err := s.path(o.Reference)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Create implements Store.
func (s *FileStore) Create(_ context.Context, o *Order) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.path(o.Reference)
	if err != nil {
		return err
	}
	if _, err := os.Stat(p); err == nil {
		return fmt.Errorf("orders: %s already exists", o.Reference)
	}
	return s.write(o)
}

// Get implements Store.
func (s *FileStore) Get(_ context.Context, ref string) (*Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(ref)
}

// Update implements Store.
func (s *FileStore) Update(_ context.Context, ref string, fn func(*Order) error) (*Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, err := s.read(ref)
	if err != nil {
		return nil, err
	}
	if err := fn(o); err != nil {
		return nil, err
	}
	o.Updated = time.Now().UTC()
	return o, s.write(o)
}

// List implements Store (newest first).
func (s *FileStore) List(_ context.Context) ([]*Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, err := filepath.Glob(filepath.Join(s.Dir, "*.json"))
	if err != nil {
		return nil, err
	}
	var out []*Order
	for _, f := range files {
		if o, err := s.read(strings.TrimSuffix(filepath.Base(f), ".json")); err == nil {
			out = append(out, o)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, nil
}

// PruneDrafts deletes drafts older than age (abandoned checkouts).
func (s *FileStore) PruneDrafts(age time.Duration) (int, error) {
	list, err := s.List(context.Background())
	if err != nil {
		return 0, err
	}
	n := 0
	for _, o := range list {
		if o.Status == Draft && time.Since(o.Updated) > age {
			if p, err := s.path(o.Reference); err == nil && os.Remove(p) == nil {
				n++
			}
		}
	}
	return n, nil
}

// MemStore is an in-memory Store for tests.
type MemStore struct {
	mu sync.Mutex
	m  map[string]Order
}

// NewMemStore returns an empty MemStore.
func NewMemStore() *MemStore { return &MemStore{m: map[string]Order{}} }

func clone(o Order) *Order {
	b, _ := json.Marshal(o)
	var c Order
	_ = json.Unmarshal(b, &c)
	return &c
}

// Create implements Store.
func (s *MemStore) Create(_ context.Context, o *Order) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[o.Reference]; ok {
		return fmt.Errorf("orders: %s already exists", o.Reference)
	}
	s.m[o.Reference] = *clone(*o)
	return nil
}

// Get implements Store.
func (s *MemStore) Get(_ context.Context, ref string) (*Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.m[ref]
	if !ok {
		return nil, ErrNotFound
	}
	return clone(o), nil
}

// Update implements Store.
func (s *MemStore) Update(_ context.Context, ref string, fn func(*Order) error) (*Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.m[ref]
	if !ok {
		return nil, ErrNotFound
	}
	c := clone(o)
	if err := fn(c); err != nil {
		return nil, err
	}
	s.m[ref] = *clone(*c)
	return c, nil
}

// List implements Store.
func (s *MemStore) List(_ context.Context) ([]*Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*Order
	for _, o := range s.m {
		out = append(out, clone(o))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, nil
}
