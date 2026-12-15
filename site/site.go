// Package site serves a multilingual Hugo build: language redirect on "/",
// per-language 404 pages, cache headers and a few security headers.
package site

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Config for Handler.
type Config struct {
	Dir         string   // Hugo publishDir, e.g. "public"
	Languages   []string // language prefixes in the build, e.g. {"fr", "en"}
	DefaultLang string   // used for "/" when Accept-Language matches nothing; default Languages[0]
	// ImmutablePrefixes get a one-year cache (fingerprinted assets, uploads).
	// Default: /css/ /js/ /fonts/ /images/ /wp-content/
	ImmutablePrefixes []string
}

// Handler serves the static site.
func Handler(cfg Config) http.Handler {
	if cfg.DefaultLang == "" && len(cfg.Languages) > 0 {
		cfg.DefaultLang = cfg.Languages[0]
	}
	if cfg.ImmutablePrefixes == nil {
		cfg.ImmutablePrefixes = []string{"/css/", "/js/", "/fonts/", "/images/", "/shop/", "/wp-content/"}
	}
	fs := http.FileServer(http.Dir(cfg.Dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" && len(cfg.Languages) > 0 && !rootIndex(cfg.Dir) {
			http.Redirect(w, r, "/"+PreferredLanguage(r, cfg.Languages, cfg.DefaultLang)+"/", http.StatusFound)
			return
		}
		clean := path.Clean(r.URL.Path)
		p := filepath.Join(cfg.Dir, filepath.FromSlash(clean))
		st, err := os.Stat(p)
		if err == nil && st.IsDir() {
			_, err = os.Stat(filepath.Join(p, "index.html"))
		}
		if err != nil {
			NotFound(w, r, cfg)
			return
		}
		cache := "public, max-age=300"
		for _, pre := range cfg.ImmutablePrefixes {
			if strings.HasPrefix(clean, pre) {
				cache = "public, max-age=31536000, immutable"
			}
		}
		w.Header().Set("Cache-Control", cache)
		fs.ServeHTTP(w, r)
	})
}

// rootIndex reports whether the default language lives at the site root
// (defaultContentLanguageInSubdir = false): then "/" is served, not redirected.
func rootIndex(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		return false
	}
	// Hugo's language redirect page is tiny and has a refresh meta tag.
	low := strings.ToLower(string(b))
	return !(len(b) < 1024 && strings.Contains(low, "http-equiv") && strings.Contains(low, "refresh"))
}

// norwegian: browsers send nb, nn or no; sites use "no" or "nb".
var norwegian = map[string]bool{"no": true, "nb": true, "nn": true}

// PreferredLanguage picks the first Accept-Language entry the site has.
func PreferredLanguage(r *http.Request, langs []string, def string) string {
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		tag = strings.SplitN(tag, "-", 2)[0]
		for _, l := range langs {
			if tag == l || norwegian[tag] && norwegian[l] {
				return l
			}
		}
	}
	return def
}

// NotFound writes <dir>/<lang>/404.html (or <dir>/404.html) with status 404.
func NotFound(w http.ResponseWriter, r *http.Request, cfg Config) {
	lang := cfg.DefaultLang
	for _, l := range cfg.Languages {
		if strings.HasPrefix(r.URL.Path, "/"+l+"/") {
			lang = l
		}
	}
	for _, f := range []string{filepath.Join(cfg.Dir, lang, "404.html"), filepath.Join(cfg.Dir, "404.html")} {
		if b, err := os.ReadFile(f); err == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			w.Write(b)
			return
		}
	}
	http.NotFound(w, r)
}

// SecurityHeaders adds conservative headers to every response.
func SecurityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		h.ServeHTTP(w, r)
	})
}
