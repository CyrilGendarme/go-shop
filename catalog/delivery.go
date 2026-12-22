package catalog

import (
	"errors"
	"strings"
)

// Profile is a delivery profile of shop.yaml (shipping.profiles): what it costs to
// send the products linked to it (front matter "deliveryProfile") to each country.
type Profile struct {
	ID            string           `json:"id"`
	Title         string           `json:"title"`
	Prices        map[string]int64 `json:"prices"`                    // ISO country code → minor units, "*" = every other country
	FreeFromCents *int64           `json:"free_from_cents,omitempty"` // nil = as the delivery method, 0 = never free
	PerItemCents  *int64           `json:"per_item_cents,omitempty"`  // nil = as the delivery method
}

// AnyCountry is the Prices key for the countries without a price of their own.
const AnyCountry = "*"

// Price returns the delivery price for a country; false when the profile does not
// deliver there. Without a country it is the highest price of the profile.
func (p Profile) Price(country string) (int64, bool) {
	if country == "" {
		max, ok := int64(0), false
		for _, v := range p.Prices {
			if !ok || v > max {
				max, ok = v, true
			}
		}
		return max, ok
	}
	if v, ok := p.Prices[strings.ToUpper(country)]; ok {
		return v, true
	}
	v, ok := p.Prices[AnyCountry]
	return v, ok
}

// PricedMethod is a delivery method with its cost for a cart.
type PricedMethod struct {
	Method
	CostCents int64
}

// ErrUndeliverable: a product of the cart is not delivered to the country.
var ErrUndeliverable = errors.New("not delivered to this country")

// Delivery prices the delivery methods available for a cart in a country.
//
// The products without a profile cost what the method costs. A profile replaces the
// price of the cheapest home delivery method; a dearer method (express) keeps its
// difference. A cart is one parcel: the highest price is paid once, then the per-item
// amounts of the other units. Pickup methods (no address) ignore the profiles.
//
// blocked holds the names of the products that are not delivered to the country; only
// pickup methods are returned then.
func (c *Catalog) Delivery(lang, country string, items []Item) (methods []PricedMethod, blocked []string) {
	profiles := map[string]Profile{}
	for _, p := range c.File(lang).Shipping.Profiles {
		profiles[p.ID] = p
	}
	var subtotal, units, extra int64
	var order []string // profile ids in the cart, "" = none
	count := map[string]int64{}
	seen := map[string]bool{}
	for _, it := range items {
		subtotal += it.UnitCents * it.Quantity
		units += it.Quantity
		extra += it.Product.Shipping * it.Quantity
		id := it.Product.DeliveryProfile
		p, ok := profiles[id]
		if !ok {
			id = ""
		} else if _, ok := p.Price(country); !ok && !seen[it.Key] {
			seen[it.Key] = true
			blocked = append(blocked, it.Name)
		}
		if count[id] == 0 {
			order = append(order, id)
		}
		count[id] += it.Quantity
	}
	all := c.Methods(lang, country)
	base := int64(-1) // the cheapest home delivery
	for _, m := range all {
		if m.RequiresAddress && (base < 0 || m.PriceCents < base) {
			base = m.PriceCents
		}
	}
	for _, m := range all {
		if !m.RequiresAddress {
			methods = append(methods, PricedMethod{m, m.ShippingCost(subtotal, units) + extra})
			continue
		}
		if len(blocked) > 0 {
			continue
		}
		var top, topItem, more int64
		for i, id := range order {
			price, perItem, free := m.PriceCents, m.PerItemCents, m.FreeFromCents
			if p, ok := profiles[id]; ok && id != "" {
				v, _ := p.Price(country)
				price = v + m.PriceCents - base
				if p.PerItemCents != nil {
					perItem = *p.PerItemCents
				}
				if p.FreeFromCents != nil {
					free = *p.FreeFromCents
				}
			}
			if free > 0 && subtotal >= free {
				price, perItem = 0, 0
			}
			more += perItem * count[id]
			if i == 0 || price > top || price == top && perItem > topItem {
				top, topItem = price, perItem
			}
		}
		methods = append(methods, PricedMethod{m, top + more - topItem + extra})
	}
	return methods, blocked
}
