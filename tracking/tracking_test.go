package tracking

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const info17 = `{"number":"LP1","track_info":{"latest_status":{"status":"InTransit"},"time_metrics":{"estimated_delivery_date":{"to":"2026-12-30T00:00:00Z"}},
 "tracking":{"providers":[{"provider":{"name":"bpost"},"events":[{"time_utc":"2026-12-20T10:00:00Z","description":"Arrived","location":"Brussels"}]}]}}}`

func Test17Track(t *testing.T) {
	var paths []string
	fail := false
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		paths = append(paths, p)
		switch {
		case r.Header.Get("17token") != "k":
			w.WriteHeader(401)
		case p == "register":
			io.WriteString(w, `{"code":0,"data":{"accepted":[{"number":"LP1"}],"rejected":[{"number":"LP2","error":{"code":-18019901,"message":"registered"}},{"number":"BAD","error":{"code":-18010012,"message":"format"}}]}}`)
		case fail:
			w.WriteHeader(500)
		default:
			io.WriteString(w, `{"code":0,"data":{"accepted":[`+info17+`],"rejected":[{"number":"LP2","error":{"code":-18019909,"message":"none"}}]}}`)
		}
	}))
	defer s.Close()
	x := &Track17{Key: "k", BaseURL: s.URL, Pause: time.Millisecond}
	parcels := []Parcel{{Number: "LP1"}, {Number: "LP2"}, {Number: "BAD"}}
	got, err := x.Track(context.Background(), parcels)
	if err == nil || !strings.Contains(err.Error(), "BAD") {
		t.Fatalf("err %v", err)
	}
	if i := got["LP1"]; i.Status != InTransit || i.ETA != "2026-12-30" || i.Carrier != "bpost" || len(i.Events) != 1 || i.ID == "" {
		t.Fatalf("%+v", i)
	}
	if got["LP2"].Status != Pending || len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	// Known parcels are not registered (paid) again; a failed read keeps the registration.
	paths = nil
	if _, err = x.Track(context.Background(), []Parcel{{Number: "LP1", ID: "LP1"}}); err != nil || strings.Join(paths, ",") != "gettrackinfo" {
		t.Fatalf("%v %v", err, paths)
	}
	fail = true
	if got, err = x.Track(context.Background(), parcels[:1]); err == nil || got["LP1"].ID == "" {
		t.Fatalf("%v %v", err, got)
	}
	body := `{"event":"TRACKING_UPDATED","data":` + info17 + `}`
	sum := sha256.Sum256([]byte(body + "/k"))
	if l, err := x.Webhook(http.Header{"Sign": {hex.EncodeToString(sum[:])}}, []byte(body)); err != nil || len(l) != 1 || l[0].Status != InTransit {
		t.Fatalf("%v %v", err, l)
	}
	if _, err := x.Webhook(http.Header{"Sign": {"00"}}, []byte(body)); !errors.Is(err, ErrSignature) {
		t.Fatal(err)
	}
}

func TestAfterShip(t *testing.T) {
	const p = `{"id":"t1","tracking_number":"A1","slug":"dhl","tag":"Delivered","checkpoints":[{"checkpoint_time":"2026-12-20T10:00:00+01:00","message":"Signed","city":"Gent"}]}`
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			w.WriteHeader(400)
			io.WriteString(w, `{"meta":{"code":4003,"message":"Tracking already exists."}}`)
			return
		}
		io.WriteString(w, `{"data":{"trackings":[`+p+`]}}`)
	}))
	defer s.Close()
	a := &AfterShip{Key: "k", WebhookSecret: "w", BaseURL: s.URL, Pause: time.Millisecond}
	got, err := a.Track(context.Background(), []Parcel{{Number: "A1"}})
	if i := got["A1"]; err != nil || i.Status != Delivered || i.ID != "t1" || len(i.Events) != 1 {
		t.Fatalf("%v %+v", err, got)
	}
	body := []byte(`{"msg":` + p + `}`)
	m := hmac.New(sha256.New, []byte("w"))
	m.Write(body)
	h := http.Header{}
	h.Set("aftership-hmac-sha256", base64.StdEncoding.EncodeToString(m.Sum(nil)))
	if l, err := a.Webhook(h, body); err != nil || len(l) != 1 {
		t.Fatalf("%v %v", err, l)
	}
	if _, err := (&AfterShip{Key: "k"}).Webhook(h, body); !errors.Is(err, ErrSignature) {
		t.Fatal("accepted without a secret")
	}
}
