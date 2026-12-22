package supplier

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/CyrilGendarme/go-shop/internal/httpx"
	"github.com/CyrilGendarme/go-shop/orders"
)

// Custom sends orders to any JSON API: the address, the sign-in, the body and where to
// read the answers are settings. See DefaultBody for the body template.
type Custom struct {
	ID    string // connection id, the supplier name in mappings
	Label string

	// Auth: "none", "bearer", "header" (AuthName: AuthValue), "query"
	// (?AuthName=AuthValue) or "basic" (AuthValue "user:password").
	Auth, AuthName, AuthValue string
	Headers                   string // extra "Name: value" lines

	OrderURL, OrderMethod string
	Body                  string // JSON template, empty = DefaultBody
	IDPath                string // where the answer holds the order id (default "id")

	StatusURL    string // with {id} or {reference}; empty = no polling (webhook only)
	StatusPath   string // default "status"
	StatusMap    string // "shipped=sent,dispatched" lines; the plain names always work
	NumberPath   string // tracking number
	CarrierPath  string
	URLPath      string // tracking link
	RefPath      string // shop reference in webhooks
	ProductsURL  string // optional product list, with {page} and {q}
	ProductsPath string // where the list is ("" = the answer itself)
	ProductID, ProductTitle, ProductSKU,
	ProductPrice, ProductImage, ProductStock string

	HTTP *http.Client
}

// DefaultBody is the order as sent when no template is set. In a template, text such
// as "{{order.reference}}" is replaced by the value (a lone placeholder keeps its type,
// so numbers stay numbers), and in a list the object with "$each": "items" is repeated
// for each line.
const DefaultBody = `{
  "reference": "{{order.reference}}",
  "created": "{{order.created}}",
  "currency": "{{order.currency}}",
  "email": "{{order.email}}",
  "notes": "{{order.notes}}",
  "shipping_address": {
    "name": "{{shipping.name}}",
    "company": "{{shipping.company}}",
    "address1": "{{shipping.line1}}",
    "address2": "{{shipping.line2}}",
    "postal_code": "{{shipping.postal_code}}",
    "city": "{{shipping.city}}",
    "region": "{{shipping.region}}",
    "country": "{{shipping.country}}",
    "phone": "{{shipping.phone}}"
  },
  "items": [
    {
      "$each": "items",
      "product_id": "{{item.product_id}}",
      "variant_id": "{{item.variant_id}}",
      "sku": "{{item.sku}}",
      "name": "{{item.name}}",
      "options": "{{item.options}}",
      "quantity": "{{item.quantity}}",
      "unit_price": "{{item.unit_price}}"
    }
  ]
}`

var placeholder = regexp.MustCompile(`\{\{\s*([a-z0-9_.]+)\s*\}\}`)

func toMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	_ = dec.Decode(&m)
	return m
}

// Render fills the body template for an order.
func (c *Custom) Render(o *orders.Order, items []Item) (any, error) {
	t := c.Body
	if strings.TrimSpace(t) == "" {
		t = DefaultBody
	}
	var tpl any
	dec := json.NewDecoder(strings.NewReader(t))
	dec.UseNumber()
	if err := dec.Decode(&tpl); err != nil {
		return nil, fmt.Errorf("the order body is not valid JSON: %w", err)
	}
	om := toMap(o)
	for _, k := range []string{"token", "admin_notes", "supplier_orders", "payment_id"} {
		delete(om, k)
	}
	dec2 := func(cents int64) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }
	om["total"], om["shipping_price"], om["subtotal"] = dec2(o.TotalCents), dec2(o.ShippingCents), dec2(o.SubtotalCents)
	ship := toMap(o.Shipping)
	ship["name"] = o.Shipping.Name()
	bill := ship
	if o.Billing != nil {
		bill = toMap(o.Billing)
		bill["name"] = o.Billing.Name()
	}
	scope := map[string]any{"order": om, "shipping": ship, "billing": bill}
	var lines []any
	for i, it := range items {
		m := toMap(it.Line)
		m["index"] = i + 1
		m["quantity"] = units(it)
		m["unit_price"] = dec2(it.Line.UnitCents)
		m["product_id"], m["variant_id"], m["shipping"], m["note"], m["print_file"] = it.Mapping.ProductID, it.Mapping.SKUAttr, it.Mapping.Shipping, it.Mapping.Note, it.Mapping.PrintFile
		lines = append(lines, m)
	}
	return render(tpl, scope, lines)
}

func render(t any, scope map[string]any, items []any) (any, error) {
	value := func(path string) (any, error) {
		root, _, _ := strings.Cut(path, ".")
		if _, ok := scope[root]; !ok {
			return nil, fmt.Errorf("unknown placeholder {{%s}} (use order., shipping., billing., or item. inside a list with \"$each\")", path)
		}
		v, _ := httpx.Lookup(scope, path)
		return v, nil // an empty optional field is null, or "" inside text
	}
	switch x := t.(type) {
	case string:
		if m := placeholder.FindStringSubmatch(x); m != nil && m[0] == x {
			v, err := value(m[1])
			if v == nil {
				v = ""
			}
			return v, err
		}
		var err error
		s := placeholder.ReplaceAllStringFunc(x, func(p string) string {
			v, e := value(placeholder.FindStringSubmatch(p)[1])
			if e != nil {
				err = e
			}
			return httpx.Text(v)
		})
		return s, err
	case map[string]any:
		out := map[string]any{}
		for k, v := range x {
			r, err := render(v, scope, items)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case []any:
		out := []any{}
		for _, v := range x {
			m, ok := v.(map[string]any)
			if !ok || m["$each"] != "items" {
				r, err := render(v, scope, items)
				if err != nil {
					return nil, err
				}
				out = append(out, r)
				continue
			}
			one := map[string]any{}
			for k, f := range m {
				if k != "$each" {
					one[k] = f
				}
			}
			for _, it := range items {
				in := map[string]any{"item": it}
				for k, f := range scope {
					in[k] = f
				}
				r, err := render(one, in, nil)
				if err != nil {
					return nil, err
				}
				out = append(out, r)
			}
		}
		return out, nil
	}
	return t, nil
}

// Name implements Supplier.
func (c *Custom) Name() string { return c.ID }

func (c *Custom) call(ctx context.Context, method, u string, header map[string]string, in, out any) error {
	h := map[string]string{}
	for _, l := range strings.Split(c.Headers, "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) != "" {
			h[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	for k, v := range header {
		h[k] = v
	}
	switch c.Auth {
	case "bearer":
		h["Authorization"] = "Bearer " + c.AuthValue
	case "basic":
		h["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(c.AuthValue))
	case "header":
		h[firstOf(c.AuthName, "X-API-Key")] = c.AuthValue
	case "query":
		p, err := url.Parse(u)
		if err != nil {
			return err
		}
		q := p.Query()
		q.Set(firstOf(c.AuthName, "api_key"), c.AuthValue)
		p.RawQuery = q.Encode()
		u = p.String()
	}
	hc := c.HTTP
	if hc == nil {
		hc = httpx.Guarded()
	}
	err := httpx.JSON(ctx, hc, firstOf(c.Label, c.ID), method, u, h, in, out)
	if err != nil && c.AuthValue != "" && c.Auth == "query" {
		// Go puts the whole address in network errors.
		s := strings.ReplaceAll(err.Error(), url.QueryEscape(c.AuthValue), "***")
		if httpx.Status(err) == 0 {
			err = errors.New(s)
		}
	}
	return err
}

// Place implements Supplier. The Idempotency-Key header lets the API drop a repeat.
func (c *Custom) Place(ctx context.Context, o *orders.Order, items []Item) (orders.SupplierOrder, error) {
	so := newSupplierOrder(c.ID, items)
	body, err := c.Render(o, items)
	if err != nil {
		return failed(so, err)
	}
	var r any
	if err := c.call(ctx, firstOf(c.OrderMethod, "POST"), c.OrderURL, map[string]string{"Idempotency-Key": orderKey(o.Reference, items, 1)}, body, &r); err != nil {
		return failed(so, err)
	}
	id := httpx.PathText(r, firstOf(c.IDPath, "id"))
	if id == "" {
		// Accepted, but the answer has no id: follow it by our own reference.
		id = o.Reference
	}
	so.OrderIDs, so.Status = []string{id}, Placed
	return so, nil
}

// Refresh implements Supplier.
func (c *Custom) Refresh(ctx context.Context, so orders.SupplierOrder) (orders.SupplierOrder, error) {
	if c.StatusURL == "" {
		return so, nil
	}
	return refreshOne(so, func(so *orders.SupplierOrder, id string) error {
		u := strings.NewReplacer("{id}", url.PathEscape(id), "{reference}", url.PathEscape(id)).Replace(c.StatusURL)
		var r any
		if err := c.call(ctx, "GET", u, nil, nil, &r); err != nil {
			return err
		}
		c.apply(so, r)
		return nil
	})
}

// apply reads the status and tracking of an answer or a webhook.
func (c *Custom) apply(so *orders.SupplierOrder, r any) {
	addParcel(so, orders.Parcel{Carrier: httpx.PathText(r, firstOf(c.CarrierPath, "carrier")), Number: httpx.PathText(r, firstOf(c.NumberPath, "tracking_number")),
		URL: webURL(httpx.PathText(r, firstOf(c.URLPath, "tracking_url")))})
	if st := c.status(httpx.PathText(r, firstOf(c.StatusPath, "status"))); st != "" {
		so.Status, so.Error = st, ""
		if st == Failed {
			so.Error = firstOf(c.Label, c.ID) + " refused the order"
		}
	}
}

func webURL(u string) string {
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
		return u
	}
	return ""
}

func (c *Custom) status(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return ""
	}
	known := []string{Placed, Failed, Shipped, Delivered, Canceled}
	for _, l := range strings.Split(c.StatusMap, "\n") {
		k, vals, ok := strings.Cut(l, "=")
		k = strings.ToLower(strings.TrimSpace(k))
		if !ok {
			continue
		}
		for _, x := range strings.Split(vals, ",") {
			if strings.ToLower(strings.TrimSpace(x)) == v {
				for _, s := range known {
					if s == k {
						return s
					}
				}
			}
		}
	}
	for _, s := range known {
		if s == v {
			return s
		}
	}
	return ""
}

// Webhook reads a call from the API: the order it is about (supplier order id and shop
// reference, either may be empty) and a function applying its content.
func (c *Custom) Webhook(body any) (id, ref string, apply func(orders.SupplierOrder) orders.SupplierOrder) {
	id = httpx.PathText(body, firstOf(c.IDPath, "id"))
	ref = httpx.PathText(body, firstOf(c.RefPath, "reference"))
	return id, ref, func(so orders.SupplierOrder) orders.SupplierOrder {
		c.apply(&so, body)
		so.Updated = time.Now().UTC()
		return so
	}
}

// Check renders the body template with a sample order.
func (c *Custom) Check() error {
	sample := &orders.Order{Reference: "TEST-0001", Currency: "EUR", Email: "test@example.com", Created: time.Now().UTC(),
		Shipping: orders.Address{FirstName: "Test", LastName: "Customer", Line1: "Main street 1", PostalCode: "1000", City: "Brussels", Country: "BE"}}
	_, err := c.Render(sample, []Item{{Line: orders.Line{SKU: "test", Name: "Test", Quantity: 1, UnitCents: 100}}})
	return err
}

// Test implements Tester: it renders a sample order and, when there is an address to
// read from, calls it. It never sends an order.
func (c *Custom) Test(ctx context.Context) (string, error) {
	if err := c.Check(); err != nil {
		return "", err
	}
	if c.ProductsURL == "" {
		return "The settings are valid. There is no product list address, so nothing was called: the first order is the real test", nil
	}
	list, _, err := c.Products(ctx, "", 1)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Connected: %d products on the first page", len(list)), nil
}

// Products implements Cataloger.
func (c *Custom) Products(ctx context.Context, q string, page int) ([]Product, bool, error) {
	if c.ProductsURL == "" {
		return nil, false, errors.New("this connection has no product list address: type the product id by hand")
	}
	paged := strings.Contains(c.ProductsURL, "{page}")
	u := strings.NewReplacer("{page}", fmt.Sprint(page), "{q}", url.QueryEscape(q)).Replace(c.ProductsURL)
	var r any
	if err := c.call(ctx, "GET", u, nil, nil, &r); err != nil {
		return nil, false, err
	}
	v, _ := httpx.Lookup(r, c.ProductsPath)
	list, ok := v.([]any)
	if !ok {
		return nil, false, fmt.Errorf("no product list at %q in the answer", firstOf(c.ProductsPath, "the top level"))
	}
	var out []Product
	for _, x := range list {
		p := Product{ID: httpx.PathText(x, firstOf(c.ProductID, "id")), Title: httpx.PathText(x, firstOf(c.ProductTitle, "name")), Image: webURL(httpx.PathText(x, firstOf(c.ProductImage, "image")))}
		if p.ID == "" || !contains(p, q) {
			continue
		}
		price, _ := httpx.Lookup(x, firstOf(c.ProductPrice, "price"))
		p.Variants = []Variant{{Title: p.Title, SKU: httpx.PathText(x, firstOf(c.ProductSKU, "sku")), Image: p.Image, CostCents: httpx.Cents(price),
			Stock: httpx.PathText(x, firstOf(c.ProductStock, "stock"))}}
		out = append(out, p)
	}
	return out, paged && len(list) > 0, nil
}

// Product implements Cataloger.
func (c *Custom) Product(ctx context.Context, id string) (Product, error) {
	for page := 1; page <= 20; page++ {
		list, more, err := c.Products(ctx, "", page)
		if err != nil {
			return Product{}, err
		}
		for _, p := range list {
			if p.ID == id {
				return p, nil
			}
		}
		if !more {
			break
		}
	}
	return Product{}, fmt.Errorf("product %s is not in the list", id)
}
