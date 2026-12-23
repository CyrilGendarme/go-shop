package shop

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/CyrilGendarme/go-shop/aliexpress"
	"github.com/CyrilGendarme/go-shop/connections"
	"github.com/CyrilGendarme/go-shop/internal/httpx"
	"github.com/CyrilGendarme/go-shop/orders"
	"github.com/CyrilGendarme/go-shop/supplier"
	"github.com/CyrilGendarme/go-shop/tracking"
	"github.com/CyrilGendarme/go-shop/webhooks"
)

// The API connections set in the admin panel (Suppliers): AliExpress, print on demand,
// custom APIs and parcel tracking. They can change while the server runs, and come on
// top of the suppliers of Config.Suppliers and the environment. See README "Connections".

type connState struct {
	store *connections.Store

	mu        sync.RWMutex
	suppliers map[string]supplier.Supplier
	ae        *aliexpress.Client
	trackers  []tracker

	trackMu sync.Mutex // one tracking run at a time: a parcel is registered once
	orderMu sync.Mutex
	busy    map[string]*orderLock
}

type tracker struct {
	tracking.Provider
	notify bool // email the customer on delivery
}

type orderLock struct {
	mu sync.Mutex
	n  int
}

// lockOrder serializes the supplier work on one order, so two callers (payment, the
// panel, a webhook, the sync loop) never place or update it at the same time.
func (c *connState) lockOrder(ref string) (unlock func()) {
	c.orderMu.Lock()
	if c.busy == nil {
		c.busy = map[string]*orderLock{}
	}
	l := c.busy[ref]
	if l == nil {
		l = &orderLock{}
		c.busy[ref] = l
	}
	l.n++
	c.orderMu.Unlock()
	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		c.orderMu.Lock()
		if l.n--; l.n == 0 {
			delete(c.busy, ref)
		}
		c.orderMu.Unlock()
	}
}

func (s *Shop) setupConnections() error {
	s.conns.store = connections.Open(filepath.Join(s.dataDir, "connections.json"))
	return s.loadConnections()
}

func (s *Shop) aliexpressTokenFile() string { return filepath.Join(s.dataDir, "aliexpress-token.json") }

// loadConnections builds the clients of the enabled connections.
func (s *Shop) loadConnections() error {
	list, err := s.conns.store.List()
	if err != nil {
		return fmt.Errorf("connections: %w", err)
	}
	sup := map[string]supplier.Supplier{}
	var ae *aliexpress.Client
	var tr []tracker
	for _, c := range list {
		if c.Kind == "aliexpress" {
			// The client exists even when off, to connect the account first.
			ae = aliexpress.New(c.Get("app_key"), c.Get("app_secret"), s.aliexpressTokenFile())
			if u := os.Getenv("ALIEXPRESS_BASE_URL"); u != "" {
				ae.BaseURL = strings.TrimRight(u, "/")
			}
		}
		if !c.Enabled {
			continue
		}
		if c.Kind == "aliexpress" {
			x := supplier.NewAliExpress(ae)
			x.TryToPay, x.PayCurrency, x.Memo, x.ShipTo = c.On("auto_submit"), c.Get("currency"), c.Get("memo"), strings.ToUpper(c.Get("country"))
			sup[c.ID] = x
		} else if x := c.Supplier(); x != nil {
			sup[c.ID] = x
		} else if t := c.Tracker(); t != nil {
			tr = append(tr, tracker{t, c.On("notify")})
		}
	}
	s.conns.mu.Lock()
	s.conns.suppliers, s.conns.ae, s.conns.trackers = sup, ae, tr
	s.conns.mu.Unlock()
	return nil
}

// supplierNamed returns a supplier by connection id. A connection of the admin panel
// wins over the environment, also to turn it off.
func (s *Shop) supplierNamed(name string) (supplier.Supplier, bool) {
	s.conns.mu.RLock()
	x, ok := s.conns.suppliers[name]
	s.conns.mu.RUnlock()
	if ok {
		return x, true
	}
	if _, set := s.conns.store.Get(name); set {
		return nil, false
	}
	x, ok = s.suppliers[name]
	return x, ok
}

func (s *Shop) supplierNames() []string {
	seen := map[string]bool{}
	s.conns.mu.RLock()
	for n := range s.conns.suppliers {
		seen[n] = true
	}
	s.conns.mu.RUnlock()
	for n := range s.suppliers {
		if _, ok := s.supplierNamed(n); ok {
			seen[n] = true
		}
	}
	return sortedKeys(seen)
}

// aliExpress is the AliExpress client in use, or nil.
func (s *Shop) aliExpress() *aliexpress.Client {
	s.conns.mu.RLock()
	defer s.conns.mu.RUnlock()
	if s.conns.ae != nil {
		return s.conns.ae
	}
	return s.AliExpress
}

func (s *Shop) trackers() []tracker {
	s.conns.mu.RLock()
	defer s.conns.mu.RUnlock()
	return s.conns.trackers
}

// ---- supplier orders ----

// SyncSuppliers refreshes open supplier orders: tracking numbers become shipments
// (the customer gets the "shipped" email), finished orders become delivered.
func (s *Shop) SyncSuppliers(ctx context.Context) (int, error) {
	list, err := s.Orders.List(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, o := range list {
		if len(o.Supplier) == 0 || o.Status == orders.Delivered {
			continue
		}
		changed, err := s.syncOrder(ctx, o.Reference)
		if err != nil {
			s.log.Printf("shop: supplier sync %s: %v", o.Reference, err)
		}
		if changed {
			n++
		}
	}
	return n, nil
}

// followFor is how long an order is checked at its supplier: some never report the
// delivery.
const followFor = 120 * 24 * time.Hour

func (s *Shop) syncOrder(ctx context.Context, ref string) (bool, error) {
	return s.updateSupplierOrders(ctx, ref, func(so orders.SupplierOrder) (orders.SupplierOrder, error) {
		sp, ok := s.supplierNamed(so.Supplier)
		if !ok || len(so.OrderIDs) == 0 || time.Since(so.Created) > followFor {
			return so, nil
		}
		return sp.Refresh(ctx, so)
	})
}

// updateSupplierOrders passes the open supplier orders of an order through refresh and
// does what follows from a change: shipments, status, emails, webhooks.
func (s *Shop) updateSupplierOrders(ctx context.Context, ref string, refresh func(orders.SupplierOrder) (orders.SupplierOrder, error)) (bool, error) {
	defer s.conns.lockOrder(ref)()
	o, err := s.Orders.Get(ctx, ref)
	if err != nil {
		return false, err
	}
	if !o.Status.IsPaid() {
		return false, nil
	}
	var updated, lost []orders.SupplierOrder
	var errs []error
	changed := false
	for _, so := range o.Supplier {
		if !supplier.Open(so) {
			updated = append(updated, so)
			continue
		}
		n, err := refresh(so)
		if err != nil {
			// The other suppliers of the order still get their turn.
			errs = append(errs, err)
			updated = append(updated, so)
			continue
		}
		if n.Status != so.Status || n.TrackingNumber != so.TrackingNumber || n.Error != so.Error || n.CostCents != so.CostCents || scans(n) != scans(so) {
			changed = true
		}
		if n.Status != so.Status && (n.Status == supplier.Failed || n.Status == supplier.Canceled) {
			lost = append(lost, n)
		}
		if len(n.Parcels) == 0 && n.TrackingNumber != "" { // a supplier of Config.Suppliers
			n.Parcels = []orders.Parcel{{Carrier: n.Carrier, Number: n.TrackingNumber}}
		}
		updated = append(updated, n)
	}
	if !changed {
		return false, errors.Join(errs...)
	}
	var newShipments []orders.Shipment
	o, err = s.Orders.Update(ctx, ref, func(o *orders.Order) error {
		o.Supplier = updated
		allShipped, allDelivered := len(updated) > 0, len(updated) > 0
		for _, so := range updated {
			for _, p := range so.Parcels {
				if i := shipmentIndex(o, p.Number); i >= 0 {
					if o.Shipments[i].TrackedBy == "" && len(p.Events) > 0 {
						o.Shipments[i].Events = p.Events
					}
					continue
				}
				sh := orders.Shipment{ID: orders.NewToken()[:8], Carrier: p.Carrier, TrackingNumber: p.Number, TrackingURL: p.URL,
					SKUs: so.SKUs, Supplier: so.Supplier, Events: p.Events, Created: time.Now().UTC()}
				if !strings.HasPrefix(sh.TrackingURL, "https://") && !strings.HasPrefix(sh.TrackingURL, "http://") {
					sh.TrackingURL = TrackingURL(p.Carrier, p.Number)
				}
				o.Shipments = append(o.Shipments, sh)
				newShipments = append(newShipments, sh)
			}
			allShipped = allShipped && (so.Status == supplier.Shipped || so.Status == supplier.Delivered)
			allDelivered = allDelivered && so.Status == supplier.Delivered
		}
		for _, so := range lost {
			o.AddNote("system", strings.TrimSpace(fmt.Sprintf("%s order %s is %s. %s", so.Supplier, strings.Join(so.OrderIDs, ", "), so.Status, so.Error)))
		}
		switch {
		case allDelivered && o.Status != orders.Delivered && mappedAll(s, o):
			o.DeliveredAt = time.Now().UTC()
			o.SetStatus(orders.Delivered, "delivered (supplier)")
		case allShipped && o.Status != orders.Shipped && o.Status != orders.Delivered && mappedAll(s, o):
			o.SetStatus(orders.Shipped, "shipped by the supplier")
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	for i := range newShipments {
		sh := newShipments[i]
		s.sendStatusMail(o, mailShipped, &sh)
		s.Webhooks.Send(webhooks.OrderShipped, o.Reference, map[string]any{"order": s.apiOrder(o), "shipment": sh})
	}
	for _, so := range lost {
		s.Webhooks.Send(webhooks.SupplierFailed, ref, map[string]any{"order": s.apiOrder(o), "supplier_order": so})
		s.adminMail("Supplier order "+so.Status+": "+ref, fmt.Sprintf("The %s order %s for %s is %s.\n\n%s\n\nThe items are not on their way: open the order in the admin panel.", so.Supplier, strings.Join(so.OrderIDs, ", "), ref, so.Status, so.Error))
	}
	if len(newShipments) > 0 {
		s.trackSoon(ref)
	}
	return true, errors.Join(errs...)
}

func scans(so orders.SupplierOrder) int {
	n := 0
	for _, p := range so.Parcels {
		n += len(p.Events)
	}
	return n
}

// shipmentIndex finds the shipment with a tracking number (older orders keep several
// numbers in one shipment), or -1.
func shipmentIndex(o *orders.Order, number string) int {
	for i, sh := range o.Shipments {
		for _, n := range strings.Split(sh.TrackingNumber, ",") {
			if plainNumber(n) == plainNumber(number) {
				return i
			}
		}
	}
	return -1
}

func plainNumber(n string) string {
	return strings.ToUpper(strings.Join(strings.Fields(n), ""))
}

// ---- parcel tracking ----

const trackFor = 90 * 24 * time.Hour

func trackable(o *orders.Order, sh orders.Shipment) bool {
	return o.Status.IsPaid() && o.Status != orders.Delivered && sh.TrackingNumber != "" && !strings.Contains(sh.TrackingNumber, ",") &&
		sh.Status != tracking.Delivered && time.Since(sh.Created) < trackFor
}

// SyncTracking asks the tracking service about every parcel on its way.
func (s *Shop) SyncTracking(ctx context.Context) (int, error) {
	list, err := s.Orders.List(ctx)
	if err != nil {
		return 0, err
	}
	return s.trackOrders(ctx, list)
}

// trackSoon registers the new parcels of an order at the tracking service.
func (s *Shop) trackSoon(ref string) {
	if len(s.trackers()) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if o, err := s.Orders.Get(ctx, ref); err == nil {
			if _, err := s.trackOrders(ctx, []*orders.Order{o}); err != nil {
				s.log.Printf("shop: tracking %s: %v", ref, err)
			}
		}
	}()
}

func (s *Shop) trackOrders(ctx context.Context, list []*orders.Order) (int, error) {
	trs := s.trackers()
	if len(trs) == 0 {
		return 0, nil
	}
	s.conns.trackMu.Lock()
	defer s.conns.trackMu.Unlock()
	parcels := make([][]tracking.Parcel, len(trs))
	refs := map[string][]string{} // number → orders
	for _, o := range list {
		if len(o.Shipments) == 0 || !o.Status.IsPaid() || o.Status == orders.Delivered {
			continue
		}
		// Read again under the lock: another run may just have registered it.
		o, err := s.Orders.Get(ctx, o.Reference)
		if err != nil {
			continue
		}
		for _, sh := range o.Shipments {
			if !trackable(o, sh) {
				continue
			}
			t, id := 0, ""
			for i := range trs {
				if trs[i].Name() == sh.TrackedBy {
					t, id = i, sh.TrackedID
				}
			}
			n := plainNumber(sh.TrackingNumber)
			if len(refs[n]) == 0 {
				parcels[t] = append(parcels[t], tracking.Parcel{Number: n, ID: id, Reference: o.Reference, Country: o.Shipping.Country, PostalCode: o.Shipping.PostalCode})
			}
			refs[n] = append(refs[n], o.Reference)
		}
	}
	changed := 0
	var errs []error
	for i, t := range trs {
		if len(parcels[i]) == 0 {
			continue
		}
		infos, err := t.Track(ctx, parcels[i])
		if err != nil {
			errs = append(errs, err)
		}
		for n, info := range infos {
			done := map[string]bool{}
			for _, ref := range refs[plainNumber(n)] {
				if done[ref] {
					continue
				}
				done[ref] = true
				ok, err := s.applyTracking(ctx, ref, t, info)
				if err != nil {
					errs = append(errs, err)
				}
				if ok {
					changed++
				}
			}
		}
	}
	return changed, errors.Join(errs...)
}

// applyTracking stores what the service knows about a parcel. When every parcel of a
// complete order arrived, the order becomes delivered.
func (s *Shop) applyTracking(ctx context.Context, ref string, t tracker, info tracking.Info) (bool, error) {
	var sh orders.Shipment
	changed, arrived := false, false
	o, err := s.Orders.Update(ctx, ref, func(o *orders.Order) error {
		i := shipmentIndex(o, info.Number)
		if i < 0 {
			return nil
		}
		x := &o.Shipments[i]
		if x.Status == tracking.Delivered && info.Status != tracking.Delivered {
			return nil // a late or repeated call
		}
		changed = x.Status != info.Status || x.ETA != info.ETA || len(x.Events) < len(info.Events)
		x.TrackedBy, x.Status, x.ETA, x.Checked = t.Name(), info.Status, info.ETA, time.Now().UTC()
		if info.ID != "" {
			x.TrackedID = info.ID
		}
		if len(info.Events) > 0 {
			x.Events = info.Events
		}
		if x.Carrier == "" {
			x.Carrier = info.Carrier
		}
		sh = *x
		arrived = (o.Status == orders.Paid || o.Status == orders.Processing || o.Status == orders.Shipped) && allArrived(o)
		return nil
	})
	if err != nil || !changed {
		return false, err
	}
	s.Webhooks.Send(webhooks.TrackingUpdated, ref, map[string]any{"order": s.apiOrder(o), "shipment": sh})
	if arrived {
		_, err = s.SetStatus(ctx, ref, orders.Delivered, "delivered ("+t.Name()+")", t.notify, "")
	}
	return true, err
}

// allArrived: every parcel is delivered and the parcels hold the whole order.
func allArrived(o *orders.Order) bool {
	have := map[string]bool{}
	all := false
	for _, sh := range o.Shipments {
		if sh.Status != tracking.Delivered {
			return false
		}
		all = all || len(sh.SKUs) == 0
		for _, k := range sh.SKUs {
			have[k] = true
		}
	}
	for _, l := range o.Lines {
		all = all || have[l.SKU]
		if !have[l.SKU] && !all {
			return false
		}
	}
	return all
}

// ---- webhooks of the services ----

// hookKey protects the webhook address of a connection: some services do not sign.
func (s *Shop) hookKey(id string) string {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte("hook:" + id))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

func (s *Shop) hookURL(id string) string {
	return strings.TrimRight(s.Catalog.Info().URL, "/") + s.cfg.APIPrefix + "/hooks/" + url.PathEscape(id) + "?key=" + s.hookKey(id)
}

// handleHook: POST <prefix>/hooks/<connection>?key=…
func (s *Shop) handleHook(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, s.cfg.APIPrefix+"/hooks/")
	c, ok := s.conns.store.Get(id)
	if !ok || !c.Enabled || !eq(r.URL.Query().Get("key"), s.hookKey(id)) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true}) // address check
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "too large")
		return
	}
	for _, t := range s.trackers() {
		if t.Name() != c.Kind {
			continue
		}
		infos, err := t.Webhook(r.Header, body)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, tracking.ErrSignature) {
				code = http.StatusUnauthorized
			}
			writeErr(w, code, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		go s.trackingHook(t, infos)
		return
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	go s.supplierHook(c, v)
}

func (s *Shop) trackingHook(t tracker, infos []tracking.Info) {
	ctx := context.Background()
	list, err := s.Orders.List(ctx)
	if err != nil {
		return
	}
	for _, info := range infos {
		for _, o := range list {
			if i := shipmentIndex(o, info.Number); i >= 0 && trackable(o, o.Shipments[i]) {
				if _, err := s.applyTracking(ctx, o.Reference, t, info); err != nil {
					s.log.Printf("shop: tracking webhook %s: %v", o.Reference, err)
				}
			}
		}
	}
}

// supplierHook: a call from Printful, Printify or Gelato only says which order to look
// at again (its content is not trusted); a custom API's call carries the news itself.
func (s *Shop) supplierHook(c connections.Connection, body any) {
	ctx := context.Background()
	list, err := s.Orders.List(ctx)
	if err != nil {
		return
	}
	named := map[string]bool{}
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		switch x := v.(type) {
		case map[string]any:
			for _, e := range x {
				walk(e, depth+1)
			}
		case []any:
			for _, e := range x {
				walk(e, depth+1)
			}
		default:
			if t := httpx.Text(x); t != "" && len(t) < 100 && depth < 12 {
				named[t] = true
			}
		}
	}
	walk(body, 0)
	for _, o := range list {
		for _, so := range o.Supplier {
			if so.Supplier != c.ID || len(so.OrderIDs) == 0 || !supplier.Open(so) {
				continue
			}
			var err error
			if c.Kind == "custom" {
				id, ref, apply := c.Custom().Webhook(body)
				target := so.OrderIDs[0]
				if target != id && ref != o.Reference && id != o.Reference {
					continue
				}
				_, err = s.updateSupplierOrders(ctx, o.Reference, func(x orders.SupplierOrder) (orders.SupplierOrder, error) {
					if x.Supplier != c.ID || len(x.OrderIDs) == 0 || x.OrderIDs[0] != target {
						return x, nil
					}
					return apply(x), nil
				})
			} else if named[so.OrderIDs[0]] {
				_, err = s.syncOrder(ctx, o.Reference)
			}
			if err != nil {
				s.log.Printf("shop: %s webhook %s: %v", c.ID, o.Reference, err)
			}
		}
	}
}

// ---- admin API: <prefix>/admin/suppliers/connections/… ----

func (s *Shop) manageConnections(w http.ResponseWriter, r *http.Request, parts []string) {
	m, ctx := r.Method, r.Context()
	if len(parts) == 0 {
		if m == http.MethodPost {
			s.saveConnection(w, r)
			return
		}
		list, err := s.conns.store.List()
		if err != nil {
			fail(w, err)
			return
		}
		out := []connections.Public{}
		for _, c := range list {
			out = append(out, c.Public())
		}
		var fromEnv []string
		for n := range s.suppliers {
			if _, set := s.conns.store.Get(n); !set {
				fromEnv = append(fromEnv, n)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"kinds": connections.Kinds, "connections": out, "server": fromEnv})
		return
	}
	id := parts[0]
	c, set := s.conns.store.Get(id)
	sp, live := s.supplierNamed(id)
	if !set && !live {
		writeErr(w, http.StatusNotFound, "unknown connection "+id)
		return
	}
	action := strings.Join(parts[1:], "/")
	// A connection that is off can still be tested and browsed.
	if !live && set {
		if sp = c.Supplier(); sp == nil && c.Kind == "aliexpress" {
			x := supplier.NewAliExpress(s.aliExpress())
			x.PayCurrency, x.ShipTo = c.Get("currency"), strings.ToUpper(c.Get("country"))
			sp = x
		}
	}
	upstream := func(err error) { writeErr(w, http.StatusBadGateway, err.Error()) }
	switch {
	case action == "" && m == http.MethodDelete && set:
		maps, _ := s.Mappings.List()
		n := 0
		for _, x := range maps {
			if x.Supplier == id {
				n++
			}
		}
		if n > 0 {
			writeErr(w, http.StatusConflict, fmt.Sprintf("%d products are linked to %s: remove these links first, or turn the connection off", n, c.Name))
			return
		}
		if err := s.conns.store.Delete(id); err != nil {
			fail(w, err)
			return
		}
		if c.Kind == "aliexpress" {
			if ae := s.aliExpress(); ae != nil {
				_ = ae.Disconnect()
			}
		}
		if err := s.loadConnections(); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "suppliers": s.supplierNames()})
	case action == "test" && m == http.MethodPost:
		var t supplier.Tester
		if x := c.Tracker(); x != nil {
			t = x
		} else if x := c.Rates(); x != nil {
			t = x
		} else if x, ok := sp.(supplier.Tester); ok {
			t = x
		}
		if t == nil {
			writeErr(w, http.StatusNotFound, "nothing to test")
			return
		}
		msg, err := t.Test(ctx)
		if err != nil {
			upstream(err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": msg})
	case action == "webhook" && m == http.MethodPost && set:
		// POST: the address holds a key, for shop admins only (the hub lets viewers GET).
		writeJSON(w, http.StatusOK, map[string]string{"url": s.hookURL(id)})
	case strings.HasPrefix(action, "products") && m == http.MethodGet:
		cat, ok := sp.(supplier.Cataloger)
		if !ok {
			writeErr(w, http.StatusNotFound, "this service has no product list: type the product id")
			return
		}
		q := r.URL.Query()
		if pid := q.Get("id"); pid != "" {
			if c.Kind == "aliexpress" || id == "aliexpress" {
				pid = aliexpressID(pid)
			}
			p, err := cat.Product(ctx, pid)
			if err != nil {
				upstream(err)
				return
			}
			writeJSON(w, http.StatusOK, p)
			return
		}
		page, _ := strconv.Atoi(q.Get("page"))
		if page < 1 {
			page = 1
		}
		list, more, err := cat.Products(ctx, q.Get("q"), page)
		if err != nil {
			upstream(err)
			return
		}
		if list == nil {
			list = []supplier.Product{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"products": list, "more": more, "page": page})
	case action == "freight" && m == http.MethodGet && s.aliExpress() != nil && id == "aliexpress":
		q := r.URL.Query()
		list, err := s.aliExpress().Freight(ctx, aliexpressID(q.Get("product")), q.Get("sku"), 1, firstNonEmpty(strings.ToUpper(q.Get("country")), "BE"), firstNonEmpty(q.Get("currency"), "USD"))
		if err != nil {
			upstream(err)
			return
		}
		if list == nil {
			list = []aliexpress.Delivery{}
		}
		writeJSON(w, http.StatusOK, list)
	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}

func (s *Shop) saveConnection(w http.ResponseWriter, r *http.Request) {
	var in connections.Connection
	if !readJSON(w, r, &in) {
		return
	}
	old, _ := s.conns.store.Get(in.ID)
	c, err := s.conns.store.Save(in)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.loadConnections(); err != nil {
		fail(w, err)
		return
	}
	if c.Kind == "aliexpress" && old.ID != "" && old.Get("app_key") != c.Get("app_key") {
		_ = s.aliExpress().Disconnect() // the account was connected through the other app
	}
	writeJSON(w, http.StatusOK, map[string]any{"connection": c.Public(), "suppliers": s.supplierNames()})
}

// saveMapping checks a link before storing it: at a print-on-demand service a link is
// one exact size and colour, so it cannot stand for every variant of a product.
func (s *Shop) saveMapping(x supplier.Mapping) error {
	kind := x.Supplier
	if c, ok := s.conns.store.Get(x.Supplier); ok {
		kind = c.Kind
	}
	if kind == "printful" || kind == "printify" || kind == "gelato" {
		if p, ok := s.Catalog.Products("")[x.SKU]; ok && len(p.Options) > 0 {
			return fmt.Errorf("%s has variants: link each one, or every size would be printed the same", x.SKU)
		}
		if kind != "gelato" && x.SKUAttr == "" {
			return fmt.Errorf("%s: choose the variant at %s", x.SKU, kind)
		}
	}
	return s.Mappings.Save(x)
}
