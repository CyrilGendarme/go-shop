package shop

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/CyrilGendarme/go-shop/editor"
)

// The admin panel's product and collection editor: it edits the Hugo source
// (content pages and shop.yaml) and rebuilds the site. See README "Products and
// collections".

// publisher puts the edited source online: editor.Builder (Hugo on this
// server) or editor.Repo (git push, the repository's CI deploys).
type publisher interface {
	Changed(what string)
	Note(what string) // published with the next change
	Run()
	Status() editor.BuildStatus
}

func (s *Shop) editorLanguages() []string {
	if len(s.cfg.Languages) > 0 {
		return s.cfg.Languages
	}
	if l := s.Catalog.Languages(); len(l) > 0 {
		return l
	}
	return []string{"en"}
}

func (s *Shop) setupRepo(url string) {
	dir, err := filepath.Abs(env("SHOP_GIT_DIR", "site-source"))
	if err != nil {
		s.log.Printf("editor: %v", err)
		return
	}
	key := os.Getenv("SHOP_GIT_KEY")
	if key != "" {
		if key, err = filepath.Abs(key); err != nil {
			s.log.Printf("editor: %v", err)
			return
		}
	}
	s.Editor = &editor.Site{Dir: dir, Languages: s.editorLanguages(), MediaDir: firstNonEmpty(s.cfg.MediaDir, os.Getenv("SHOP_MEDIA_DIR")),
		TrashDir: filepath.Join(s.dataDir, "trash")}
	s.repo = &editor.Repo{URL: url, Branch: env("SHOP_GIT_BRANCH", "main"), Dir: dir, Key: key,
		DeployedFile: env("SHOP_DEPLOYED_FILE", "deployed-sha"), Lock: s.Editor.Locker(), Log: s.log.Printf}
	s.builder = s.repo
	s.repo.Start()
}

// SiteRepo is the site's source when changes are published through git (nil
// otherwise), for other modules that write to it (go-blog's posting API).
func (s *Shop) SiteRepo() *editor.Repo { return s.repo }

func (s *Shop) setupEditor() {
	cfg := &s.cfg
	if repo := firstNonEmpty(cfg.GitRepo, os.Getenv("SHOP_GIT_REPO")); repo != "" {
		s.setupRepo(repo)
		return
	}
	dir := cfg.SiteDir
	if dir == "" {
		dir = os.Getenv("SHOP_SITE_DIR")
	}
	if dir == "-" {
		return
	}
	if dir == "" && cfg.Dir != "" {
		parent := filepath.Dir(filepath.Clean(cfg.Dir))
		for _, f := range []string{"hugo.toml", "hugo.yaml", "hugo.json", "config.toml", "config.yaml"} {
			if fileExists(filepath.Join(parent, f)) {
				dir = parent
				break
			}
		}
	}
	if dir == "" || !fileExists(filepath.Join(dir, "content")) {
		return
	}
	langs := s.editorLanguages()
	s.Editor = &editor.Site{Dir: dir, Languages: langs, MediaDir: firstNonEmpty(cfg.MediaDir, os.Getenv("SHOP_MEDIA_DIR")),
		TrashDir: filepath.Join(s.dataDir, "trash")}
	cmd := cfg.BuildCmd
	if cmd == nil {
		switch v := strings.TrimSpace(os.Getenv("SHOP_BUILD_CMD")); {
		case v == "-":
		case v != "":
			cmd = strings.Fields(v)
		default:
			if _, err := exec.LookPath("hugo"); err == nil {
				cmd = []string{"hugo", "--gc", "--minify"}
			}
		}
	}
	git := cfg.ContentGit || os.Getenv("SHOP_CONTENT_GIT") == "1" || os.Getenv("SHOP_CONTENT_GIT") == "true"
	s.builder = &editor.Builder{Dir: dir, Cmd: cmd, Commit: git, After: s.Catalog.Reload, Log: s.log.Printf}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func (s *Shop) manageSite(w http.ResponseWriter, r *http.Request, parts []string, who string) {
	ed := s.Editor
	if ed == nil {
		writeErr(w, http.StatusNotFound, "product editing is off: run the server next to the Hugo site or set SHOP_SITE_DIR or SHOP_GIT_REPO")
		return
	}
	if s.repo != nil && !s.repo.Ready() && len(parts) > 0 && parts[0] != "" && parts[0] != "status" && parts[0] != "build" {
		msg := "the site's files are being fetched from GitHub, try again in a minute"
		if e := s.repo.Status().Error; e != "" {
			msg = "the site's files could not be fetched from GitHub: " + e
		}
		writeErr(w, http.StatusServiceUnavailable, msg)
		return
	}
	m := r.Method
	n := len(parts)
	sub := ""
	if n > 0 {
		sub = parts[0]
	}
	ok := func(v any, change string) {
		if change != "" {
			s.builder.Changed(change)
		}
		writeJSON(w, http.StatusOK, v)
	}
	failSite := func(err error) {
		if errors.Is(err, editor.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
	}
	switch {
	case sub == "" || sub == "status":
		ok(map[string]any{"dir": ed.Dir, "languages": ed.Languages, "build": s.builder.Status(), "shop_yaml": ed.ShopYAML()}, "")
	case sub == "build" && m == http.MethodPost:
		go s.builder.Run()
		ok(map[string]bool{"ok": true}, "")

	case sub == "products" && n == 1 && m == http.MethodGet:
		list, err := ed.Products()
		if err != nil {
			failSite(err)
			return
		}
		ok(list, "")
	case sub == "products" && n == 1 && m == http.MethodPost:
		var p editor.Product
		if !readJSON(w, r, &p) {
			return
		}
		out, err := ed.Save("", &p)
		if err != nil {
			failSite(err)
			return
		}
		ok(out, "add product "+out.SKU+" ("+who+")")
	case sub == "products" && n == 2 && m == http.MethodGet:
		p, err := ed.Product(parts[1])
		if err != nil {
			failSite(err)
			return
		}
		ok(p, "")
	case sub == "products" && n == 2 && (m == http.MethodPut || m == http.MethodPost):
		var p editor.Product
		if !readJSON(w, r, &p) {
			return
		}
		out, err := ed.Save(parts[1], &p)
		if err != nil {
			failSite(err)
			return
		}
		ok(out, "edit product "+out.SKU+" ("+who+")")
	case sub == "products" && n == 2 && m == http.MethodDelete:
		if err := ed.Delete(parts[1]); err != nil {
			failSite(err)
			return
		}
		ok(map[string]bool{"ok": true}, "delete product "+parts[1]+" ("+who+")")
	case sub == "products" && n == 3 && parts[2] == "duplicate" && m == http.MethodPost:
		var in struct {
			SKU string `json:"sku"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		out, err := ed.Duplicate(parts[1], in.SKU)
		if err != nil {
			failSite(err)
			return
		}
		ok(out, "duplicate product as "+out.SKU+" ("+who+")")

	case sub == "terms" && n == 1 && m == http.MethodGet:
		t, err := ed.Terms()
		if err != nil {
			failSite(err)
			return
		}
		ok(t, "")
	case sub == "terms" && n == 2 && m == http.MethodPost:
		var in struct {
			OldID string      `json:"old_id"`
			Term  editor.Term `json:"term"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		if err := ed.SaveTerm(parts[1], in.OldID, in.Term); err != nil {
			failSite(err)
			return
		}
		ok(map[string]bool{"ok": true}, "save "+parts[1]+" "+firstNonEmpty(in.Term.ID, in.OldID)+" ("+who+")")
	case sub == "terms" && n == 3 && parts[2] == "order" && m == http.MethodPut:
		var in struct {
			IDs []string `json:"ids"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		if err := ed.OrderTerms(parts[1], in.IDs); err != nil {
			failSite(err)
			return
		}
		ok(map[string]bool{"ok": true}, "reorder "+parts[1]+" ("+who+")")
	case sub == "terms" && n == 3 && m == http.MethodDelete:
		if err := ed.DeleteTerm(parts[1], parts[2]); err != nil {
			failSite(err)
			return
		}
		ok(map[string]bool{"ok": true}, "delete "+parts[1]+" "+parts[2]+" ("+who+")")
	case sub == "terms" && n == 4 && parts[3] == "products" && m == http.MethodPut:
		var in struct {
			Keys []string `json:"keys"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		changed, err := ed.SetMembers(parts[1], parts[2], in.Keys)
		if err != nil {
			failSite(err)
			return
		}
		change := ""
		if changed > 0 {
			change = "products of " + parts[1] + " " + parts[2] + " (" + who + ")"
		}
		ok(map[string]int{"changed": changed}, change)
	case sub == "delivery" && n == 1 && m == http.MethodGet:
		d, err := s.deliveryView()
		if err != nil {
			failSite(err)
			return
		}
		ok(d, "")
	case sub == "delivery" && n == 1 && m == http.MethodPost:
		var in struct {
			OldID   string                 `json:"old_id"`
			Profile editor.DeliveryProfile `json:"profile"`
			Sync    *deliverySync          `json:"sync"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		id, err := s.saveDeliveryProfile(in.OldID, in.Profile, in.Sync)
		if err != nil {
			failSite(err)
			return
		}
		ok(map[string]string{"id": id}, "save delivery profile "+id+" ("+who+")")
	case sub == "delivery" && n == 2 && parts[1] == "rates" && m == http.MethodPost:
		s.handleDeliveryRates(w, r)
	case sub == "delivery" && n == 2 && parts[1] == "countries" && m == http.MethodPut:
		var in struct {
			Countries []string `json:"countries"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		if err := ed.SaveCountries(in.Countries); err != nil {
			failSite(err)
			return
		}
		ok(map[string]bool{"ok": true}, "save delivery countries ("+who+")")
	case sub == "delivery" && n == 2 && parts[1] == "methods" && m == http.MethodPost:
		var in struct {
			OldID  string                `json:"old_id"`
			Method editor.DeliveryMethod `json:"method"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		id, err := ed.SaveMethod(in.OldID, in.Method)
		if err != nil {
			failSite(err)
			return
		}
		ok(map[string]string{"id": id}, "save delivery method "+id+" ("+who+")")
	case sub == "delivery" && n == 3 && parts[1] == "methods" && m == http.MethodDelete:
		if err := ed.DeleteMethod(parts[2]); err != nil {
			failSite(err)
			return
		}
		ok(map[string]bool{"ok": true}, "delete delivery method "+parts[2]+" ("+who+")")
	case sub == "delivery" && n == 2 && m == http.MethodDelete:
		if err := ed.DeleteProfile(parts[1]); err != nil {
			failSite(err)
			return
		}
		if err := s.setDeliverySync(parts[1], nil); err != nil {
			s.log.Printf("shop: %v", err)
		}
		ok(map[string]bool{"ok": true}, "delete delivery profile "+parts[1]+" ("+who+")")
	case sub == "delivery" && n == 3 && parts[2] == "products" && m == http.MethodPut:
		var in struct {
			Keys []string `json:"keys"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		changed, err := ed.SetProfileProducts(parts[1], in.Keys)
		if err != nil {
			failSite(err)
			return
		}
		change := ""
		if changed > 0 {
			change = "products of delivery profile " + parts[1] + " (" + who + ")"
		}
		ok(map[string]int{"changed": changed}, change)
	case sub == "file" && m == http.MethodGet:
		// Image preview from static/ (before the next build publishes it).
		u := filepath.Clean("/" + r.URL.Query().Get("u"))
		f := filepath.Join(ed.Dir, "static", filepath.FromSlash(u))
		if fileExists(f) {
			w.Header().Set("Cache-Control", "private, max-age=60")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
			http.ServeFile(w, r, f)
			return
		}
		http.Redirect(w, r, u, http.StatusFound)
	case sub == "media" && m == http.MethodGet:
		list, err := ed.MediaList()
		if err != nil {
			failSite(err)
			return
		}
		ok(list, "")
	case sub == "media" && m == http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, editor.MaxUpload*4+1<<20)
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			writeErr(w, http.StatusBadRequest, "upload: "+err.Error())
			return
		}
		var out []editor.Media
		for _, fh := range r.MultipartForm.File["file"] {
			f, err := fh.Open()
			if err != nil {
				failSite(err)
				return
			}
			md, err := ed.Upload(fh.Filename, f)
			f.Close()
			if err != nil {
				failSite(err)
				return
			}
			out = append(out, md)
		}
		s.builder.Note("upload images (" + who + ")")
		ok(out, "")
	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}
