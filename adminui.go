package shop

import (
	"embed"
	"html"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed adminui
var adminFiles embed.FS

// adminUI serves the admin panel (a static single page calling the admin API).
func (s *Shop) adminUI() http.Handler {
	sub, _ := fs.Sub(adminFiles, "adminui")
	files := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' https: data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'")
		if r.URL.Path == "" || r.URL.Path == "/" || r.URL.Path == "/index.html" {
			b, _ := adminFiles.ReadFile("adminui/index.html")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(strings.Replace(string(b), "%API%", html.EscapeString(s.cfg.APIPrefix), 1)))
			return
		}
		files.ServeHTTP(w, r)
	})
}
