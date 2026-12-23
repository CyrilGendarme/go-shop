package shop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/CyrilGendarme/go-shop/editor"
	"github.com/CyrilGendarme/go-shop/internal/jsonfile"
	"github.com/CyrilGendarme/go-shop/shipping"
)

// The delivery price lists can take their prices from a shipping platform (a connection
// of the group "shipping"). The platform only proposes prices: they are written in
// shop.yaml like the others, so the checkout never waits for it.

// deliverySync says how a price list follows the platform.
type deliverySync struct {
	Grams      int       `json:"grams"`             // weight of the parcel
	Carrier    string    `json:"carrier,omitempty"` // carrier code, "" = the cheapest
	VAT        float64   `json:"vat"`               // percent added to the platform's price
	ExtraCents int64     `json:"extra_cents"`       // packaging, handling
	RoundCents int64     `json:"round_cents"`       // rounded up to a multiple, 0 = to the cent
	Auto       bool      `json:"auto"`              // every day
	Checked    time.Time `json:"checked,omitempty"` // set by the server
	Error      string    `json:"error,omitempty"`   // set by the server
}

func (d deliverySync) check() error {
	switch {
	case d.Grams < 1 || d.Grams > 100_000:
		return errors.New("give the weight of the parcel, up to 100 kg")
	case math.IsNaN(d.VAT) || d.VAT < 0 || d.VAT > 100:
		return errors.New("VAT: give a percentage")
	case d.ExtraCents < 0 || d.ExtraCents > 100_000 || d.RoundCents < 0 || d.RoundCents > 1000:
		return errors.New("the extra amount is not valid")
	}
	return nil
}

// price is what the customer pays for a platform price.
func (d deliverySync) price(cents int64) float64 {
	v := int64(math.Round(float64(cents)*(1+d.VAT/100))) + d.ExtraCents
	if r := d.RoundCents; r > 0 {
		v = (v + r - 1) / r * r
	}
	return float64(v) / 100
}

type deliverySyncs struct {
	file *jsonfile.File[map[string]deliverySync]
	run  sync.Mutex
}

func (s *Shop) setupDeliverySync() {
	s.deliverySyncs.file = jsonfile.New[map[string]deliverySync](filepath.Join(s.dataDir, "delivery-sync.json"))
}

func (s *Shop) setDeliverySync(id string, d *deliverySync) error {
	_, err := s.deliverySyncs.file.Update(func(m *map[string]deliverySync) error {
		if *m == nil {
			*m = map[string]deliverySync{}
		}
		if delete(*m, id); d != nil {
			(*m)[id] = *d
		}
		return nil
	})
	return err
}

// ratesFrom is the active shipping platform, or nil.
func (s *Shop) ratesFrom() (*shipping.Sendcloud, string) {
	list, _ := s.conns.store.List()
	for _, c := range list {
		if x := c.Rates(); x != nil && c.Enabled {
			return x, c.Name
		}
	}
	return nil, ""
}

// ratesAnswer is what the platform proposes for a price list.
type ratesAnswer struct {
	Prices   map[string]float64       `json:"prices"` // what the customer would pay
	Rates    map[string]shipping.Rate `json:"rates"`  // the platform's price behind it
	Missing  []string                 `json:"missing"`
	Carriers [][2]string              `json:"carriers"` // code, name
}

func (s *Shop) deliveryRates(ctx context.Context, d deliverySync, countries []string) (*ratesAnswer, error) {
	if err := d.check(); err != nil {
		return nil, err
	}
	p, _ := s.ratesFrom()
	if p == nil {
		return nil, errors.New("no shipping platform is connected: set it up on the Suppliers page")
	}
	all, err := p.Rates(ctx, countries, d.Grams, s.Catalog.Currency())
	if err != nil {
		return nil, err
	}
	out := &ratesAnswer{Prices: map[string]float64{}, Rates: map[string]shipping.Rate{}, Missing: []string{}, Carriers: [][2]string{}}
	names, codes := map[string]string{}, map[string]bool{}
	for _, cc := range countries {
		found := false
		for _, r := range all[cc] { // cheapest first
			names[r.Carrier], codes[r.Carrier] = r.CarrierName, true
			if !found && (d.Carrier == "" || d.Carrier == r.Carrier) {
				found = true
				out.Rates[cc], out.Prices[cc] = r, d.price(r.Cents)
			}
		}
		if !found {
			out.Missing = append(out.Missing, cc)
		}
	}
	for _, k := range sortedKeys(codes) {
		out.Carriers = append(out.Carriers, [2]string{k, names[k]})
	}
	return out, nil
}

// SyncDelivery updates the price lists that follow the platform and were not checked for
// a day. Only the countries that have a price of their own change; 0 (free) stays free
// and a country without an offer keeps its price. A list where a price would move by more
// than half is left alone and reported: it is more likely a mistake than a new tariff.
func (s *Shop) SyncDelivery(ctx context.Context) (int, error) {
	s.deliverySyncs.run.Lock()
	defer s.deliverySyncs.run.Unlock()
	syncs, err := s.deliverySyncs.file.Read()
	if err != nil {
		return 0, err
	}
	due := []string{}
	for id, d := range syncs {
		if d.Auto && time.Since(d.Checked) > 23*time.Hour {
			due = append(due, id)
		}
	}
	if p, _ := s.ratesFrom(); len(due) == 0 || p == nil || s.Editor == nil || s.repo != nil && !s.repo.Ready() {
		return 0, nil
	}
	sort.Strings(due)
	changed := 0
	var errs []error
	for _, id := range due {
		moved, err := s.syncProfile(ctx, id, syncs[id])
		if errors.Is(err, editor.ErrNotFound) { // the list was deleted in the files
			errs = append(errs, s.setDeliverySync(id, nil))
			continue
		}
		if moved {
			changed++
		}
		msg := ""
		if err != nil {
			msg = err.Error()
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
			if msg != syncs[id].Error { // once, not every day
				s.adminMail("Delivery prices not updated: "+id, "The delivery price list "+id+" could not follow the shipping platform.\n\n"+msg+"\n\nThe prices of the shop did not change. Open Delivery in the admin panel to check them.")
			}
		}
		_, werr := s.deliverySyncs.file.Update(func(m *map[string]deliverySync) error {
			if d, ok := (*m)[id]; ok { // not one removed meanwhile
				d.Checked, d.Error = time.Now().UTC(), msg
				(*m)[id] = d
			}
			return nil
		})
		errs = append(errs, werr)
	}
	return changed, errors.Join(errs...)
}

func (s *Shop) profile(id string) (*editor.DeliveryProfile, []string, error) {
	d, err := s.Editor.Delivery()
	if err != nil {
		return nil, nil, err
	}
	for i := range d.Profiles {
		if d.Profiles[i].ID == id {
			return &d.Profiles[i], d.Countries, nil
		}
	}
	return nil, nil, editor.ErrNotFound
}

func (s *Shop) syncProfile(ctx context.Context, id string, d deliverySync) (bool, error) {
	p, zone, err := s.profile(id)
	if err != nil {
		return false, err
	}
	var countries []string
	for _, cc := range zone {
		if p.Prices[cc] > 0 {
			countries = append(countries, cc)
		}
	}
	if len(countries) == 0 {
		return false, nil
	}
	r, err := s.deliveryRates(ctx, d, countries)
	if err != nil {
		return false, err
	}
	// Read again: the owner may have saved the list while the platform answered.
	if p, _, err = s.profile(id); err != nil {
		return false, err
	}
	var far []string
	moved := false
	for _, cc := range countries {
		v, ok := r.Prices[cc]
		old := p.Prices[cc]
		if !ok || old <= 0 || v == old {
			continue
		}
		if v > old*1.5 || v < old/2 {
			far = append(far, fmt.Sprintf("%s %.2f → %.2f", cc, old, v))
		}
		p.Prices[cc], moved = v, true
	}
	if len(far) > 0 {
		return false, fmt.Errorf("prices changed by more than half (%s): check them and save the list yourself", strings.Join(far, ", "))
	}
	if !moved {
		return false, nil
	}
	if _, err := s.Editor.SaveProfile(id, *p); err != nil {
		return false, err
	}
	s.builder.Changed("update delivery prices of " + id + " (shipping platform)")
	return true, nil
}

// deliveryView is the Delivery page of the admin panel.
func (s *Shop) deliveryView() (any, error) {
	d, err := s.Editor.Delivery()
	if err != nil {
		return nil, err
	}
	syncs, err := s.deliverySyncs.file.Read()
	if err != nil {
		return nil, err
	}
	if syncs == nil {
		syncs = map[string]deliverySync{}
	}
	_, name := s.ratesFrom()
	return struct {
		*editor.Delivery
		Platform string                  `json:"platform"` // connected shipping platform
		Syncs    map[string]deliverySync `json:"syncs"`    // by price list
	}{d, name, syncs}, nil
}

// saveDeliveryProfile: {old_id, profile, sync}; sync null = the prices are typed by hand.
func (s *Shop) saveDeliveryProfile(oldID string, p editor.DeliveryProfile, d *deliverySync) (string, error) {
	if d != nil {
		if err := d.check(); err != nil {
			return "", err
		}
		d.Checked, d.Error = time.Now().UTC(), ""
	}
	id, err := s.Editor.SaveProfile(oldID, p)
	if err != nil {
		return id, err
	}
	if oldID != "" && oldID != id {
		if err := s.setDeliverySync(oldID, nil); err != nil {
			return id, err
		}
	}
	return id, s.setDeliverySync(id, d)
}

// handleDeliveryRates: POST {grams, carrier, vat, extra_cents, round_cents} → prices to review.
func (s *Shop) handleDeliveryRates(w http.ResponseWriter, r *http.Request) {
	var in deliverySync
	if !readJSON(w, r, &in) {
		return
	}
	d, err := s.Editor.Delivery()
	if err != nil {
		fail(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	out, err := s.deliveryRates(ctx, in, d.Countries)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}
