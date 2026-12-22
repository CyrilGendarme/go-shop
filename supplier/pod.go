package supplier

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CyrilGendarme/go-shop/internal/httpx"
	"github.com/CyrilGendarme/go-shop/orders"
)

// Print-on-demand suppliers: Printful, Printify and Gelato. By default they create a
// draft (or unsent) order that the shop owner confirms, and pays, at the service;
// AutoSubmit sends it to production right away.

// Product is a product offered by a supplier, for linking shop products to it.
type Product struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Image    string    `json:"image,omitempty"`
	Variants []Variant `json:"variants,omitempty"`
}

// Variant is a purchasable variant; ID goes in Mapping.SKUAttr.
type Variant struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	SKU       string `json:"sku,omitempty"`
	Image     string `json:"image,omitempty"`
	CostCents int64  `json:"cost_cents,omitempty"`
	Currency  string `json:"currency,omitempty"`
	Stock     string `json:"stock,omitempty"` // quantity or state, as given by the supplier
	Disabled  bool   `json:"disabled,omitempty"`
}

// Tester checks the credentials and says what they give access to.
type Tester interface {
	Test(ctx context.Context) (string, error)
}

// Cataloger lists the supplier's products.
type Cataloger interface {
	// Products lists products (page starts at 1); more = there is another page.
	Products(ctx context.Context, query string, page int) (list []Product, more bool, err error)
	// Product returns one product with its variants.
	Product(ctx context.Context, id string) (Product, error)
}

// errNoOrder: no order with this reference at the supplier.
var errNoOrder = errors.New("no such order")

// orderKey is the reference given to the supplier: the shop reference and a digest of
// the lines, since one shop order can be sent in several parts. The same lines always
// give the same key, so an order sent twice (timeout, retry) is found, not repeated.
func orderKey(ref string, items []Item, attempt int) string {
	var l []string
	for _, it := range items {
		l = append(l, fmt.Sprintf("%s*%d", it.Line.SKU, it.Line.Quantity))
	}
	sort.Strings(l)
	h := sha256.Sum256([]byte(strings.Join(l, "\n")))
	k := ref + "-" + hex.EncodeToString(h[:2])
	if attempt > 1 {
		k += "-" + strconv.Itoa(attempt)
	}
	return k
}

// placeOnce looks for a live order with the key before creating one. find returns
// errNoOrder, or the id and whether that order is dead (canceled or refused): then the
// next key is used.
func placeOnce(ref string, items []Item, find func(key string) (id string, dead bool, err error), create func(key string) (string, error)) (string, error) {
	for attempt := 1; attempt <= 9; attempt++ {
		key := orderKey(ref, items, attempt)
		id, dead, err := find(key)
		switch {
		case errors.Is(err, errNoOrder):
			return create(key)
		case err != nil:
			return "", err
		case !dead:
			return id, nil
		}
	}
	return "", errors.New("this order was refused or canceled 9 times: place it by hand")
}

func newSupplierOrder(name string, items []Item) orders.SupplierOrder {
	now := time.Now().UTC()
	so := orders.SupplierOrder{Supplier: name, Created: now, Updated: now}
	for _, it := range items {
		so.SKUs = append(so.SKUs, it.Line.SKU)
		so.CostCents += it.Mapping.CostCents * it.Line.Quantity
		so.Currency = it.Mapping.Currency
	}
	return so
}

func failed(so orders.SupplierOrder, err error) (orders.SupplierOrder, error) {
	so.Status, so.Error = Failed, err.Error()
	return so, err
}

func units(it Item) int64 {
	if it.Mapping.Multiply > 1 {
		return it.Line.Quantity * it.Mapping.Multiply
	}
	return it.Line.Quantity
}

// addParcel records a parcel once and keeps the single-parcel fields filled.
func addParcel(so *orders.SupplierOrder, p orders.Parcel) {
	p.Number = strings.TrimSpace(p.Number)
	if p.Number == "" || p.Number == "0" {
		return
	}
	for i, x := range so.Parcels {
		if x.Number == p.Number {
			so.Parcels = append([]orders.Parcel(nil), so.Parcels...) // the caller compares with the old ones
			if p.URL != "" {
				so.Parcels[i].URL = p.URL
			}
			if len(p.Events) > 0 {
				so.Parcels[i].Events = p.Events
			}
			return
		}
	}
	so.Parcels = append(append([]orders.Parcel(nil), so.Parcels...), p)
	var all []string
	for _, x := range so.Parcels {
		all = append(all, x.Number)
	}
	so.TrackingNumber, so.Carrier = strings.Join(all, ", "), p.Carrier
}

func intID(what, v string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s %q is not a number: link the product again", what, v)
	}
	return n, nil
}

func contains(p Product, q string) bool {
	return q == "" || strings.Contains(strings.ToLower(p.Title+" "+p.ID), strings.ToLower(strings.TrimSpace(q)))
}

// ---- Printful ----

// Printful uses the Printful API v1 (developers.printful.com). Mapping: ProductID is
// the store product, SKUAttr the sync variant id.
type Printful struct {
	Token      string
	StoreID    string // needed with an account-level token
	AutoSubmit bool   // confirm the order: Printful charges the account and prints
	BaseURL    string
	HTTP       *http.Client
}

// Name implements Supplier.
func (p *Printful) Name() string { return "printful" }

func (p *Printful) call(ctx context.Context, method, path string, in, out any) error {
	h := map[string]string{"Authorization": "Bearer " + p.Token}
	if p.StoreID != "" {
		h["X-PF-Store-Id"] = p.StoreID
	}
	return httpx.JSON(ctx, client(p.HTTP), "Printful", method, base(p.BaseURL, "https://api.printful.com")+path, h, in, out)
}

func client(c *http.Client) *http.Client {
	if c == nil {
		return httpx.Client()
	}
	return c
}

func base(v, def string) string {
	if v == "" {
		return def
	}
	return strings.TrimRight(v, "/")
}

// Test implements Tester.
func (p *Printful) Test(ctx context.Context) (string, error) {
	var r struct {
		Paging struct {
			Total int `json:"total"`
		} `json:"paging"`
	}
	if err := p.call(ctx, "GET", "/store/products?limit=1", nil, &r); err != nil {
		return "", err
	}
	return fmt.Sprintf("Connected: %d products in the Printful store", r.Paging.Total), nil
}

// Products implements Cataloger.
func (p *Printful) Products(ctx context.Context, q string, page int) ([]Product, bool, error) {
	const size = 100
	var r struct {
		Paging struct {
			Total int `json:"total"`
		} `json:"paging"`
		Result []struct {
			ID    json.Number `json:"id"`
			Name  string      `json:"name"`
			Thumb string      `json:"thumbnail_url"`
		} `json:"result"`
	}
	if err := p.call(ctx, "GET", fmt.Sprintf("/store/products?limit=%d&offset=%d", size, (page-1)*size), nil, &r); err != nil {
		return nil, false, err
	}
	var out []Product
	for _, x := range r.Result {
		if pr := (Product{ID: x.ID.String(), Title: x.Name, Image: x.Thumb}); contains(pr, q) {
			out = append(out, pr)
		}
	}
	return out, page*size < r.Paging.Total, nil
}

// Product implements Cataloger.
func (p *Printful) Product(ctx context.Context, id string) (Product, error) {
	var r struct {
		Result struct {
			Product struct {
				Name  string `json:"name"`
				Thumb string `json:"thumbnail_url"`
			} `json:"sync_product"`
			Variants []struct {
				ID      json.Number `json:"id"`
				Name    string      `json:"name"`
				SKU     any         `json:"sku"`
				Synced  bool        `json:"synced"`
				Avail   any         `json:"availability_status"`
				Product struct {
					Image string `json:"image"`
				} `json:"product"`
			} `json:"sync_variants"`
		} `json:"result"`
	}
	if err := p.call(ctx, "GET", "/store/products/"+url.PathEscape(id), nil, &r); err != nil {
		return Product{}, err
	}
	out := Product{ID: id, Title: r.Result.Product.Name, Image: r.Result.Product.Thumb}
	for _, v := range r.Result.Variants {
		av := httpx.Text(v.Avail)
		out.Variants = append(out.Variants, Variant{ID: v.ID.String(), Title: v.Name, SKU: httpx.Text(v.SKU), Image: v.Product.Image, Stock: av,
			Disabled: !v.Synced || av == "discontinued"})
	}
	return out, nil
}

type printfulOrder struct {
	Result struct {
		ID     json.Number `json:"id"`
		Status string      `json:"status"`
		Costs  struct {
			Currency string `json:"currency"`
			Total    any    `json:"total"`
		} `json:"costs"`
		Shipments []struct {
			Carrier string `json:"carrier"`
			Service string `json:"service"`
			Number  any    `json:"tracking_number"`
			URL     string `json:"tracking_url"`
		} `json:"shipments"`
	} `json:"result"`
}

// Place implements Supplier.
func (p *Printful) Place(ctx context.Context, o *orders.Order, items []Item) (orders.SupplierOrder, error) {
	so := newSupplierOrder(p.Name(), items)
	sh := o.Shipping
	to := map[string]any{"name": sh.Name(), "company": sh.Company, "address1": sh.Line1, "address2": sh.Line2, "city": sh.City,
		"country_code": sh.Country, "zip": sh.PostalCode, "phone": sh.Phone, "email": o.Email}
	if n := len(sh.Region); n > 0 && n <= 3 {
		to["state_code"] = sh.Region
	} else if n > 3 {
		to["state_name"] = sh.Region
	}
	body := map[string]any{"recipient": to}
	var list []map[string]any
	for _, it := range items {
		l := map[string]any{"quantity": units(it)}
		if ext, ok := strings.CutPrefix(it.Mapping.SKUAttr, "@"); ok {
			l["external_variant_id"] = ext
		} else {
			id, err := intID("Printful variant", it.Mapping.SKUAttr)
			if err != nil {
				return failed(so, fmt.Errorf("%s: %w", it.Line.SKU, err))
			}
			l["sync_variant_id"] = id
		}
		if it.Mapping.Shipping != "" {
			body["shipping"] = it.Mapping.Shipping
		}
		list = append(list, l)
	}
	body["items"] = list
	path := "/orders"
	if p.AutoSubmit {
		path += "?confirm=true"
	}
	id, err := placeOnce(o.Reference, items, func(key string) (string, bool, error) {
		var r printfulOrder
		err := p.call(ctx, "GET", "/orders/@"+url.PathEscape(key), nil, &r)
		if httpx.Status(err) == http.StatusNotFound {
			return "", false, errNoOrder
		}
		return r.Result.ID.String(), r.Result.Status == "canceled" || r.Result.Status == "failed", err
	}, func(key string) (string, error) {
		body["external_id"] = key
		var r printfulOrder
		err := p.call(ctx, "POST", path, body, &r)
		if err == nil && r.Result.ID.String() == "" {
			err = errors.New("Printful: no order id in the answer")
		}
		return r.Result.ID.String(), err
	})
	if err != nil {
		return failed(so, err)
	}
	so.OrderIDs, so.Status = []string{id}, Placed
	return so, nil
}

// Refresh implements Supplier.
func (p *Printful) Refresh(ctx context.Context, so orders.SupplierOrder) (orders.SupplierOrder, error) {
	return refreshOne(so, func(so *orders.SupplierOrder, id string) error {
		var r printfulOrder
		if err := p.call(ctx, "GET", "/orders/"+url.PathEscape(id), nil, &r); err != nil {
			return err
		}
		if c := httpx.Cents(r.Result.Costs.Total); c > 0 {
			so.CostCents, so.Currency = c, r.Result.Costs.Currency
		}
		for _, s := range r.Result.Shipments {
			addParcel(so, orders.Parcel{Carrier: firstOf(s.Carrier, s.Service), Number: httpx.Text(s.Number), URL: s.URL})
		}
		so.Error = ""
		switch r.Result.Status {
		case "fulfilled", "archived":
			so.Status = Shipped
		case "canceled":
			so.Status = Canceled
		case "failed":
			so.Status, so.Error = Failed, "Printful refused the order: open it at Printful to see why"
		case "onhold":
			so.Error = "on hold at Printful"
		}
		return nil
	})
}

func refreshOne(so orders.SupplierOrder, read func(so *orders.SupplierOrder, id string) error) (orders.SupplierOrder, error) {
	if len(so.OrderIDs) == 0 {
		return so, nil
	}
	n := so
	if err := read(&n, so.OrderIDs[0]); err != nil {
		return so, err
	}
	n.Updated = time.Now().UTC()
	return n, nil
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// ---- Printify ----

// Printify uses the Printify API v1 (developers.printify.com). Mapping: ProductID is
// the product, SKUAttr the variant id, Shipping a shipping method number (default 1).
type Printify struct {
	Token      string
	ShopID     string
	AutoSubmit bool // send to production: Printify charges the account and prints
	BaseURL    string
	HTTP       *http.Client
}

// Name implements Supplier.
func (p *Printify) Name() string { return "printify" }

func (p *Printify) call(ctx context.Context, method, path string, in, out any) error {
	return httpx.JSON(ctx, client(p.HTTP), "Printify", method, base(p.BaseURL, "https://api.printify.com")+"/v1"+path,
		map[string]string{"Authorization": "Bearer " + p.Token}, in, out)
}

func (p *Printify) shop() string { return "/shops/" + url.PathEscape(p.ShopID) }

// Test implements Tester.
func (p *Printify) Test(ctx context.Context) (string, error) {
	var shops []struct {
		ID    json.Number `json:"id"`
		Title string      `json:"title"`
	}
	if err := p.call(ctx, "GET", "/shops.json", nil, &shops); err != nil {
		return "", err
	}
	var all []string
	for _, s := range shops {
		if s.ID.String() == p.ShopID {
			return "Connected to the Printify shop " + s.Title, nil
		}
		all = append(all, s.ID.String()+" ("+s.Title+")")
	}
	if len(all) == 0 {
		return "", errors.New("the token works, but this Printify account has no shop: add one there first")
	}
	return "", fmt.Errorf("the token works; now enter the shop id, one of: %s", strings.Join(all, ", "))
}

type printifyProduct struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Images []struct {
		Src      string        `json:"src"`
		Variants []json.Number `json:"variant_ids"`
	} `json:"images"`
	Variants []struct {
		ID        json.Number `json:"id"`
		Title     string      `json:"title"`
		SKU       string      `json:"sku"`
		Cost      int64       `json:"cost"`
		Enabled   bool        `json:"is_enabled"`
		Available *bool       `json:"is_available"`
	} `json:"variants"`
}

func (x printifyProduct) product(full bool) Product {
	out := Product{ID: x.ID, Title: x.Title}
	img := map[string]string{}
	for _, i := range x.Images {
		if out.Image == "" {
			out.Image = i.Src
		}
		for _, v := range i.Variants {
			if img[v.String()] == "" {
				img[v.String()] = i.Src
			}
		}
	}
	if !full {
		return out
	}
	for _, v := range x.Variants {
		if !v.Enabled {
			continue // not offered by the shop owner
		}
		va := Variant{ID: v.ID.String(), Title: v.Title, SKU: v.SKU, Image: img[v.ID.String()], CostCents: v.Cost, Currency: "USD"}
		if v.Available != nil && !*v.Available {
			va.Disabled, va.Stock = true, "out of stock"
		}
		out.Variants = append(out.Variants, va)
	}
	return out
}

// Products implements Cataloger.
func (p *Printify) Products(ctx context.Context, q string, page int) ([]Product, bool, error) {
	var r struct {
		Data []printifyProduct `json:"data"`
		Last int               `json:"last_page"`
	}
	if err := p.call(ctx, "GET", fmt.Sprintf("%s/products.json?limit=50&page=%d", p.shop(), page), nil, &r); err != nil {
		return nil, false, err
	}
	var out []Product
	for _, x := range r.Data {
		if pr := x.product(false); contains(pr, q) {
			out = append(out, pr)
		}
	}
	return out, page < r.Last, nil
}

// Product implements Cataloger.
func (p *Printify) Product(ctx context.Context, id string) (Product, error) {
	var r printifyProduct
	if err := p.call(ctx, "GET", p.shop()+"/products/"+url.PathEscape(id)+".json", nil, &r); err != nil {
		return Product{}, err
	}
	return r.product(true), nil
}

// Place implements Supplier.
func (p *Printify) Place(ctx context.Context, o *orders.Order, items []Item) (orders.SupplierOrder, error) {
	so := newSupplierOrder(p.Name(), items)
	sh := o.Shipping
	line2 := strings.Trim(strings.TrimSpace(sh.Company)+", "+strings.TrimSpace(sh.Line2), ", ")
	body := map[string]any{"label": o.Reference, "shipping_method": 1, "send_shipping_notification": false,
		"address_to": map[string]any{"first_name": sh.FirstName, "last_name": sh.LastName, "email": o.Email, "phone": sh.Phone, "country": sh.Country,
			"region": sh.Region, "address1": sh.Line1, "address2": line2, "city": sh.City, "zip": sh.PostalCode}}
	var list []map[string]any
	for _, it := range items {
		v, err := intID("Printify variant", it.Mapping.SKUAttr)
		if err != nil {
			return failed(so, fmt.Errorf("%s: %w", it.Line.SKU, err))
		}
		if it.Mapping.Shipping != "" {
			m, err := intID("Printify shipping method", it.Mapping.Shipping)
			if err != nil {
				return failed(so, fmt.Errorf("%s: %w", it.Line.SKU, err))
			}
			body["shipping_method"] = m
		}
		list = append(list, map[string]any{"product_id": it.Mapping.ProductID, "variant_id": v, "quantity": units(it)})
	}
	body["line_items"] = list
	id, err := placeOnce(o.Reference, items, func(key string) (string, bool, error) {
		var r struct {
			Data []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"data"`
		}
		if err := p.call(ctx, "GET", p.shop()+"/orders.json?external_id="+url.QueryEscape(key), nil, &r); err != nil {
			return "", false, err
		}
		if len(r.Data) == 0 {
			return "", false, errNoOrder
		}
		return r.Data[0].ID, r.Data[0].Status == "canceled", nil
	}, func(key string) (string, error) {
		body["external_id"] = key
		var r struct {
			ID string `json:"id"`
		}
		err := p.call(ctx, "POST", p.shop()+"/orders.json", body, &r)
		if err == nil && r.ID == "" {
			err = errors.New("Printify: no order id in the answer")
		}
		return r.ID, err
	})
	if err != nil {
		return failed(so, err)
	}
	so.OrderIDs, so.Status = []string{id}, Placed
	if p.AutoSubmit {
		if err := p.call(ctx, "POST", p.shop()+"/orders/"+url.PathEscape(id)+"/send_to_production.json", nil, nil); err != nil {
			// The order exists: keep it, and say what is left to do.
			so.Error = "created, but not sent to production (send it from Printify): " + err.Error()
		}
	}
	return so, nil
}

// Refresh implements Supplier.
func (p *Printify) Refresh(ctx context.Context, so orders.SupplierOrder) (orders.SupplierOrder, error) {
	return refreshOne(so, func(so *orders.SupplierOrder, id string) error {
		var r struct {
			Status    string `json:"status"`
			Price     int64  `json:"total_price"`
			Shipping  int64  `json:"total_shipping"`
			Tax       int64  `json:"total_tax"`
			SentAt    any    `json:"sent_to_production_at"`
			Shipments []struct {
				Carrier   string `json:"carrier"`
				Number    any    `json:"number"`
				URL       string `json:"url"`
				Delivered any    `json:"delivered_at"`
			} `json:"shipments"`
		}
		if err := p.call(ctx, "GET", p.shop()+"/orders/"+url.PathEscape(id)+".json", nil, &r); err != nil {
			return err
		}
		if r.Price > 0 {
			so.CostCents, so.Currency = r.Price+r.Shipping+r.Tax, "USD"
		}
		delivered := 0
		for _, s := range r.Shipments {
			addParcel(so, orders.Parcel{Carrier: s.Carrier, Number: httpx.Text(s.Number), URL: s.URL})
			if httpx.Text(s.Delivered) != "" {
				delivered++
			}
		}
		if httpx.Text(r.SentAt) != "" {
			so.Error = ""
		}
		switch r.Status {
		case "fulfilled":
			so.Status = Shipped
			if delivered > 0 && delivered == len(r.Shipments) {
				so.Status = Delivered
			}
		case "canceled":
			so.Status = Canceled
		case "has-issues", "unfulfillable", "payment-not-received", "source-check-failed":
			so.Error = "Printify: " + r.Status
		}
		return nil
	})
}

// ---- Gelato ----

// Gelato uses the Gelato order API v4. Mapping: ProductID is the Gelato productUid
// (it includes the size and colour) and PrintFile the address of the print file.
type Gelato struct {
	APIKey     string
	AutoSubmit bool // create real orders instead of drafts: Gelato charges the account
	Currency   string
	BaseURL    string
	HTTP       *http.Client
}

// Name implements Supplier.
func (g *Gelato) Name() string { return "gelato" }

func (g *Gelato) call(ctx context.Context, method, path string, in, out any) error {
	return httpx.JSON(ctx, client(g.HTTP), "Gelato", method, base(g.BaseURL, "https://order.gelatoapis.com")+"/v4"+path,
		map[string]string{"X-API-KEY": g.APIKey}, in, out)
}

type gelatoOrder struct {
	ID          string `json:"id"`
	Reference   string `json:"orderReferenceId"`
	Fulfillment string `json:"fulfillmentStatus"`
	Shipment    struct {
		Method   string `json:"shipmentMethodName"`
		Packages []struct {
			Code string `json:"trackingCode"`
			URL  string `json:"trackingUrl"`
		} `json:"packages"`
	} `json:"shipment"`
	Receipts []struct {
		Currency string `json:"currency"`
		Total    any    `json:"totalInclVat"`
	} `json:"receipts"`
}

func (g *Gelato) search(ctx context.Context, body map[string]any) ([]gelatoOrder, error) {
	var r struct {
		Orders []gelatoOrder `json:"orders"`
	}
	err := g.call(ctx, "POST", "/orders:search", body, &r)
	return r.Orders, err
}

// Test implements Tester.
func (g *Gelato) Test(ctx context.Context) (string, error) {
	if _, err := g.search(ctx, map[string]any{"limit": 1}); err != nil {
		return "", err
	}
	return "Connected to Gelato", nil
}

// Place implements Supplier.
func (g *Gelato) Place(ctx context.Context, o *orders.Order, items []Item) (orders.SupplierOrder, error) {
	so := newSupplierOrder(g.Name(), items)
	sh := o.Shipping
	kind := "draft"
	if g.AutoSubmit {
		kind = "order"
	}
	addr := map[string]any{"firstName": sh.FirstName, "lastName": sh.LastName, "addressLine1": sh.Line1, "city": sh.City, "postCode": sh.PostalCode,
		"country": sh.Country, "email": o.Email}
	for k, v := range map[string]string{"companyName": sh.Company, "addressLine2": sh.Line2, "state": sh.Region, "phone": sh.Phone} {
		if v != "" {
			addr[k] = v
		}
	}
	body := map[string]any{"orderType": kind, "customerReferenceId": o.Reference, "currency": firstOf(g.Currency, o.Currency), "shippingAddress": addr}
	var list []map[string]any
	for i, it := range items {
		if it.Mapping.PrintFile == "" {
			return failed(so, fmt.Errorf("%s has no print file: add its address to the supplier link", it.Line.SKU))
		}
		if it.Mapping.Shipping != "" {
			body["shipmentMethodUid"] = it.Mapping.Shipping
		}
		list = append(list, map[string]any{"itemReferenceId": fmt.Sprintf("%s-%d", o.Reference, i+1), "productUid": it.Mapping.ProductID, "quantity": units(it),
			"files": []map[string]string{{"type": "default", "url": it.Mapping.PrintFile}}})
	}
	body["items"] = list
	id, err := placeOnce(o.Reference, items, func(key string) (string, bool, error) {
		found, err := g.search(ctx, map[string]any{"orderReferenceId": key})
		if err != nil {
			return "", false, err
		}
		for _, x := range found {
			if x.Reference == key {
				return x.ID, x.Fulfillment == "canceled" || x.Fulfillment == "failed", nil
			}
		}
		return "", false, errNoOrder
	}, func(key string) (string, error) {
		body["orderReferenceId"] = key
		var r gelatoOrder
		err := g.call(ctx, "POST", "/orders", body, &r)
		if err == nil && r.ID == "" {
			err = errors.New("Gelato: no order id in the answer")
		}
		return r.ID, err
	})
	if err != nil {
		return failed(so, err)
	}
	so.OrderIDs, so.Status = []string{id}, Placed
	return so, nil
}

// Refresh implements Supplier.
func (g *Gelato) Refresh(ctx context.Context, so orders.SupplierOrder) (orders.SupplierOrder, error) {
	return refreshOne(so, func(so *orders.SupplierOrder, id string) error {
		var r gelatoOrder
		if err := g.call(ctx, "GET", "/orders/"+url.PathEscape(id), nil, &r); err != nil {
			return err
		}
		var total int64
		for _, x := range r.Receipts {
			total += httpx.Cents(x.Total)
		}
		if total > 0 {
			so.CostCents, so.Currency = total, r.Receipts[0].Currency
		}
		for _, k := range r.Shipment.Packages {
			addParcel(so, orders.Parcel{Carrier: r.Shipment.Method, Number: k.Code, URL: k.URL})
		}
		so.Error = ""
		switch r.Fulfillment {
		case "shipped", "in_transit":
			so.Status = Shipped
		case "delivered":
			so.Status = Delivered
		case "canceled":
			so.Status = Canceled
		case "failed":
			so.Status, so.Error = Failed, "Gelato refused the order: open it at Gelato to see why"
		case "on_hold", "pending_approval", "not_connected":
			so.Error = "Gelato: " + strings.ReplaceAll(r.Fulfillment, "_", " ")
		}
		return nil
	})
}
