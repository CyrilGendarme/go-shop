// Package shipping reads carrier prices from a shipping platform (Sendcloud).
package shipping

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/CyrilGendarme/go-shop/internal/httpx"
)

// Rate is the price of one parcel to a country with one delivery option.
type Rate struct {
	Country     string `json:"country"`
	Carrier     string `json:"carrier"`
	CarrierName string `json:"carrier_name"`
	Option      string `json:"option"` // name of the delivery option
	Cents       int64  `json:"cents"`  // as quoted by the platform
	Currency    string `json:"currency"`
	Hours       int    `json:"hours,omitempty"` // delivery time, 0 = unknown
}

// Sendcloud reads prices with API v3 (POST /shipping-options with quotes).
type Sendcloud struct {
	Public, Secret string
	FromCountry    string
	FromPostal     string
	BaseURL        string        // default https://panel.sendcloud.sc/api/v3
	Pause          time.Duration // before the second try of a refused call (default 2 s)
}

type money struct {
	Value    string `json:"value"`
	Currency string `json:"currency"`
}

type weight struct {
	Value json.Number `json:"value"`
	Unit  string      `json:"unit"`
}

func (w weight) grams() (float64, bool) {
	v, err := w.Value.Float64()
	if err != nil {
		return 0, false
	}
	switch w.Unit {
	case "kg":
		return v * 1000, true
	case "lbs":
		return v * 453.59237, true
	case "oz":
		return v * 28.349523125, true
	}
	return v, true
}

type option struct {
	Code            string                      `json:"code"`
	Name            string                      `json:"name"`
	Carrier         struct{ Code, Name string } `json:"carrier"`
	Functionalities struct {
		LastMile   string `json:"last_mile"`
		FormFactor string `json:"form_factor"`
		B2C        *bool  `json:"b2c"`
		B2B        *bool  `json:"b2b"`
		Returns    bool   `json:"returns"`
	} `json:"functionalities"`
	Quotes []struct {
		Weight   struct{ Min, Max weight } `json:"weight"`
		LeadTime *json.Number              `json:"lead_time"`
		Price    struct {
			Total     *money `json:"total"`
			Converted *money `json:"converted_price"`
		} `json:"price"`
	} `json:"quotes"`
}

// home: a parcel brought to a customer's door (not a return, letter, pallet or
// pickup point).
func (o option) home() bool {
	f := o.Functionalities
	if f.Returns || f.LastMile != "" && f.LastMile != "home_delivery" || f.FormFactor != "" && f.FormFactor != "parcel" {
		return false
	}
	return f.B2C == nil || *f.B2C || f.B2B == nil || !*f.B2B
}

// price is the quote for a weight in one currency; false when there is none.
func (o option) price(grams int, currency string) (cents int64, hours int, ok bool) {
	for _, q := range o.Quotes {
		if min, known := q.Weight.Min.grams(); known && float64(grams) < min-1e-6 {
			continue
		}
		if max, known := q.Weight.Max.grams(); known && max > 0 && float64(grams) > max+1e-6 {
			continue
		}
		for _, m := range []*money{q.Price.Total, q.Price.Converted} {
			if m == nil || !strings.EqualFold(m.Currency, currency) {
				continue
			}
			v, err := strconv.ParseFloat(m.Value, 64)
			if err != nil || v <= 0 { // no real parcel is free: a missing price
				continue
			}
			c := int64(math.Round(v * 100))
			if ok && c >= cents {
				continue
			}
			cents, hours, ok = c, 0, true
			if q.LeadTime != nil {
				if h, err := q.LeadTime.Int64(); err == nil {
					hours = int(h)
				}
			}
		}
	}
	return cents, hours, ok
}

func (c *Sendcloud) options(ctx context.Context, country string, grams int) ([]option, error) {
	from := map[string]string{"country_code": c.FromCountry}
	if c.FromPostal != "" {
		from["postal_code"] = c.FromPostal
	}
	in := map[string]any{
		"from_address": from, "to_address": map[string]string{"country_code": country},
		"parcels":          []any{map[string]any{"weight": map[string]string{"value": strconv.FormatFloat(float64(grams)/1000, 'f', -1, 64), "unit": "kg"}}},
		"calculate_quotes": true,
	}
	base := c.BaseURL
	if base == "" {
		base = os.Getenv("SENDCLOUD_BASE_URL")
	}
	if base == "" {
		base = "https://panel.sendcloud.sc/api/v3"
	}
	head := map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(c.Public+":"+c.Secret))}
	var out struct {
		Data []option `json:"data"`
	}
	call := func() error {
		out.Data = nil
		return httpx.JSON(ctx, httpx.Client(), "Sendcloud", http.MethodPost, strings.TrimRight(base, "/")+"/shipping-options", head, in, &out)
	}
	err := call()
	if httpx.Status(err) == http.StatusTooManyRequests {
		pause := c.Pause
		if pause == 0 {
			pause = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pause):
		}
		err = call()
	}
	if s := httpx.Status(err); s == http.StatusUnauthorized || s == http.StatusForbidden {
		return nil, fmt.Errorf("Sendcloud refuses the keys: check the public and the secret key (HTTP %d)", s)
	}
	return out.Data, err
}

// Test checks the keys with a parcel of 1 kg inside the sender's country.
func (c *Sendcloud) Test(ctx context.Context) (string, error) {
	list, err := c.options(ctx, c.FromCountry, 1000)
	if err != nil {
		return "", err
	}
	names := map[string]bool{}
	for _, o := range list {
		if o.home() {
			names[firstOf(o.Carrier.Name, o.Carrier.Code)] = true
		}
	}
	if len(names) == 0 {
		return "", fmt.Errorf("Sendcloud accepts the keys but offers no home delivery from %s: turn on a carrier in your Sendcloud account", c.FromCountry)
	}
	var all []string
	for n := range names {
		all = append(all, n)
	}
	sort.Strings(all)
	return "Connected. Carriers: " + strings.Join(all, ", "), nil
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Rates returns, per country, the home deliveries that have a price for the weight,
// cheapest first. A country without any is left out. One failed country fails the call.
func (c *Sendcloud) Rates(ctx context.Context, countries []string, grams int, currency string) (map[string][]Rate, error) {
	if grams <= 0 {
		return nil, errors.New("give the weight of the parcel")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	var first error
	out := map[string][]Rate{}
	slots := make(chan struct{}, 4) // Sendcloud allows 15 calls per second, 100 per minute
	for _, cc := range countries {
		wg.Add(1)
		go func(cc string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if ctx.Err() != nil {
				return
			}
			list, err := c.options(ctx, cc, grams)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if first == nil {
					first = err
					cancel()
				}
				return
			}
			for _, o := range list {
				if !o.home() {
					continue
				}
				if cents, hours, ok := o.price(grams, currency); ok {
					out[cc] = append(out[cc], Rate{Country: cc, Carrier: o.Carrier.Code, CarrierName: firstOf(o.Carrier.Name, o.Carrier.Code),
						Option: firstOf(o.Name, o.Code), Cents: cents, Currency: currency, Hours: hours})
				}
			}
			sort.SliceStable(out[cc], func(i, j int) bool { return out[cc][i].Cents < out[cc][j].Cents })
		}(cc)
	}
	wg.Wait()
	if first != nil {
		return nil, first
	}
	return out, nil
}
