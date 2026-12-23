// Package webhooks sends order events to other systems (an ERP, a fulfilment
// service, Zapier/Make/n8n, a Discord or Slack relay…): an HTTP POST of JSON
// to each endpoint subscribed to the event, signed with the endpoint's secret.
//
//	POST <url>
//	Content-Type: application/json
//	Shop-Event: order.paid
//	Shop-Delivery: <id>
//	Shop-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256(secret, "<t>.<body>")>
//
//	{"id":"…","event":"order.paid","created":"…","data":{…order…}}
//
// A delivery is retried with backoff (1 min, 5 min, 30 min, 2 h, 6 h) until the
// endpoint answers 2xx. Deliveries are logged (last 500) for the admin panel.
package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/CyrilGendarme/go-shop/internal/jsonfile"
)

// Events sent by go-shop.
const (
	OrderCreated   = "order.created"   // checkout or API created the order (not paid yet)
	OrderPaid      = "order.paid"      // payment succeeded
	OrderUpdated   = "order.updated"   // any change made in the admin panel / API
	OrderStatus    = "order.status"    // status changed
	OrderShipped   = "order.shipped"   // a shipment (tracking) was added
	OrderRefunded  = "order.refunded"  // a refund was made
	OrderCanceled  = "order.canceled"  // canceled
	SupplierPlaced = "supplier.placed" // placed at a supplier (AliExpress…)
	SupplierFailed = "supplier.failed" // the supplier refused the order
	TrackingUpdated = "tracking.updated" // news about a parcel (17TRACK, AfterShip)
	StockLow       = "stock.low"       // a SKU reached its alert level
)

// AllEvents lists the events, for the admin panel.
var AllEvents = []string{OrderCreated, OrderPaid, OrderUpdated, OrderStatus, OrderShipped, OrderRefunded, OrderCanceled, SupplierPlaced, SupplierFailed, TrackingUpdated, StockLow}

// Endpoint receives events.
type Endpoint struct {
	ID      string    `json:"id"`
	URL     string    `json:"url"`
	Secret  string    `json:"secret"`
	Events  []string  `json:"events,omitempty"` // empty = all
	Active  bool      `json:"active"`
	Note    string    `json:"note,omitempty"`
	Created time.Time `json:"created"`
}

func (e Endpoint) wants(ev string) bool {
	if !e.Active {
		return false
	}
	if len(e.Events) == 0 {
		return true
	}
	for _, x := range e.Events {
		if x == ev || x == "*" || strings.HasSuffix(x, ".*") && strings.HasPrefix(ev, strings.TrimSuffix(x, "*")) {
			return true
		}
	}
	return false
}

// Delivery is one attempt log entry.
type Delivery struct {
	ID       string    `json:"id"`
	Endpoint string    `json:"endpoint"`
	URL      string    `json:"url"`
	Event    string    `json:"event"`
	Subject  string    `json:"subject,omitempty"` // order reference…
	Attempt  int       `json:"attempt"`
	Status   int       `json:"status"` // HTTP status, 0 = network error
	Error    string    `json:"error,omitempty"`
	OK       bool      `json:"ok"`
	Time     time.Time `json:"time"`
	Duration string    `json:"duration"`
}

type doc struct {
	Endpoints []Endpoint `json:"endpoints"`
	Log       []Delivery `json:"log,omitempty"`
}

// Dispatcher sends events. Endpoints from the environment (SHOP_WEBHOOKS) and the
// admin panel (stored in the file) are both used.
type Dispatcher struct {
	f      *jsonfile.File[doc]
	static []Endpoint
	client *http.Client
	log    *log.Logger
	wg     sync.WaitGroup
	// Backoff between attempts; the zero value uses the defaults.
	Backoff []time.Duration
}

// Open returns a dispatcher keeping its endpoints and log at path. env endpoints are
// "url|secret|event,event" separated by spaces or newlines (SHOP_WEBHOOKS).
func Open(path, env string, logger *log.Logger) *Dispatcher {
	if logger == nil {
		logger = log.Default()
	}
	d := &Dispatcher{f: jsonfile.New[doc](path), client: &http.Client{Timeout: 15 * time.Second}, log: logger,
		Backoff: []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}}
	for i, f := range strings.Fields(env) {
		p := strings.Split(f, "|")
		e := Endpoint{ID: "env" + strconv.Itoa(i+1), URL: p[0], Active: true, Note: "SHOP_WEBHOOKS"}
		if len(p) > 1 {
			e.Secret = p[1]
		}
		if len(p) > 2 && p[2] != "" {
			e.Events = strings.Split(p[2], ",")
		}
		d.static = append(d.static, e)
	}
	return d
}

// FromEnv opens the dispatcher with SHOP_WEBHOOKS.
func FromEnv(path string, logger *log.Logger) *Dispatcher {
	return Open(path, os.Getenv("SHOP_WEBHOOKS"), logger)
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Endpoints returns the configured endpoints (environment first). Secrets of the
// environment endpoints are masked.
func (d *Dispatcher) Endpoints() []Endpoint {
	doc, _ := d.f.Read()
	out := []Endpoint{}
	for _, e := range d.static {
		if e.Secret != "" {
			e.Secret = "••••"
		}
		out = append(out, e)
	}
	return append(out, doc.Endpoints...)
}

func (d *Dispatcher) all() []Endpoint {
	doc, _ := d.f.Read()
	return append(append([]Endpoint(nil), d.static...), doc.Endpoints...)
}

// Save creates (empty ID) or replaces an endpoint stored in the file.
func (d *Dispatcher) Save(e Endpoint) (Endpoint, error) {
	if !strings.HasPrefix(e.URL, "https://") && !strings.HasPrefix(e.URL, "http://") {
		return e, fmt.Errorf("url must start with https://")
	}
	if strings.HasPrefix(e.ID, "env") {
		return e, fmt.Errorf("endpoints from SHOP_WEBHOOKS are changed in the environment")
	}
	_, err := d.f.Update(func(doc *doc) error {
		if e.ID == "" {
			e.ID, e.Created = newID(), time.Now().UTC()
			if e.Secret == "" {
				e.Secret = "whsec_" + newID() + newID()
			}
			doc.Endpoints = append(doc.Endpoints, e)
			return nil
		}
		for i, x := range doc.Endpoints {
			if x.ID == e.ID {
				if e.Secret == "" {
					e.Secret = x.Secret
				}
				e.Created = x.Created
				doc.Endpoints[i] = e
				return nil
			}
		}
		return fmt.Errorf("unknown endpoint %s", e.ID)
	})
	return e, err
}

// Delete removes an endpoint stored in the file.
func (d *Dispatcher) Delete(id string) error {
	_, err := d.f.Update(func(doc *doc) error {
		for i, x := range doc.Endpoints {
			if x.ID == id {
				doc.Endpoints = append(doc.Endpoints[:i], doc.Endpoints[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("unknown endpoint %s", id)
	})
	return err
}

// Log returns the latest deliveries, newest first.
func (d *Dispatcher) Log(limit int) []Delivery {
	doc, _ := d.f.Read()
	out := []Delivery{}
	for i := len(doc.Log) - 1; i >= 0 && (limit == 0 || len(out) < limit); i-- {
		out = append(out, doc.Log[i])
	}
	return out
}

// Sign returns the Shop-Signature header value for body.
func Sign(secret string, t time.Time, body []byte) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts + "."))
	m.Write(body)
	return "t=" + ts + ",v1=" + hex.EncodeToString(m.Sum(nil))
}

// Verify checks a Shop-Signature header (for receivers written in Go).
func Verify(secret, header string, body []byte, tolerance time.Duration) bool {
	var ts, sig string
	for _, p := range strings.Split(header, ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok {
			switch k {
			case "t":
				ts = v
			case "v1":
				sig = v
			}
		}
	}
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || sig == "" {
		return false
	}
	t := time.Unix(n, 0)
	if tolerance > 0 && (time.Since(t) > tolerance || time.Until(t) > tolerance) {
		return false
	}
	want := Sign(secret, t, body)
	return hmac.Equal([]byte(want), []byte("t="+ts+",v1="+sig))
}

// Send queues event (with data as the payload) to every subscribed endpoint.
// subject identifies the object (order reference) in the log.
func (d *Dispatcher) Send(event, subject string, data any) {
	if d == nil {
		return
	}
	eps := d.all()
	var targets []Endpoint
	for _, e := range eps {
		if e.wants(event) {
			targets = append(targets, e)
		}
	}
	if len(targets) == 0 {
		return
	}
	id := newID()
	body, err := json.Marshal(map[string]any{"id": id, "event": event, "created": time.Now().UTC(), "data": data})
	if err != nil {
		d.log.Printf("webhooks: %s: %v", event, err)
		return
	}
	for _, e := range targets {
		d.wg.Add(1)
		go d.deliver(e, id, event, subject, body)
	}
}

// Test sends a "ping" event to one endpoint and waits for the result.
func (d *Dispatcher) Test(id string) Delivery {
	for _, e := range d.all() {
		if e.ID == id {
			body, _ := json.Marshal(map[string]any{"id": newID(), "event": "ping", "created": time.Now().UTC(), "data": map[string]string{"hello": "go-shop"}})
			return d.attempt(e, newID(), "ping", "", body, 1)
		}
	}
	return Delivery{Error: "unknown endpoint"}
}

// Wait blocks until the queued deliveries finished their first attempt or retries
// (tests, shutdown).
func (d *Dispatcher) Wait() { d.wg.Wait() }

func (d *Dispatcher) deliver(e Endpoint, id, event, subject string, body []byte) {
	defer d.wg.Done()
	for attempt := 1; ; attempt++ {
		if r := d.attempt(e, id, event, subject, body, attempt); r.OK {
			return
		}
		if attempt > len(d.Backoff) {
			d.log.Printf("webhooks: %s to %s failed after %d attempts", event, e.URL, attempt)
			return
		}
		time.Sleep(d.Backoff[attempt-1])
	}
}

func (d *Dispatcher) attempt(e Endpoint, id, event, subject string, body []byte, attempt int) Delivery {
	start := time.Now()
	r := Delivery{ID: id, Endpoint: e.ID, URL: e.URL, Event: event, Subject: subject, Attempt: attempt, Time: start.UTC()}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.URL, bytes.NewReader(body))
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "go-shop-webhooks/1")
		req.Header.Set("Shop-Event", event)
		req.Header.Set("Shop-Delivery", id)
		if e.Secret != "" {
			req.Header.Set("Shop-Signature", Sign(e.Secret, time.Now(), body))
		}
		var resp *http.Response
		resp, err = d.client.Do(req)
		if err == nil {
			r.Status = resp.StatusCode
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()
			r.OK = resp.StatusCode/100 == 2
			if !r.OK {
				r.Error = resp.Status
			}
		}
	}
	if err != nil {
		r.Error = err.Error()
	}
	r.Duration = time.Since(start).Round(time.Millisecond).String()
	_, _ = d.f.Update(func(doc *doc) error {
		doc.Log = append(doc.Log, r)
		if n := len(doc.Log); n > 500 {
			doc.Log = doc.Log[n-500:]
		}
		return nil
	})
	return r
}
