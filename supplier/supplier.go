// Package supplier passes paid orders on to suppliers (dropshipping): a mapping says
// which supplier product/SKU each shop variant is, and a Supplier places the order
// and later reports its status and tracking numbers. Built in: AliExpress, the
// print-on-demand services Printful, Printify and Gelato (pod.go) and any JSON API
// (custom.go); implement Supplier for another one.
package supplier

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/CyrilGendarme/go-shop/aliexpress"
	"github.com/CyrilGendarme/go-shop/internal/jsonfile"
	"github.com/CyrilGendarme/go-shop/orders"
)

// Mapping links a shop SKU (canonical cart SKU "tee|Black|M", or a product key "tee"
// for all its variants) to a supplier product. It is kept on the server only (the
// admin panel edits it), so supplier links never appear in the public site.
type Mapping struct {
	SKU       string `json:"sku"`
	Supplier  string `json:"supplier"`             // connection id: "aliexpress", "printful", "custom-…"
	ProductID string `json:"product_id"`           // the supplier's product id (Gelato: productUid)
	PrintFile string `json:"print_file,omitempty"` // address of the print file (Gelato)
	SKUAttr   string `json:"sku_attr,omitempty"`   // variant: AliExpress sku_attr, Printful/Printify variant id
	Shipping  string `json:"shipping,omitempty"`   // logistics service name, e.g. "CAINIAO_STANDARD"
	Multiply  int64  `json:"multiply,omitempty"`   // supplier units per shop unit (packs), default 1
	CostCents int64  `json:"cost_cents,omitempty"` // purchase price, for the margin report
	Currency  string `json:"currency,omitempty"`
	Note      string `json:"note,omitempty"`
	Disabled  bool   `json:"disabled,omitempty"` // keep the mapping, but ship this one yourself
}

// Mappings keeps the mappings in one JSON file.
type Mappings struct {
	f *jsonfile.File[map[string]Mapping]
}

// OpenMappings returns the mapping store kept at path.
func OpenMappings(path string) *Mappings { return &Mappings{f: jsonfile.New[map[string]Mapping](path)} }

// List returns every mapping sorted by SKU.
func (m *Mappings) List() ([]Mapping, error) {
	all, err := m.f.Read()
	out := make([]Mapping, 0, len(all))
	for _, x := range all {
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SKU < out[j].SKU })
	return out, err
}

// Find returns the mapping of a canonical cart SKU (variant first, then product).
func (m *Mappings) Find(sku string) (Mapping, bool) {
	all, _ := m.f.Read()
	if x, ok := all[sku]; ok && !x.Disabled {
		return x, true
	}
	if x, ok := all[strings.SplitN(sku, "|", 2)[0]]; ok && !x.Disabled {
		return x, true
	}
	return Mapping{}, false
}

// Save creates or replaces a mapping.
func (m *Mappings) Save(x Mapping) error {
	x.SKU = strings.TrimSpace(x.SKU)
	if x.SKU == "" || x.Supplier == "" || x.ProductID == "" {
		return fmt.Errorf("sku, supplier and product_id are required")
	}
	_, err := m.f.Update(func(all *map[string]Mapping) error {
		if *all == nil {
			*all = map[string]Mapping{}
		}
		(*all)[x.SKU] = x
		return nil
	})
	return err
}

// Delete removes a mapping.
func (m *Mappings) Delete(sku string) error {
	_, err := m.f.Update(func(all *map[string]Mapping) error {
		delete(*all, sku)
		return nil
	})
	return err
}

// Item is an order line with its mapping.
type Item struct {
	Line      orders.Line
	Canonical string
	Mapping   Mapping
}

// Supplier places orders and reports on them.
type Supplier interface {
	Name() string
	// Place orders the items for o and returns the supplier order (Status "placed").
	Place(ctx context.Context, o *orders.Order, items []Item) (orders.SupplierOrder, error)
	// Refresh reads the status and tracking of a placed supplier order.
	Refresh(ctx context.Context, so orders.SupplierOrder) (orders.SupplierOrder, error)
}

// Status values of orders.SupplierOrder set by this package.
const (
	Placed    = "placed"
	Failed    = "failed"
	Shipped   = "shipped"
	Delivered = "delivered"
	Canceled  = "canceled"
)

// Open reports whether a supplier order still needs following up.
func Open(so orders.SupplierOrder) bool {
	return so.Status != Failed && so.Status != Delivered && so.Status != Canceled
}

// AliExpress is the AliExpress dropshipping supplier.
type AliExpress struct {
	Client *aliexpress.Client
	// PayCurrency / TryToPay: pay the AliExpress order right away with the saved
	// payment method (ALIEXPRESS_AUTO_PAY=1). Otherwise pay it in the AliExpress app.
	PayCurrency string
	TryToPay    bool
	// Memo is written on every AliExpress order (e.g. "No invoice or price in the parcel please").
	Memo string
	// ShipTo is the country used to look up products and prices (default BE).
	ShipTo string
}

// NewAliExpress wraps a client.
func NewAliExpress(c *aliexpress.Client) *AliExpress { return &AliExpress{Client: c} }

// Name implements Supplier.
func (a *AliExpress) Name() string { return "aliexpress" }

// Place implements Supplier.
func (a *AliExpress) Place(ctx context.Context, o *orders.Order, items []Item) (orders.SupplierOrder, error) {
	sh := o.Shipping
	code, number := aliexpress.SplitPhone(sh.Phone, sh.Country)
	province := sh.Region
	if province == "" {
		province = sh.City
	}
	req := aliexpress.PlaceOrder{OutOrderID: o.Reference, PayCurrency: a.PayCurrency, TryToPay: a.TryToPay,
		Address: aliexpress.Address{FullName: sh.Name(), ContactPerson: sh.Name(), Address: sh.Line1, Address2: strings.TrimSpace(sh.Company + " " + sh.Line2),
			City: sh.City, Province: province, Zip: sh.PostalCode, Country: sh.Country, MobileNo: number, PhoneCountry: code, Locale: localeOf(o.Lang)}}
	so := orders.SupplierOrder{Supplier: a.Name(), Created: time.Now().UTC(), Updated: time.Now().UTC()}
	for _, it := range items {
		n := it.Line.Quantity
		if it.Mapping.Multiply > 1 {
			n *= it.Mapping.Multiply
		}
		req.Items = append(req.Items, aliexpress.Item{ProductID: it.Mapping.ProductID, ProductCount: n, SKUAttr: it.Mapping.SKUAttr,
			LogisticsServiceName: it.Mapping.Shipping, OrderMemo: a.Memo})
		so.SKUs = append(so.SKUs, it.Line.SKU)
		so.CostCents += it.Mapping.CostCents * it.Line.Quantity
		so.Currency = it.Mapping.Currency
	}
	if number == "" {
		so.Status, so.Error = Failed, "a phone number is required by AliExpress: add it to the order address and retry"
		return so, fmt.Errorf("%s", so.Error)
	}
	ids, err := a.Client.PlaceOrder(ctx, req)
	if err != nil {
		so.Status, so.Error = Failed, err.Error()
		return so, err
	}
	so.OrderIDs, so.Status = ids, Placed
	return so, nil
}

// Refresh implements Supplier.
func (a *AliExpress) Refresh(ctx context.Context, so orders.SupplierOrder) (orders.SupplierOrder, error) {
	shipped, finished, canceled := 0, 0, 0
	for _, id := range so.OrderIDs {
		info, err := a.Client.GetOrder(ctx, id)
		if err != nil {
			return so, err
		}
		for _, t := range info.Tracking {
			addParcel(&so, orders.Parcel{Carrier: t.Service, Number: t.Number})
		}
		if info.Shipped() && !info.Canceled() {
			// The carrier's scans; not worth failing the refresh for.
			if parcels, err := a.Client.GetTracking(ctx, id, "en_US"); err == nil {
				for _, p := range parcels {
					ev := make([]orders.TrackEvent, 0, len(p.Events))
					for _, e := range p.Events {
						ev = append(ev, orders.TrackEvent{Time: e.Time, Text: e.Text})
					}
					addParcel(&so, orders.Parcel{Carrier: p.Carrier, Number: p.Number, Events: ev})
				}
			}
		}
		switch {
		case info.Canceled():
			canceled++
		case info.Finished():
			finished++
		case info.Shipped():
			shipped++
		}
	}
	n := len(so.OrderIDs)
	switch {
	case n == 0:
	case canceled == n:
		so.Status = Canceled
	case finished == n:
		so.Status = Delivered
	case shipped+finished == n:
		so.Status = Shipped
	}
	so.Updated = time.Now().UTC()
	return so, nil
}

// Test implements Tester.
func (a *AliExpress) Test(ctx context.Context) (string, error) {
	t, err := a.Client.Token(ctx)
	if err != nil {
		return "", err
	}
	if t.Account != "" {
		return "Connected to the AliExpress account " + t.Account, nil
	}
	return "Connected to AliExpress", nil
}

// Products implements Cataloger (AliExpress product search).
func (a *AliExpress) Products(ctx context.Context, q string, page int) ([]Product, bool, error) {
	if strings.TrimSpace(q) == "" {
		return nil, false, nil // AliExpress has no list without a search
	}
	const size = 20
	found, total, err := a.Client.Search(ctx, q, a.country(), a.currency(), "en_US", page, size)
	if err != nil {
		return nil, false, err
	}
	var out []Product
	for _, x := range found {
		out = append(out, Product{ID: x.ID, Title: x.Title, Image: x.Image})
	}
	return out, page*size < total, nil
}

// Product implements Cataloger.
func (a *AliExpress) Product(ctx context.Context, id string) (Product, error) {
	x, err := a.Client.GetProduct(ctx, id, a.country(), a.currency(), "en")
	if err != nil {
		return Product{}, err
	}
	out := Product{ID: x.ID, Title: x.Title, Image: x.Image}
	for _, s := range x.SKUs {
		var names []string
		for k, v := range s.Properties {
			names = append(names, k+": "+v)
		}
		sort.Strings(names)
		title := strings.Join(names, ", ")
		if title == "" {
			title = x.Title
		}
		out.Variants = append(out.Variants, Variant{ID: s.Attr, Title: title, SKU: s.ID, Image: s.Image, CostCents: s.PriceCents, Currency: s.Currency,
			Stock: fmt.Sprint(s.Stock), Disabled: s.Stock <= 0})
	}
	return out, nil
}

func (a *AliExpress) country() string  { return firstOf(a.ShipTo, "BE") }
func (a *AliExpress) currency() string { return firstOf(a.PayCurrency, "USD") }

func localeOf(lang string) string {
	switch lang {
	case "fr":
		return "fr_FR"
	case "de":
		return "de_DE"
	case "nl":
		return "nl_NL"
	case "es", "ca":
		return "es_ES"
	case "it":
		return "it_IT"
	case "pt":
		return "pt_PT"
	case "pl":
		return "pl_PL"
	}
	return "en_US"
}
