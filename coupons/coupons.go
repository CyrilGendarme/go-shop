// Package coupons manages discount codes: a percentage or a fixed amount off the
// items, or free delivery, with optional minimum, dates, usage limits and products.
package coupons

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/CyrilGendarme/go-shop/internal/jsonfile"
)

// Kind of discount.
type Kind string

const (
	Percent      Kind = "percent"       // Value = percentage (1–100) of the items
	Fixed        Kind = "fixed"         // Value = minor units off the items
	FreeShipping Kind = "free_shipping" // delivery is free
)

// Coupon is a discount code.
type Coupon struct {
	Code             string    `json:"code"`
	Kind             Kind      `json:"kind"`
	Value            int64     `json:"value"`
	MinSubtotalCents int64     `json:"min_subtotal_cents,omitempty"`
	StartsAt         time.Time `json:"starts_at,omitempty"`
	ExpiresAt        time.Time `json:"expires_at,omitempty"`
	MaxUses          int       `json:"max_uses,omitempty"` // 0 = unlimited
	OncePerEmail     bool      `json:"once_per_email,omitempty"`
	Products         []string  `json:"products,omitempty"` // product skus it applies to (empty = all)
	Active           bool      `json:"active"`
	Note             string    `json:"note,omitempty"`
	Uses             int       `json:"uses"`
	UsedBy           []string  `json:"used_by,omitempty"` // emails (lower case)
	Created          time.Time `json:"created"`
}

// Errors returned by Apply (shown to the customer through the checkout).
var (
	ErrUnknown  = errors.New("unknown discount code")
	ErrInactive = errors.New("this discount code is not valid (anymore)")
	ErrMinimum  = errors.New("the order is below the minimum for this discount code")
	ErrUsed     = errors.New("this discount code was already used")
	ErrNoItems  = errors.New("this discount code does not apply to these items")
)

var validCode = regexp.MustCompile(`^[A-Z0-9_-]{2,40}$`)

// Normalize upper-cases and trims a code.
func Normalize(code string) string { return strings.ToUpper(strings.TrimSpace(code)) }

// Validate checks a coupon before it is saved.
func (c *Coupon) Validate() error {
	c.Code = Normalize(c.Code)
	if !validCode.MatchString(c.Code) {
		return fmt.Errorf("code: 2–40 letters, digits, - or _")
	}
	switch c.Kind {
	case Percent:
		if c.Value < 1 || c.Value > 100 {
			return fmt.Errorf("percent: 1–100")
		}
	case Fixed:
		if c.Value < 1 {
			return fmt.Errorf("fixed amount must be positive")
		}
	case FreeShipping:
	default:
		return fmt.Errorf("kind: percent, fixed or free_shipping")
	}
	return nil
}

// Line is a priced cart line for Apply.
type Line struct {
	Product    string // product sku
	TotalCents int64
}

// Result of Apply.
type Result struct {
	Code          string `json:"code"`
	DiscountCents int64  `json:"discount_cents"` // off the items
	FreeShipping  bool   `json:"free_shipping"`
}

// Store keeps the coupons in one JSON file.
type Store struct {
	f   *jsonfile.File[map[string]*Coupon]
	Now func() time.Time
}

// Open returns the store kept at path.
func Open(path string) *Store {
	return &Store{f: jsonfile.New[map[string]*Coupon](path), Now: time.Now}
}

// List returns all coupons sorted by code.
func (s *Store) List() ([]*Coupon, error) {
	m, err := s.f.Read()
	out := make([]*Coupon, 0, len(m))
	for _, c := range m {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, err
}

// Get returns a coupon.
func (s *Store) Get(code string) (*Coupon, error) {
	m, err := s.f.Read()
	if err != nil {
		return nil, err
	}
	c, ok := m[Normalize(code)]
	if !ok {
		return nil, ErrUnknown
	}
	return c, nil
}

// Save creates or replaces a coupon (keeping its usage counters).
func (s *Store) Save(c Coupon) (*Coupon, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var out *Coupon
	_, err := s.f.Update(func(m *map[string]*Coupon) error {
		if *m == nil {
			*m = map[string]*Coupon{}
		}
		if old, ok := (*m)[c.Code]; ok {
			c.Uses, c.UsedBy, c.Created = old.Uses, old.UsedBy, old.Created
		}
		if c.Created.IsZero() {
			c.Created = s.Now().UTC()
		}
		cc := c
		(*m)[c.Code] = &cc
		out = &cc
		return nil
	})
	return out, err
}

// Delete removes a coupon.
func (s *Store) Delete(code string) error {
	_, err := s.f.Update(func(m *map[string]*Coupon) error {
		if _, ok := (*m)[Normalize(code)]; !ok {
			return ErrUnknown
		}
		delete(*m, Normalize(code))
		return nil
	})
	return err
}

// Apply computes the discount of code for a cart. It does not count a use.
func (s *Store) Apply(code, email string, lines []Line) (Result, error) {
	c, err := s.Get(code)
	if err != nil {
		return Result{}, err
	}
	now := s.Now()
	if !c.Active || !c.StartsAt.IsZero() && now.Before(c.StartsAt) || !c.ExpiresAt.IsZero() && now.After(c.ExpiresAt) ||
		c.MaxUses > 0 && c.Uses >= c.MaxUses {
		return Result{}, ErrInactive
	}
	if c.OncePerEmail && email != "" {
		for _, e := range c.UsedBy {
			if strings.EqualFold(e, email) {
				return Result{}, ErrUsed
			}
		}
	}
	var subtotal, eligible int64
	for _, l := range lines {
		subtotal += l.TotalCents
		if len(c.Products) == 0 || contains(c.Products, l.Product) {
			eligible += l.TotalCents
		}
	}
	if subtotal < c.MinSubtotalCents {
		return Result{}, ErrMinimum
	}
	if eligible == 0 && c.Kind != FreeShipping {
		return Result{}, ErrNoItems
	}
	r := Result{Code: c.Code}
	switch c.Kind {
	case Percent:
		r.DiscountCents = (eligible*c.Value + 50) / 100
	case Fixed:
		r.DiscountCents = c.Value
	case FreeShipping:
		r.FreeShipping = true
	}
	if r.DiscountCents > eligible {
		r.DiscountCents = eligible
	}
	return r, nil
}

// Redeem counts one use of code by email (call it once the order is paid).
func (s *Store) Redeem(code, email string) error {
	_, err := s.f.Update(func(m *map[string]*Coupon) error {
		c, ok := (*m)[Normalize(code)]
		if !ok {
			return ErrUnknown
		}
		c.Uses++
		if email != "" {
			c.UsedBy = append(c.UsedBy, strings.ToLower(email))
		}
		return nil
	})
	return err
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
