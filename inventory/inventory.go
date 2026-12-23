// Package inventory counts stock. A SKU is tracked once it has a level: either set in
// the admin panel (or the API), or taken from the product's "stock" front matter the
// first time it is needed. Untracked SKUs are always available.
//
// Levels are kept per cart SKU ("tee|Black|M") or per product ("tee"); the variant
// level wins when both exist.
package inventory

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/CyrilGendarme/go-shop/internal/jsonfile"
)

// Level is the stock of one SKU.
type Level struct {
	Quantity int64     `json:"quantity"`
	LowAt    int64     `json:"low_at,omitempty"` // alert threshold (0 = shop default)
	Updated  time.Time `json:"updated"`
}

// Movement is one change of a level (kept for the admin history).
type Movement struct {
	Time   time.Time `json:"time"`
	SKU    string    `json:"sku"`
	Delta  int64     `json:"delta"`
	After  int64     `json:"after"`
	Reason string    `json:"reason,omitempty"`
}

type doc struct {
	Levels  map[string]Level `json:"levels"`
	History []Movement       `json:"history,omitempty"`
}

// Store keeps the levels in one JSON file.
type Store struct {
	f *jsonfile.File[doc]
	// Fallback returns the front-matter stock of a cart SKU and the key it is
	// defined for (the cart SKU for a variant, else the product key); ok false =
	// untracked.
	Fallback func(sku string) (key string, quantity int64, ok bool)
	// DefaultLowAt is the alert threshold when a level has none (default 2).
	DefaultLowAt int64
}

// Open returns the store kept at path.
func Open(path string) *Store { return &Store{f: jsonfile.New[doc](path), DefaultLowAt: 2} }

// ProductKey is the product part of a cart SKU.
func ProductKey(sku string) string { return strings.SplitN(sku, "|", 2)[0] }

func (s *Store) key(d *doc, sku string) (string, bool) {
	if _, ok := d.Levels[sku]; ok {
		return sku, true
	}
	if k := ProductKey(sku); k != sku {
		if _, ok := d.Levels[k]; ok {
			return k, true
		}
	}
	return "", false
}

// Available returns the quantity on hand of sku and whether it is tracked.
func (s *Store) Available(sku string) (int64, bool) {
	d, _ := s.f.Read()
	if k, ok := s.key(&d, sku); ok {
		return d.Levels[k].Quantity, true
	}
	if s.Fallback != nil {
		if _, q, ok := s.Fallback(sku); ok {
			return q, true
		}
	}
	return 0, false
}

// KeyFor returns the key holding the level of sku (the SKU itself or its product),
// or "" when no level is stored yet.
func (s *Store) KeyFor(sku string) string {
	d, _ := s.f.Read()
	k, _ := s.key(&d, sku)
	return k
}

// Line is a quantity of a SKU.
type Line struct {
	SKU      string
	Quantity int64
}

// ErrShort is returned by Check / Take when a SKU lacks stock.
type ErrShort struct {
	SKU       string
	Available int64
}

func (e *ErrShort) Error() string {
	return fmt.Sprintf("only %d left of %s", e.Available, e.SKU)
}

// Check reports the first line that cannot be served.
func (s *Store) Check(lines []Line) error {
	need := map[string]int64{}
	d, _ := s.f.Read()
	for _, l := range lines {
		k, ok := s.key(&d, l.SKU)
		if !ok {
			k = l.SKU
		}
		need[k] += l.Quantity
		if q, tracked := s.Available(l.SKU); tracked && need[k] > q {
			if q < 0 {
				q = 0
			}
			return &ErrShort{SKU: l.SKU, Available: q}
		}
	}
	return nil
}

// Adjust adds delta to every line (negative = take), creating tracked levels from the
// front-matter fallback. Untracked SKUs are left alone. It never refuses: overselling
// (two customers paying the last item at once) shows as a negative level in the admin.
// It returns the SKUs that reached their alert threshold.
func (s *Store) Adjust(lines []Line, sign int64, reason string) ([]string, error) {
	var low []string
	_, err := s.f.Update(func(d *doc) error {
		if d.Levels == nil {
			d.Levels = map[string]Level{}
		}
		now := time.Now().UTC()
		for _, l := range lines {
			k, ok := s.key(d, l.SKU)
			if !ok {
				if s.Fallback == nil {
					continue
				}
				fk, q, ok := s.Fallback(l.SKU)
				if !ok {
					continue
				}
				k = fk
				d.Levels[k] = Level{Quantity: q, Updated: now}
			}
			lv := d.Levels[k]
			lv.Quantity += sign * l.Quantity
			lv.Updated = now
			d.Levels[k] = lv
			d.History = append(d.History, Movement{Time: now, SKU: k, Delta: sign * l.Quantity, After: lv.Quantity, Reason: reason})
			at := lv.LowAt
			if at == 0 {
				at = s.DefaultLowAt
			}
			if sign < 0 && lv.Quantity <= at {
				low = append(low, k)
			}
		}
		if n := len(d.History); n > 2000 {
			d.History = d.History[n-2000:]
		}
		return nil
	})
	return low, err
}

// Set sets the level of sku (product key or cart SKU). quantity < 0 removes tracking.
func (s *Store) Set(sku string, quantity, lowAt int64, reason string) error {
	_, err := s.f.Update(func(d *doc) error {
		if d.Levels == nil {
			d.Levels = map[string]Level{}
		}
		now := time.Now().UTC()
		old := d.Levels[sku]
		if quantity < 0 {
			delete(d.Levels, sku)
			d.History = append(d.History, Movement{Time: now, SKU: sku, Delta: -old.Quantity, After: 0, Reason: "untracked " + reason})
			return nil
		}
		d.Levels[sku] = Level{Quantity: quantity, LowAt: lowAt, Updated: now}
		d.History = append(d.History, Movement{Time: now, SKU: sku, Delta: quantity - old.Quantity, After: quantity, Reason: reason})
		return nil
	})
	return err
}

// Entry is a level with its SKU, for listings.
type Entry struct {
	SKU string `json:"sku"`
	Level
	Low bool `json:"low"`
}

// List returns all tracked levels, sorted by SKU.
func (s *Store) List() ([]Entry, error) {
	d, err := s.f.Read()
	out := []Entry{}
	for k, l := range d.Levels {
		at := l.LowAt
		if at == 0 {
			at = s.DefaultLowAt
		}
		out = append(out, Entry{SKU: k, Level: l, Low: l.Quantity <= at})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SKU < out[j].SKU })
	return out, err
}

// History returns the latest movements (newest first), optionally for one SKU.
func (s *Store) History(sku string, limit int) ([]Movement, error) {
	d, err := s.f.Read()
	out := []Movement{}
	for i := len(d.History) - 1; i >= 0 && (limit == 0 || len(out) < limit); i-- {
		if sku == "" || d.History[i].SKU == sku {
			out = append(out, d.History[i])
		}
	}
	return out, err
}
