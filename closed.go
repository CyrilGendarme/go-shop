package shop

import (
	"bytes"
	_ "embed"
	"html"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
)

// Shop closed mode: while no payment provider is configured (no STRIPE_* /
// PAYPAL_* keys), or SHOP_CLOSED=1, the site stays online as a catalog:
//   - the cart, delivery and payment pages redirect to the "soon" page
//     (go-shop page key "soon", "Shop coming soon");
//   - every HTML page gets /api/shop/closed.js, which disables the add-to-cart
//     buttons (go-shop's [data-shop-add] and sites' own [data-add-to-cart] forms);
//   - the checkout API refuses new orders.
// SHOP_CLOSED=0 keeps the shop open even without payments (tests).

//go:embed closed.js
var closedJS []byte

// closedPages are the pages that redirect while the shop is closed.
var closedPages = []string{"cart", "delivery", "payment"}

// Closed reports whether the shop is in "coming soon" mode.
func (s *Shop) Closed() bool { return s.closed }

func closedFromEnv(payments bool, forced *bool) bool {
	if forced != nil {
		return *forced
	}
	if v := os.Getenv("SHOP_CLOSED"); v != "" {
		b, err := strconv.ParseBool(v)
		if err == nil {
			return b
		}
	}
	return !payments
}

// handleStatus answers GET {api}/status: {"open":true|false}.
func (s *Shop) handleStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"open": !s.closed, "payments": s.Payments})
}

func (s *Shop) handleClosedJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Write(closedJS)
}

// pagePath is the path of an absolute or relative page URL from catalog.json.
func pagePath(u string) string {
	if u == "" {
		return ""
	}
	p, err := url.Parse(u)
	if err != nil || p.Path == "" {
		return ""
	}
	return strings.TrimSuffix(p.Path, "/") + "/"
}

// langOf returns the site language of a request path (default language otherwise).
func (s *Shop) langOf(p string) string {
	for _, l := range s.cfg.Languages {
		if p == "/"+l || strings.HasPrefix(p, "/"+l+"/") {
			return l
		}
	}
	if len(s.cfg.Languages) > 0 {
		if s.cfg.DefaultLang != "" {
			return s.cfg.DefaultLang
		}
		return s.cfg.Languages[0]
	}
	return ""
}

// soonURL is the "coming soon" page of lang, else its shop page, else "/".
func (s *Shop) soonURL(lang string) string {
	f := s.Catalog.File(lang)
	for _, k := range []string{"soon", "shop"} {
		if p := pagePath(f.Pages[k]); p != "" {
			return p
		}
	}
	return "/"
}

// closedRedirect finds the "soon" page for a request to the cart, delivery or
// payment page of any language.
func (s *Shop) closedRedirect(p string) (string, bool) {
	p = strings.TrimSuffix(p, "index.html")
	p = strings.TrimSuffix(p, "/") + "/"
	for _, lang := range s.Catalog.Languages() {
		f := s.Catalog.File(lang)
		for _, k := range closedPages {
			if pp := pagePath(f.Pages[k]); pp != "" && pp != "/" && pp == p {
				target := s.soonURL(lang)
				return target, target != p
			}
		}
	}
	return "", false
}

// closedSite wraps the static site while the shop is closed.
func (s *Shop) closedSite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.closed || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			next.ServeHTTP(w, r)
			return
		}
		clean := path.Clean("/" + r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/") && clean != "/" {
			clean += "/"
		}
		if target, ok := s.closedRedirect(clean); ok {
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		ext := path.Ext(clean)
		if ext != "" && ext != ".html" && ext != ".htm" {
			next.ServeHTTP(w, r)
			return
		}
		// HTML: serve it whole (no 304 / ranges) and add the closed-mode script.
		r2 := r.Clone(r.Context())
		for _, h := range []string{"If-Modified-Since", "If-None-Match", "Range", "If-Range"} {
			r2.Header.Del(h)
		}
		bw := &bufferedWriter{header: http.Header{}, code: http.StatusOK}
		next.ServeHTTP(bw, r2)
		body := bw.buf.Bytes()
		for k, v := range bw.header {
			w.Header()[k] = v
		}
		if strings.HasPrefix(bw.header.Get("Content-Type"), "text/html") && bw.header.Get("Content-Encoding") == "" {
			body = s.injectClosed(body, s.langOf(clean))
			w.Header().Del("Content-Length")
			w.Header().Del("Last-Modified")
			w.Header().Del("ETag")
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.WriteHeader(bw.code)
		if r.Method != http.MethodHead {
			w.Write(body)
		}
	})
}

// injectClosed adds <script src="{api}/closed.js"> before </head>.
func (s *Shop) injectClosed(body []byte, lang string) []byte {
	i := bytes.Index(body, []byte("</head>"))
	if i < 0 {
		i = bytes.Index(body, []byte("</HEAD>"))
	}
	if i < 0 {
		return body
	}
	f := s.Catalog.File(lang)
	label := f.Texts["soon_button"]
	if label == "" {
		label = "Coming soon"
	}
	tag := `<script src="` + html.EscapeString(s.cfg.APIPrefix+"/closed.js") + `" defer` +
		` data-label="` + html.EscapeString(label) + `"` +
		` data-note="` + html.EscapeString(f.Texts["soon_note"]) + `"></script>`
	out := make([]byte, 0, len(body)+len(tag))
	out = append(out, body[:i]...)
	out = append(out, tag...)
	return append(out, body[i:]...)
}

type bufferedWriter struct {
	header http.Header
	code   int
	buf    bytes.Buffer
	wrote  bool
}

func (b *bufferedWriter) Header() http.Header { return b.header }
func (b *bufferedWriter) WriteHeader(c int) {
	if !b.wrote {
		b.code, b.wrote = c, true
	}
}
func (b *bufferedWriter) Write(p []byte) (int, error) {
	b.wrote = true
	return b.buf.Write(p)
}
