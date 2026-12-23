// Package connections keeps the API connections a shop owner sets in the admin panel:
// suppliers (AliExpress, print on demand, any JSON API) and tracking services. The
// credentials stay in one file on the server and are never sent back to the browser.
package connections

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/CyrilGendarme/go-shop/internal/jsonfile"
	"github.com/CyrilGendarme/go-shop/shipping"
	"github.com/CyrilGendarme/go-shop/supplier"
	"github.com/CyrilGendarme/go-shop/tracking"
)

// Field is a setting of a kind of connection, as drawn by the admin panel.
type Field struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Help     string   `json:"help,omitempty"`
	Type     string   `json:"type"` // text, secret, bool, select, textarea, url
	Options  []string `json:"options,omitempty"`
	Required bool     `json:"required,omitempty"`
	Default  string   `json:"default,omitempty"`
	Group    string   `json:"group,omitempty"`
}

// Kind is a service that can be connected.
type Kind struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Group    string  `json:"group"` // supplier, pod, custom, shipping, tracking
	About    string  `json:"about"`
	URL      string  `json:"url,omitempty"` // where to get the key
	Many     bool    `json:"many,omitempty"`
	Products bool    `json:"products"` // products can be looked up
	Webhook  string  `json:"webhook,omitempty"`
	Fields   []Field `json:"fields"`
}

const autoSubmit = "Off: the order waits at %s until you confirm and pay it there. On: %s charges your account and prints without asking."

// Kinds are the supported services.
var Kinds = []Kind{
	{ID: "aliexpress", Name: "AliExpress", Group: "supplier", Products: true, URL: "https://openservice.aliexpress.com",
		About: "Dropshipping: paid orders are placed at AliExpress and shipped to the customer. Create a Dropshipping app to get the keys, save them here, then connect your buyer account.",
		Fields: []Field{
			{Key: "app_key", Label: "App key", Type: "text", Required: true},
			{Key: "app_secret", Label: "App secret", Type: "secret", Required: true},
			{Key: "auto_submit", Label: "Pay AliExpress orders automatically", Type: "bool", Help: "Uses the payment method saved at AliExpress. Off: you pay each order in AliExpress."},
			{Key: "currency", Label: "Payment currency", Type: "text", Default: "USD"},
			{Key: "country", Label: "Country for product look-ups", Type: "text", Default: "BE", Help: "Two letters. Prices and stock depend on it."},
			{Key: "memo", Label: "Note to the seller", Type: "text", Help: "Written on every order, e.g. no invoice or price in the parcel please."},
		}},
	{ID: "printful", Name: "Printful", Group: "pod", Products: true, URL: "https://developers.printful.com/tokens",
		About:   "Print on demand. Create the products in a Printful store of the type Manual order / API, then link them to the shop's products.",
		Webhook: "package_shipped, order_updated, order_failed, order_canceled",
		Fields: []Field{
			{Key: "token", Label: "Private token", Type: "secret", Required: true, Help: "Needs access to orders and store products. It expires: renew it here."},
			{Key: "store_id", Label: "Store id", Type: "text", Help: "Only with a token for the whole account."},
			{Key: "auto_submit", Label: "Confirm orders automatically", Type: "bool", Help: fmt.Sprintf(autoSubmit, "Printful", "Printful")},
		}},
	{ID: "printify", Name: "Printify", Group: "pod", Products: true, URL: "https://printify.com/app/account/api",
		About:   "Print on demand. Create the products in a Printify shop of the type API, then link them to the shop's products.",
		Webhook: "order:updated, order:shipment:created, order:shipment:delivered",
		Fields: []Field{
			{Key: "token", Label: "Personal access token", Type: "secret", Required: true, Help: "Valid for one year: renew it here."},
			{Key: "shop_id", Label: "Shop id", Type: "text", Help: "Leave empty and press Test: the ids of your shops are listed."},
			{Key: "auto_submit", Label: "Send orders to production automatically", Type: "bool", Help: fmt.Sprintf(autoSubmit, "Printify", "Printify")},
		}},
	{ID: "gelato", Name: "Gelato", Group: "pod", URL: "https://dashboard.gelato.com/keys/manage",
		About:   "Print on demand. Each shop variant is linked to a Gelato product uid and the address of its print file.",
		Webhook: "order_status_updated, order_item_tracking_code_updated",
		Fields: []Field{
			{Key: "token", Label: "API key", Type: "secret", Required: true},
			{Key: "currency", Label: "Currency", Type: "text", Help: "Empty: the currency of the order."},
			{Key: "auto_submit", Label: "Create real orders, not drafts", Type: "bool", Help: fmt.Sprintf(autoSubmit, "Gelato", "Gelato")},
		}},
	{ID: "custom", Name: "Custom API", Group: "custom", Many: true, Products: true,
		About:   "Any service with a JSON API: a supplier, a warehouse, an ERP. You set the addresses, the sign-in and how the order is written.",
		Webhook: "status and tracking updates",
		Fields: []Field{
			{Key: "order_url", Label: "Address orders are sent to", Type: "url", Required: true, Group: "Orders"},
			{Key: "order_method", Label: "Method", Type: "select", Options: []string{"POST", "PUT", "PATCH"}, Default: "POST", Group: "Orders"},
			{Key: "body", Label: "Order body (JSON template)", Type: "textarea", Default: supplier.DefaultBody, Group: "Orders",
				Help: `Placeholders: {{order.…}}, {{shipping.…}}, {{billing.…}} and, in the object with "$each": "items", {{item.sku}}, {{item.product_id}}, {{item.variant_id}}, {{item.quantity}}, {{item.unit_price}}, {{item.name}}, {{item.options}}, {{item.print_file}}.`},
			{Key: "id_path", Label: "Order id in the answer", Type: "text", Default: "id", Help: "A path such as data.order.id", Group: "Orders"},
			{Key: "auth", Label: "Sign-in", Type: "select", Options: []string{"none", "bearer", "header", "query", "basic"}, Default: "bearer", Group: "Sign-in"},
			{Key: "auth_name", Label: "Header or parameter name", Type: "text", Help: "For header (X-API-Key by default) and query (api_key by default).", Group: "Sign-in"},
			{Key: "auth_value", Label: "Key", Type: "secret", Help: "For basic: user:password", Group: "Sign-in"},
			{Key: "headers", Label: "Extra headers", Type: "textarea", Help: "One per line, Name: value. Shown to everyone who sees this page: no secrets here.", Group: "Sign-in"},
			{Key: "status_url", Label: "Address of an order's status", Type: "url", Help: "With {id}, e.g. https://api.example.com/orders/{id}. Empty: updates come through the webhook.", Group: "Status and tracking"},
			{Key: "status_path", Label: "Status", Type: "text", Default: "status", Group: "Status and tracking"},
			{Key: "status_map", Label: "Status names", Type: "textarea", Help: "One per line: shipped=sent,dispatched. Known: placed, shipped, delivered, canceled, failed.", Group: "Status and tracking"},
			{Key: "number_path", Label: "Tracking number", Type: "text", Default: "tracking_number", Group: "Status and tracking"},
			{Key: "carrier_path", Label: "Carrier", Type: "text", Default: "carrier", Group: "Status and tracking"},
			{Key: "url_path", Label: "Tracking link", Type: "text", Default: "tracking_url", Group: "Status and tracking"},
			{Key: "ref_path", Label: "Shop reference (in webhooks)", Type: "text", Default: "reference", Group: "Status and tracking"},
			{Key: "products_url", Label: "Address of the product list", Type: "url", Help: "Optional, to pick products from a list. {page} and {q} are replaced.", Group: "Products"},
			{Key: "products_path", Label: "List in the answer", Type: "text", Help: "Empty when the answer is the list itself.", Group: "Products"},
			{Key: "product_id", Label: "Product id", Type: "text", Default: "id", Group: "Products"},
			{Key: "product_title", Label: "Name", Type: "text", Default: "name", Group: "Products"},
			{Key: "product_sku", Label: "SKU", Type: "text", Default: "sku", Group: "Products"},
			{Key: "product_price", Label: "Price", Type: "text", Default: "price", Group: "Products"},
			{Key: "product_image", Label: "Image", Type: "text", Default: "image", Group: "Products"},
			{Key: "product_stock", Label: "Stock", Type: "text", Default: "stock", Group: "Products"},
		}},
	{ID: "sendcloud", Name: "Sendcloud", Group: "shipping", URL: "https://app.sendcloud.com",
		About: "Carrier prices (bpost, DHL, DPD…) for your delivery price lists. In Sendcloud, open Settings, Integrations, connect Sendcloud API, then copy its two keys here. Nothing is ordered or charged by reading prices.",
		Fields: []Field{
			{Key: "public_key", Label: "Public key", Type: "text", Required: true},
			{Key: "secret_key", Label: "Secret key", Type: "secret", Required: true},
			{Key: "country", Label: "Parcels leave from (country)", Type: "text", Default: "BE", Help: "Two letters."},
			{Key: "postal_code", Label: "Parcels leave from (postal code)", Type: "text", Help: "Makes the prices more exact."},
		}},
	{ID: "17track", Name: "17TRACK", Group: "tracking", URL: "https://api.17track.net",
		About:   "Follows parcels of 3000+ carriers, AliExpress ones included. Each parcel uses one unit of your 17TRACK quota.",
		Webhook: "TRACKING_UPDATED",
		Fields: []Field{
			{Key: "token", Label: "API key", Type: "secret", Required: true},
			{Key: "notify", Label: "Email the customer when the parcel is delivered", Type: "bool"},
		}},
	{ID: "aftership", Name: "AfterShip", Group: "tracking", URL: "https://admin.aftership.com",
		About:   "Follows parcels of 1000+ carriers.",
		Webhook: "tracking updates",
		Fields: []Field{
			{Key: "token", Label: "API key", Type: "secret", Required: true},
			{Key: "webhook_secret", Label: "Webhook secret", Type: "secret", Help: "Needed to receive updates right away. Without it, parcels are checked every few hours."},
			{Key: "notify", Label: "Email the customer when the parcel is delivered", Type: "bool"},
		}},
}

// KindByID returns a kind, or nil.
func KindByID(id string) *Kind {
	for i := range Kinds {
		if Kinds[i].ID == id {
			return &Kinds[i]
		}
	}
	return nil
}

func (k *Kind) field(key string) *Field {
	for i := range k.Fields {
		if k.Fields[i].Key == key {
			return &k.Fields[i]
		}
	}
	return nil
}

// Connection is a configured service.
type Connection struct {
	ID      string            `json:"id"` // the kind, or "custom-<name>"
	Kind    string            `json:"kind"`
	Name    string            `json:"name"`
	Enabled bool              `json:"enabled"`
	Values  map[string]string `json:"values"` // settings and secrets
	Updated time.Time         `json:"updated"`
}

// Get returns a setting, or its default.
func (c Connection) Get(key string) string {
	if v := c.Values[key]; v != "" {
		return v
	}
	if k := KindByID(c.Kind); k != nil {
		if f := k.field(key); f != nil {
			return f.Default
		}
	}
	return ""
}

// On reads a bool setting.
func (c Connection) On(key string) bool { return c.Values[key] == "1" }

// Public is a connection without its secrets, for the browser.
type Public struct {
	Connection
	Secrets map[string]bool `json:"secrets"` // which secrets are set
}

// Public hides the secrets.
func (c Connection) Public() Public {
	p := Public{Connection: c, Secrets: map[string]bool{}}
	p.Values = map[string]string{}
	k := KindByID(c.Kind)
	for key, v := range c.Values {
		if f := k.field(key); f == nil || f.Type == "secret" {
			p.Secrets[key] = v != ""
			continue
		}
		p.Values[key] = v
	}
	return p
}

// Store keeps the connections in one file.
type Store struct {
	f *jsonfile.File[map[string]Connection]
}

// Open returns the store kept at path.
func Open(path string) *Store {
	return &Store{f: jsonfile.New[map[string]Connection](path)}
}

// List returns the connections sorted by id.
func (s *Store) List() ([]Connection, error) {
	m, err := s.f.Read()
	out := make([]Connection, 0, len(m))
	for _, c := range m {
		if KindByID(c.Kind) != nil {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, err
}

// Get returns one connection.
func (s *Store) Get(id string) (Connection, bool) {
	m, _ := s.f.Read()
	c, ok := m[id]
	return c, ok && KindByID(c.Kind) != nil
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// addresses are the settings of a custom API that receive its key.
var addresses = []string{"order_url", "status_url", "products_url"}

func host(v string) string {
	u, err := url.Parse(strings.NewReplacer("{", "", "}", "").Replace(v))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// Save creates (empty ID) or changes a connection. A secret left empty is kept.
func (s *Store) Save(in Connection) (Connection, error) {
	k := KindByID(in.Kind)
	if k == nil {
		return in, fmt.Errorf("unknown service %q", in.Kind)
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = k.Name
	}
	vals := map[string]string{}
	for _, f := range k.Fields {
		v := strings.TrimSpace(in.Values[f.Key])
		if v == f.Default && f.Type != "secret" {
			v = ""
		}
		switch {
		case v == "":
		case f.Type == "bool" && v != "1":
			v = ""
		case f.Type == "url":
			u, err := url.Parse(strings.NewReplacer("{", "", "}", "").Replace(v))
			if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
				return in, fmt.Errorf("%s: a full address starting with https:// is needed", f.Label)
			}
		case f.Type == "select":
			ok := false
			for _, o := range f.Options {
				ok = ok || o == v
			}
			if !ok {
				return in, fmt.Errorf("%s: one of %s", f.Label, strings.Join(f.Options, ", "))
			}
		}
		if v != "" {
			vals[f.Key] = v
		}
	}
	isNew := in.ID == ""
	_, err := s.f.Update(func(m *map[string]Connection) error {
		if *m == nil {
			*m = map[string]Connection{}
		}
		if isNew {
			in.ID = k.ID
			if k.Many {
				base := k.ID + "-" + strings.Trim(notSlug.ReplaceAllString(strings.ToLower(in.Name), "-"), "-")
				in.ID = strings.TrimRight(base, "-")
				for i := 2; ; i++ {
					if _, used := (*m)[in.ID]; !used {
						break
					}
					in.ID = fmt.Sprintf("%s-%d", base, i)
				}
			} else if _, used := (*m)[in.ID]; used {
				return fmt.Errorf("%s is already connected: edit it", k.Name)
			}
		}
		old, ok := (*m)[in.ID]
		if !isNew && (!ok || old.Kind != in.Kind) {
			return fmt.Errorf("unknown connection %s", in.ID)
		}
		// The stored key must not follow a changed address to another server without
		// being typed again.
		if in.Kind == "custom" && vals["auth_value"] == "" && old.Values["auth_value"] != "" {
			known := map[string]bool{}
			for _, a := range addresses {
				known[host(old.Values[a])] = true
			}
			for _, a := range addresses {
				if h := host(vals[a]); h != "" && !known[h] {
					return fmt.Errorf("the address goes to another server (%s): type the key again", h)
				}
			}
		}
		for _, f := range k.Fields {
			if f.Type == "secret" && vals[f.Key] == "" && old.Values[f.Key] != "" {
				vals[f.Key] = old.Values[f.Key]
			}
			if f.Required && vals[f.Key] == "" && f.Default == "" {
				return fmt.Errorf("%s is required", f.Label)
			}
		}
		in.Values, in.Updated = vals, time.Now().UTC()
		if in.Kind == "custom" {
			c := in.Custom()
			if err := c.Check(); err != nil {
				return err
			}
		}
		(*m)[in.ID] = in
		return nil
	})
	return in, err
}

// Delete removes a connection.
func (s *Store) Delete(id string) error {
	_, err := s.f.Update(func(m *map[string]Connection) error {
		if _, ok := (*m)[id]; !ok {
			return fmt.Errorf("unknown connection %s", id)
		}
		delete(*m, id)
		return nil
	})
	return err
}

// Custom is the supplier of a custom API connection.
func (c Connection) Custom() *supplier.Custom {
	return &supplier.Custom{ID: c.ID, Label: c.Name, Auth: c.Get("auth"), AuthName: c.Get("auth_name"), AuthValue: c.Get("auth_value"), Headers: c.Get("headers"),
		OrderURL: c.Get("order_url"), OrderMethod: c.Get("order_method"), Body: c.Get("body"), IDPath: c.Get("id_path"), StatusURL: c.Get("status_url"),
		StatusPath: c.Get("status_path"), StatusMap: c.Get("status_map"), NumberPath: c.Get("number_path"), CarrierPath: c.Get("carrier_path"), URLPath: c.Get("url_path"),
		RefPath: c.Get("ref_path"), ProductsURL: c.Get("products_url"), ProductsPath: c.Get("products_path"), ProductID: c.Get("product_id"),
		ProductTitle: c.Get("product_title"), ProductSKU: c.Get("product_sku"), ProductPrice: c.Get("product_price"), ProductImage: c.Get("product_image"),
		ProductStock: c.Get("product_stock")}
}

// Supplier builds the supplier of a connection; nil for AliExpress (its client keeps an
// OAuth token, see the shop package) and the tracking services.
func (c Connection) Supplier() supplier.Supplier {
	switch c.Kind {
	case "printful":
		return &supplier.Printful{Token: c.Get("token"), StoreID: c.Get("store_id"), AutoSubmit: c.On("auto_submit")}
	case "printify":
		return &supplier.Printify{Token: c.Get("token"), ShopID: c.Get("shop_id"), AutoSubmit: c.On("auto_submit")}
	case "gelato":
		return &supplier.Gelato{APIKey: c.Get("token"), Currency: c.Get("currency"), AutoSubmit: c.On("auto_submit")}
	case "custom":
		return c.Custom()
	}
	return nil
}

// Rates builds the shipping platform of a connection, or nil.
func (c Connection) Rates() *shipping.Sendcloud {
	if c.Kind != "sendcloud" {
		return nil
	}
	return &shipping.Sendcloud{Public: c.Get("public_key"), Secret: c.Get("secret_key"), FromCountry: strings.ToUpper(c.Get("country")), FromPostal: c.Get("postal_code")}
}

// Tracker builds the tracking service of a connection, or nil.
func (c Connection) Tracker() tracking.Provider {
	switch c.Kind {
	case "17track":
		return &tracking.Track17{Key: c.Get("token")}
	case "aftership":
		return &tracking.AfterShip{Key: c.Get("token"), WebhookSecret: c.Get("webhook_secret")}
	}
	return nil
}
