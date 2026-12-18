package shop

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CyrilGendarme/go-shop/orders"
)

func closedShop(t *testing.T, closed *bool) *Shop {
	dir := t.TempDir()
	for _, lang := range []string{"fr", "en"} {
		os.MkdirAll(filepath.Join(dir, lang, "cart"), 0o755)
		os.MkdirAll(filepath.Join(dir, lang, "tee"), 0o755)
		os.WriteFile(filepath.Join(dir, lang, "catalog.json"), []byte(`{"language":"`+lang+`","currency":"EUR","shop":{"name":"T"},
 "pages":{"cart":"https://shop.example/`+lang+`/cart/","payment":"https://shop.example/`+lang+`/checkout/payment/","soon":"https://shop.example/`+lang+`/soon/"},
 "texts":{"soon_button":"Soon `+lang+`","soon_note":"Note & more"},"products":{}}`), 0o644)
		os.WriteFile(filepath.Join(dir, lang, "cart", "index.html"), []byte("<html><head></head><body>cart</body></html>"), 0o644)
		os.WriteFile(filepath.Join(dir, lang, "tee", "index.html"), []byte("<html><head><title>x</title></head><body><form data-add-to-cart></form></body></html>"), 0o644)
	}
	s, err := New(Config{Dir: dir, DataDir: t.TempDir(), Languages: []string{"fr", "en"}, Orders: orders.NewMemStore(),
		Logger: log.New(io.Discard, "", 0), Closed: closed, SiteDir: "-", AdminPath: "-"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set("If-Modified-Since", "Mon, 01 Jan 2099 00:00:00 GMT")
	h.ServeHTTP(w, r)
	return w
}

func TestClosedShop(t *testing.T) {
	s := closedShop(t, nil) // no payment keys: closed
	if !s.Closed() {
		t.Fatal("shop without payments should be closed")
	}
	for path, want := range map[string]string{"/en/cart/": "/en/soon/", "/fr/cart": "/fr/soon/", "/fr/checkout/payment/": "/fr/soon/"} {
		w := get(s.Handler, path)
		if w.Code != http.StatusFound || w.Header().Get("Location") != want {
			t.Errorf("%s: %d %q, want redirect to %s", path, w.Code, w.Header().Get("Location"), want)
		}
	}
	w := get(s.Handler, "/en/tee/")
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `<script src="/api/shop/closed.js" defer data-label="Soon en" data-note="Note &amp; more"></script></head>`) {
		t.Errorf("product page: %d %s", w.Code, body)
	}
	if code, _ := call(t, s.Handler, "POST", "/api/shop/checkout", `{}`); code != http.StatusServiceUnavailable {
		t.Errorf("checkout while closed: %d", code)
	}
	if code, out := call(t, s.Handler, "GET", "/api/shop/status", ""); code != 200 || out["open"] != false {
		t.Errorf("status: %d %v", code, out)
	}
	if w := get(s.Handler, "/api/shop/closed.js"); w.Code != 200 || !strings.Contains(w.Body.String(), "data-shop-closed") {
		t.Errorf("closed.js: %d", w.Code)
	}
}

func TestOpenShopUntouched(t *testing.T) {
	open := false
	s := closedShop(t, &open)
	if w := get(s.Handler, "/en/cart/"); w.Code == http.StatusFound {
		t.Errorf("open shop redirected the cart")
	}
	r := httptest.NewRequest("GET", "/en/tee/", nil)
	w := httptest.NewRecorder()
	s.Handler.ServeHTTP(w, r)
	if strings.Contains(w.Body.String(), "closed.js") {
		t.Error("open shop got the closed script")
	}
}
