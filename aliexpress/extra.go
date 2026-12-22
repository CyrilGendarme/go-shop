package aliexpress

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The gateway answers lists either as [ {…} ] or wrapped as {"some_name": [ {…} ]},
// and numbers and booleans sometimes as text. These helpers read every form.

func objects(v any) []map[string]any {
	switch x := v.(type) {
	case []any:
		var out []map[string]any
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	case map[string]any:
		if len(x) == 1 {
			for _, e := range x {
				return objects(e)
			}
		}
	}
	return nil
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

func cents(s string) int64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return int64(f*100 + 0.5)
}

func millis(s string) time.Time {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(n).UTC()
}

// Event is a scan of a parcel.
type Event struct {
	Time time.Time `json:"time"`
	Text string    `json:"text"`
}

// Parcel is the carrier's view of a parcel of an order.
type Parcel struct {
	Number  string    `json:"number"`
	Carrier string    `json:"carrier"`
	ETA     time.Time `json:"eta"`
	Events  []Event   `json:"events"` // newest first
}

// GetTracking reads the carrier scans of an order (aliexpress.ds.order.tracking.get).
func (c *Client) GetTracking(ctx context.Context, orderID, language string) ([]Parcel, error) {
	raw, err := c.Call(ctx, "aliexpress.ds.order.tracking.get", map[string]string{"ae_order_id": orderID, "language": language})
	if err != nil {
		return nil, err
	}
	var r struct {
		Result struct {
			Msg  string `json:"msg"`
			Data struct {
				Lines any `json:"tracking_detail_line_list"`
			} `json:"data"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("aliexpress: tracking %s: %w", orderID, err)
	}
	var out []Parcel
	for _, l := range objects(r.Result.Data.Lines) {
		p := Parcel{Number: text(l["mail_no"]), Carrier: text(l["carrier_name"]), ETA: millis(text(l["eta_time_stamps"]))}
		for _, e := range objects(l["detail_node_list"]) {
			t := text(e["tracking_detail_desc"])
			if t == "" {
				t = text(e["tracking_name"])
			}
			p.Events = append(p.Events, Event{Time: millis(text(e["time_stamp"])), Text: t})
		}
		sort.SliceStable(p.Events, func(i, j int) bool { return p.Events[i].Time.After(p.Events[j].Time) })
		if p.Number != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

// Delivery is a shipping service offered for a product.
type Delivery struct {
	Code     string `json:"code"` // for Item.LogisticsServiceName
	Company  string `json:"company"`
	FeeCents int64  `json:"fee_cents"`
	Currency string `json:"currency"`
	MinDays  int    `json:"min_days"`
	MaxDays  int    `json:"max_days"`
	Tracked  bool   `json:"tracked"`
	From     string `json:"from"`
}

// Freight lists the shipping services for a product SKU (aliexpress.ds.freight.query).
func (c *Client) Freight(ctx context.Context, productID, skuID string, quantity int64, country, currency string) ([]Delivery, error) {
	if quantity < 1 {
		quantity = 1
	}
	q, _ := json.Marshal(map[string]string{"productId": productID, "selectedSkuId": skuID, "quantity": strconv.FormatInt(quantity, 10),
		"shipToCountry": country, "currency": currency, "language": "en_US", "locale": "en_US"})
	raw, err := c.Call(ctx, "aliexpress.ds.freight.query", map[string]string{"queryDeliveryReq": string(q)})
	if err != nil {
		return nil, err
	}
	var r struct {
		Result struct {
			Msg     string `json:"msg"`
			Success any    `json:"success"`
			Options any    `json:"delivery_options"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("aliexpress: freight %s: %w", productID, err)
	}
	if text(r.Result.Success) == "false" {
		return nil, fmt.Errorf("aliexpress: %s", r.Result.Msg)
	}
	var out []Delivery
	for _, d := range objects(r.Result.Options) {
		// shipping_fee_cent is a decimal amount ("1.99") despite its name.
		x := Delivery{Code: text(d["code"]), Company: text(d["company"]), FeeCents: cents(text(d["shipping_fee_cent"])), Currency: text(d["shipping_fee_currency"]),
			Tracked: text(d["tracking"]) == "true", From: text(d["ship_from_country"])}
		if text(d["free_shipping"]) == "true" {
			x.FeeCents = 0
		}
		x.MinDays, _ = strconv.Atoi(text(d["min_delivery_days"]))
		x.MaxDays, _ = strconv.Atoi(text(d["max_delivery_days"]))
		out = append(out, x)
	}
	return out, nil
}

// Search finds products by words (aliexpress.ds.text.search).
func (c *Client) Search(ctx context.Context, words, country, currency, locale string, page, size int) ([]Product, int, error) {
	raw, err := c.Call(ctx, "aliexpress.ds.text.search", map[string]string{"keyWord": words, "local": locale, "countryCode": country, "currency": currency,
		"pageIndex": strconv.Itoa(page), "pageSize": strconv.Itoa(size)})
	if err != nil {
		return nil, 0, err
	}
	var r struct {
		Msg  string `json:"msg"`
		Data struct {
			Total    any `json:"totalCount"`
			Products any `json:"products"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, 0, fmt.Errorf("aliexpress: search: %w", err)
	}
	var out []Product
	for _, x := range objects(r.Data.Products) {
		img := text(x["itemMainPic"])
		if strings.HasPrefix(img, "//") {
			img = "https:" + img
		}
		out = append(out, Product{ID: text(x["itemId"]), Title: text(x["title"]), Image: img})
	}
	total, _ := strconv.Atoi(text(r.Data.Total))
	return out, total, nil
}
