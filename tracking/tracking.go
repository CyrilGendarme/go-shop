// Package tracking follows parcels at a tracking service, 17TRACK or AfterShip: the
// carriers' scans, a common status and the expected delivery day, whatever the carrier.
package tracking

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/CyrilGendarme/go-shop/internal/httpx"
	"github.com/CyrilGendarme/go-shop/orders"
)

// Status of a parcel, common to every service.
const (
	Pending        = "pending" // no scan yet
	InfoReceived   = "info_received"
	InTransit      = "in_transit"
	OutForDelivery = "out_for_delivery"
	Pickup         = "available_for_pickup"
	FailedAttempt  = "failed_attempt"
	Exception      = "exception" // lost, damaged, returned, customs…
	Delivered      = "delivered"
	Expired        = "expired" // no news for a long time
)

// Parcel to follow.
type Parcel struct {
	Number     string
	ID         string // Info.ID of an earlier answer; empty = not registered yet
	Reference  string // shop order
	Country    string // destination, ISO 3166-1 alpha-2
	PostalCode string // some carriers ask for it
}

// Info is what is known about a parcel.
type Info struct {
	Number  string
	ID      string // at the service
	Status  string
	Carrier string
	ETA     string // 2006-01-02
	Events  []orders.TrackEvent
}

// Provider is a tracking service.
type Provider interface {
	Name() string
	// Test checks the key.
	Test(ctx context.Context) (string, error)
	// Track registers the parcels not known yet and returns what is known, by number.
	// Parcels the service refuses are in the error, next to the results of the others.
	Track(ctx context.Context, parcels []Parcel) (map[string]Info, error)
	// Webhook checks the signature of a call from the service and reads it.
	Webhook(h http.Header, body []byte) ([]Info, error)
}

// ErrSignature: the webhook was not sent by the service.
var ErrSignature = errors.New("bad webhook signature")

const maxEvents = 50

func finish(i Info) Info {
	sort.SliceStable(i.Events, func(a, b int) bool { return i.Events[a].Time.After(i.Events[b].Time) })
	if len(i.Events) > maxEvents {
		i.Events = i.Events[:maxEvents]
	}
	return i
}

func parseTime(s string) time.Time {
	for _, f := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(f, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func dayOf(s string) string {
	if t := parseTime(s); !t.IsZero() && len(s) >= 10 {
		return s[:10]
	}
	return ""
}

func call(ctx context.Context, hc *http.Client, name, method, u string, h map[string]string, in, out any) error {
	if hc == nil {
		hc = httpx.Client()
	}
	return httpx.JSON(ctx, hc, name, method, u, h, in, out)
}

func join(errs []string) error {
	if len(errs) == 0 {
		return nil
	}
	return errors.New(strings.Join(errs, "; "))
}

// ---- 17TRACK ----

// Track17 uses the 17TRACK Tracking API 2.4. Registering a number uses one unit of the
// account's quota, once per parcel.
type Track17 struct {
	Key     string
	BaseURL string
	HTTP    *http.Client
	// Pause between calls: the service allows 3 per second.
	Pause time.Duration
}

// Name implements Provider.
func (t *Track17) Name() string { return "17track" }

type error17 struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type event17 struct {
	UTC         string `json:"time_utc"`
	ISO         string `json:"time_iso"`
	Description string `json:"description"`
	Translation *struct {
		Description string `json:"description"`
	} `json:"description_translation"`
	Location string `json:"location"`
}

type parcel17 struct {
	Number string   `json:"number"`
	Error  *error17 `json:"error"`
	Info   *struct {
		Latest struct {
			Status string `json:"status"`
		} `json:"latest_status"`
		Metrics struct {
			ETA struct {
				From string `json:"from"`
				To   string `json:"to"`
			} `json:"estimated_delivery_date"`
		} `json:"time_metrics"`
		Tracking struct {
			Providers []struct {
				Provider struct {
					Name string `json:"name"`
				} `json:"provider"`
				Events []event17 `json:"events"`
			} `json:"providers"`
		} `json:"tracking"`
	} `json:"track_info"`
}

type answer17 struct {
	Code int `json:"code"`
	Data struct {
		Accepted []parcel17 `json:"accepted"`
		Rejected []parcel17 `json:"rejected"`
		Errors   []error17  `json:"errors"`
		Remain   int        `json:"quota_remain"`
		Total    int        `json:"quota_total"`
	} `json:"data"`
}

func (t *Track17) post(ctx context.Context, path string, in any) (answer17, error) {
	var r answer17
	b := strings.TrimRight(t.BaseURL, "/")
	if b == "" {
		b = "https://api.17track.net"
	}
	if err := call(ctx, t.HTTP, "17TRACK", "POST", b+"/track/v2.4/"+path, map[string]string{"17token": t.Key}, in, &r); err != nil {
		if httpx.Status(err) == http.StatusUnauthorized {
			return r, errors.New("17TRACK refused the key: check it, and the IP whitelist in the 17TRACK settings")
		}
		return r, err
	}
	if len(r.Data.Errors) > 0 {
		return r, fmt.Errorf("17TRACK: %s (%d)", r.Data.Errors[0].Message, r.Data.Errors[0].Code)
	}
	if r.Code != 0 {
		return r, fmt.Errorf("17TRACK: error %d", r.Code)
	}
	return r, nil
}

// Test implements Provider.
func (t *Track17) Test(ctx context.Context) (string, error) {
	r, err := t.post(ctx, "getquota", map[string]any{})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Connected to 17TRACK: %d of %d parcels left", r.Data.Remain, r.Data.Total), nil
}

const (
	registered17 = -18019901 // already registered: fine
	noInfoYet17  = -18019909 // no tracking information yet
)

// Track implements Provider.
func (t *Track17) Track(ctx context.Context, parcels []Parcel) (map[string]Info, error) {
	out := map[string]Info{}
	var errs []string
	pause := t.Pause
	if pause == 0 {
		pause = 400 * time.Millisecond
	}
	for start := 0; start < len(parcels); start += 40 {
		chunk := parcels[start:min(start+40, len(parcels))]
		var reg []map[string]any
		var get []map[string]any
		for _, p := range chunk {
			if p.ID != "" {
				get = append(get, map[string]any{"number": p.Number})
				continue
			}
			m := map[string]any{"number": p.Number, "tag": p.Reference}
			if p.Country != "" {
				m["destination_country"] = p.Country
			}
			if p.PostalCode != "" {
				m["destination_postal_code"] = p.PostalCode
			}
			reg = append(reg, m)
		}
		if len(reg) > 0 {
			r, err := t.post(ctx, "register", reg)
			if err != nil {
				return out, err
			}
			ok := r.Data.Accepted
			for _, x := range r.Data.Rejected {
				if x.Error != nil && x.Error.Code != registered17 {
					errs = append(errs, x.Number+": "+x.Error.Message)
					continue
				}
				ok = append(ok, x)
			}
			for _, x := range ok {
				out[x.Number] = Info{Number: x.Number, ID: x.Number, Status: Pending}
				get = append(get, map[string]any{"number": x.Number})
			}
			time.Sleep(pause)
		}
		if len(get) == 0 {
			continue
		}
		r, err := t.post(ctx, "gettrackinfo", get)
		if err != nil {
			// What was registered is returned, so it is not registered (paid) twice.
			return out, err
		}
		for _, x := range r.Data.Accepted {
			out[x.Number] = x.info()
		}
		for _, x := range r.Data.Rejected {
			if _, known := out[x.Number]; !known && x.Error != nil && x.Error.Code != noInfoYet17 {
				errs = append(errs, x.Number+": "+x.Error.Message)
			}
		}
		time.Sleep(pause)
	}
	return out, join(errs)
}

var status17 = map[string]string{"NotFound": Pending, "InfoReceived": InfoReceived, "InTransit": InTransit, "Expired": Expired, "AvailableForPickup": Pickup,
	"OutForDelivery": OutForDelivery, "DeliveryFailure": FailedAttempt, "Delivered": Delivered, "Exception": Exception}

func (x parcel17) info() Info {
	i := Info{Number: x.Number, ID: x.Number, Status: Pending}
	if x.Info == nil {
		return i
	}
	if s := status17[x.Info.Latest.Status]; s != "" {
		i.Status = s
	}
	eta := x.Info.Metrics.ETA.To
	if eta == "" {
		eta = x.Info.Metrics.ETA.From
	}
	i.ETA = dayOf(eta)
	for _, p := range x.Info.Tracking.Providers {
		if p.Provider.Name != "" {
			i.Carrier = p.Provider.Name // the last one delivers
		}
		for _, e := range p.Events {
			text := e.Description
			if e.Translation != nil && e.Translation.Description != "" {
				text = e.Translation.Description
			}
			at := parseTime(e.UTC)
			if at.IsZero() {
				at = parseTime(e.ISO)
			}
			i.Events = append(i.Events, orders.TrackEvent{Time: at, Text: text, Location: e.Location})
		}
	}
	return finish(i)
}

// Webhook implements Provider: header "sign" = SHA-256 of body + "/" + key.
func (t *Track17) Webhook(h http.Header, body []byte) ([]Info, error) {
	sum := sha256.Sum256([]byte(string(body) + "/" + t.Key))
	if t.Key == "" || !hmac.Equal([]byte(hex.EncodeToString(sum[:])), []byte(strings.ToLower(h.Get("sign")))) {
		return nil, ErrSignature
	}
	var e struct {
		Event string   `json:"event"`
		Data  parcel17 `json:"data"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return nil, err
	}
	if e.Event != "TRACKING_UPDATED" || e.Data.Info == nil {
		return nil, nil // stopped: nothing new about the parcel
	}
	return []Info{e.Data.info()}, nil
}

// ---- AfterShip ----

// AfterShip uses the AfterShip Tracking API, version 2026-07.
type AfterShip struct {
	Key           string
	WebhookSecret string
	BaseURL       string
	HTTP          *http.Client
	Pause         time.Duration // 10 calls per second are allowed
}

// Name implements Provider.
func (a *AfterShip) Name() string { return "aftership" }

func (a *AfterShip) call(ctx context.Context, method, path string, in, out any) error {
	b := strings.TrimRight(a.BaseURL, "/")
	if b == "" {
		b = "https://api.aftership.com"
	}
	return call(ctx, a.HTTP, "AfterShip", method, b+"/tracking/2026-07"+path, map[string]string{"as-api-key": a.Key}, in, out)
}

// Test implements Provider.
func (a *AfterShip) Test(ctx context.Context) (string, error) {
	if err := a.call(ctx, "GET", "/trackings?limit=1", nil, nil); err != nil {
		return "", err
	}
	return "Connected to AfterShip", nil
}

type parcelAS struct {
	ID          string `json:"id"`
	Number      string `json:"tracking_number"`
	Slug        string `json:"slug"`
	Tag         string `json:"tag"`
	CourierETA  any    `json:"courier_estimated_delivery_date"`
	AfterETA    any    `json:"aftership_estimated_delivery_date"`
	LatestETA   any    `json:"latest_estimated_delivery"`
	Checkpoints []struct {
		Time     string `json:"checkpoint_time"`
		Message  string `json:"message"`
		Location string `json:"location"`
		City     string `json:"city"`
		Country  string `json:"country_region_name"`
	} `json:"checkpoints"`
}

// Track implements Provider.
func (a *AfterShip) Track(ctx context.Context, parcels []Parcel) (map[string]Info, error) {
	out := map[string]Info{}
	var errs []string
	pause := a.Pause
	if pause == 0 {
		pause = 150 * time.Millisecond
	}
	for n, p := range parcels {
		if n > 0 {
			time.Sleep(pause)
		}
		x, err := a.one(ctx, p)
		if err != nil {
			if s := httpx.Status(err); s == http.StatusUnauthorized || s == http.StatusForbidden || s == http.StatusTooManyRequests || s == 0 {
				return out, err // every other parcel would fail too
			}
			errs = append(errs, p.Number+": "+err.Error())
			continue
		}
		i := x.info()
		i.Number = p.Number // AfterShip may normalize it
		out[p.Number] = i
	}
	return out, join(errs)
}

func (a *AfterShip) one(ctx context.Context, p Parcel) (parcelAS, error) {
	var r struct {
		Data parcelAS `json:"data"`
	}
	if p.ID != "" {
		err := a.call(ctx, "GET", "/trackings/"+url.PathEscape(p.ID), nil, &r)
		return r.Data, err
	}
	in := map[string]any{"tracking_number": p.Number, "order_id": p.Reference, "title": p.Reference}
	if p.PostalCode != "" {
		in["destination_postal_code"] = p.PostalCode
	}
	err := a.call(ctx, "POST", "/trackings", in, &r)
	var he *httpx.Error
	if !errors.As(err, &he) {
		return r.Data, err
	}
	var e struct {
		Meta struct {
			Code int `json:"code"`
		} `json:"meta"`
	}
	_ = json.Unmarshal(he.Body, &e)
	if e.Meta.Code != 4003 {
		return r.Data, err
	}
	// Already there (added by hand, or by an earlier call that timed out).
	var l struct {
		Data struct {
			Trackings []parcelAS `json:"trackings"`
		} `json:"data"`
	}
	if err := a.call(ctx, "GET", "/trackings?tracking_numbers="+url.QueryEscape(p.Number), nil, &l); err != nil {
		return r.Data, err
	}
	if len(l.Data.Trackings) == 0 {
		return r.Data, err
	}
	return l.Data.Trackings[0], nil
}

var statusAS = map[string]string{"Pending": Pending, "InfoReceived": InfoReceived, "InTransit": InTransit, "OutForDelivery": OutForDelivery, "AttemptFail": FailedAttempt,
	"Delivered": Delivered, "AvailableForPickup": Pickup, "Exception": Exception, "Expired": Expired}

// eta reads a day given as text or as an object with one of the usual names.
func eta(v ...any) string {
	for _, x := range v {
		if d := dayOf(httpx.Text(x)); d != "" {
			return d
		}
		for _, k := range []string{"estimated_delivery_date", "datetime", "estimated_delivery_date_max", "datetime_max"} {
			if d := dayOf(httpx.PathText(x, k)); d != "" {
				return d
			}
		}
	}
	return ""
}

func (x parcelAS) info() Info {
	i := Info{Number: x.Number, ID: x.ID, Status: statusAS[x.Tag], Carrier: x.Slug, ETA: eta(x.CourierETA, x.LatestETA, x.AfterETA)}
	if i.Status == "" {
		i.Status = Pending
	}
	for _, c := range x.Checkpoints {
		loc := c.Location
		if loc == "" {
			loc = strings.Trim(c.City+", "+c.Country, ", ")
		}
		i.Events = append(i.Events, orders.TrackEvent{Time: parseTime(c.Time), Text: c.Message, Location: loc})
	}
	return finish(i)
}

// Webhook implements Provider: header "aftership-hmac-sha256" = base64 HMAC-SHA256 of
// the body with the webhook secret.
func (a *AfterShip) Webhook(h http.Header, body []byte) ([]Info, error) {
	m := hmac.New(sha256.New, []byte(a.WebhookSecret))
	m.Write(body)
	if a.WebhookSecret == "" || !hmac.Equal([]byte(base64.StdEncoding.EncodeToString(m.Sum(nil))), []byte(h.Get("aftership-hmac-sha256"))) {
		return nil, ErrSignature
	}
	var e struct {
		Msg  *parcelAS `json:"msg"`
		Data *parcelAS `json:"data"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return nil, err
	}
	if e.Msg == nil {
		e.Msg = e.Data
	}
	if e.Msg == nil || e.Msg.Number == "" {
		return nil, nil // a test call
	}
	return []Info{e.Msg.info()}, nil
}
