package editor

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Site is the Hugo source of a shop.
type Site struct {
	Dir       string   // site root (hugo.toml)
	Languages []string // the first is the default
	MediaDir  string   // under static/, default "images/shop"
	TrashDir  string   // deleted files are moved here (default <Dir>/.shop-trash)

	mu sync.Mutex
}

// Product is one product in every language. Shared fields are written to each
// translation; Langs holds the per-language text.
type Product struct {
	Key         string                  `json:"key"`
	SKU         string                  `json:"sku"`
	Price       float64                 `json:"price"`
	CompareAt   float64                 `json:"compare_at,omitempty"`
	Shipping    float64                 `json:"shipping,omitempty"`
	Profile     string                  `json:"delivery_profile,omitempty"` // shop.yaml shipping.profiles id
	Weight      int                     `json:"weight,omitempty"`
	Stock       *int64                  `json:"stock,omitempty"`
	Draft       bool                    `json:"draft"`
	Images      []string                `json:"images"`
	Options     []Option                `json:"options"`
	Variants    []Variant               `json:"variants"`
	Categories  []string                `json:"categories"`
	Collections []string                `json:"collections"`
	Tags        []string                `json:"tags"`
	Langs       map[string]*Translation `json:"langs"`
	Modified    time.Time               `json:"modified"`
}

// Option is a product option in the default language, with its translations.
type Option struct {
	Name   string              `json:"name"`
	Values []string            `json:"values"`
	Tr     map[string]OptionTr `json:"tr,omitempty"`
}

// OptionTr is an option in another language (values in the same order).
type OptionTr struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

// Variant overrides one combination (options in the default language).
type Variant struct {
	Options  map[string]string `json:"options"`
	Price    *float64          `json:"price,omitempty"`
	Disabled bool              `json:"disabled,omitempty"`
	Image    string            `json:"image,omitempty"`
	Stock    *int64            `json:"stock,omitempty"`
}

// Translation is the text of one language.
type Translation struct {
	Path        string `json:"path,omitempty"` // relative to the site, read-only
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	SEOTitle    string `json:"seo_title,omitempty"`
	Slug        string `json:"slug"`
	URL         string `json:"url,omitempty"`
	Body        string `json:"body"`
}

type page struct {
	lang string
	rel  string // path relative to Dir
	doc  *Doc
	mod  time.Time
}

var (
	ErrNotFound = errors.New("not found")
	slugRe      = regexp.MustCompile(`^[\p{Ll}\p{Lo}0-9][\p{Ll}\p{Lo}0-9._-]*$`)
	langDirRe   = regexp.MustCompile(`^[a-z]{2}(-[a-zA-Z]{2,4})?$`)
	skuRe       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// Default returns the default language.
func (s *Site) Default() string { return s.Languages[0] }

func (s *Site) contentDir() string { return filepath.Join(s.Dir, "content") }

// perLangDirs reports whether the site keeps one content folder per language.
func (s *Site) perLangDirs() bool {
	for _, l := range s.Languages {
		if st, err := os.Stat(filepath.Join(s.contentDir(), l)); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

// foreign reports whether a page is in the folder of a language the site does
// not have (content/ro/… kept from an older version): Hugo does not build it.
func (s *Site) foreign(rel string) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) < 3 || !langDirRe.MatchString(parts[1]) || !s.perLangDirs() {
		return false
	}
	for _, l := range s.Languages {
		if parts[1] == l {
			return false
		}
	}
	return true
}

func (s *Site) langOf(rel string) string {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) > 2 && parts[0] == "content" {
		for _, l := range s.Languages {
			if parts[1] == l {
				return l
			}
		}
	}
	base := parts[len(parts)-1]
	ext := path.Ext(base)
	if l := path.Ext(strings.TrimSuffix(base, ext)); l != "" {
		for _, x := range s.Languages {
			if l[1:] == x {
				return x
			}
		}
	}
	return s.Default()
}

func isContent(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".html", ".htm":
		return true
	}
	return false
}

// pages reads every product page (a page with sku and price).
func (s *Site) pages() ([]page, error) {
	var out []page
	err := filepath.WalkDir(s.contentDir(), func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() || !isContent(e.Name()) || strings.HasPrefix(e.Name(), "_") {
			return nil
		}
		rel, _ := filepath.Rel(s.Dir, p)
		if s.foreign(rel) {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		doc, err := ParseDoc(b)
		if err != nil || doc.String("sku") == "" || !doc.Has("price") {
			return nil
		}
		info, _ := e.Info()
		pg := page{lang: s.langOf(rel), rel: filepath.ToSlash(rel), doc: doc}
		if info != nil {
			pg.mod = info.ModTime()
		}
		out = append(out, pg)
		return nil
	})
	return out, err
}

func keyOf(d *Doc) string {
	if k := d.String("translationKey"); k != "" {
		return k
	}
	return "sku-" + d.String("sku")
}

// Products lists the products, sorted by weight then title.
func (s *Site) Products() ([]*Product, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.products()
}

func (s *Site) products() ([]*Product, error) {
	pages, err := s.pages()
	if err != nil {
		return nil, err
	}
	groups := map[string][]page{}
	var keys []string
	for _, p := range pages {
		k := keyOf(p.doc)
		if _, ok := groups[k]; !ok {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], p)
	}
	out := []*Product{}
	for _, k := range keys {
		out = append(out, s.build(k, groups[k]))
	}
	def := s.Default()
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Weight != b.Weight {
			if a.Weight == 0 || b.Weight == 0 {
				return b.Weight == 0
			}
			return a.Weight < b.Weight
		}
		return strings.ToLower(title(a, def)) < strings.ToLower(title(b, def))
	})
	return out, nil
}

func title(p *Product, def string) string {
	if t := p.Langs[def]; t != nil && t.Title != "" {
		return t.Title
	}
	for _, t := range p.Langs {
		return t.Title
	}
	return p.SKU
}

// Product returns one product by key.
func (s *Site) Product(key string) (*Product, error) {
	list, err := s.Products()
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		if p.Key == key {
			return p, nil
		}
	}
	return nil, ErrNotFound
}

func (s *Site) pagesOf(key string) ([]page, error) {
	pages, err := s.pages()
	if err != nil {
		return nil, err
	}
	var out []page
	for _, p := range pages {
		if keyOf(p.doc) == key {
			out = append(out, p)
		}
	}
	return out, nil
}

func slugOf(rel string) string {
	base := path.Base(rel)
	name := strings.TrimSuffix(base, path.Ext(base))
	if name == "index" {
		return path.Base(path.Dir(rel))
	}
	if l := path.Ext(name); l != "" && len(l) <= 6 {
		name = strings.TrimSuffix(name, l)
	}
	return name
}

func (s *Site) build(key string, pages []page) *Product {
	def := s.Default()
	// Shared fields come from the default language, else the first page.
	sort.SliceStable(pages, func(i, j int) bool { return pages[i].lang == def && pages[j].lang != def })
	d := pages[0].doc
	p := &Product{Key: key, SKU: d.String("sku"), Langs: map[string]*Translation{}}
	d.Get("price", &p.Price)
	d.Get("compareAt", &p.CompareAt)
	d.Get("shipping", &p.Shipping)
	d.Get(profileField, &p.Profile)
	d.Get("weight", &p.Weight)
	var stock int64
	if d.Get("stock", &stock) {
		p.Stock = &stock
	}
	d.Get("draft", &p.Draft)
	d.Get("images", &p.Images)
	if len(p.Images) == 0 {
		var one string
		if d.Get("image", &one) && one != "" {
			p.Images = []string{one}
		}
	}
	d.Get("shopCategories", &p.Categories)
	d.Get("shopCollections", &p.Collections)
	d.Get("shopTags", &p.Tags)
	var opts []OptionTr
	d.Get("options", &opts)
	for _, o := range opts {
		p.Options = append(p.Options, Option{Name: o.Name, Values: o.Values})
	}
	var vars []Variant
	d.Get("variants", &vars)
	p.Variants = vars
	for _, pg := range pages {
		if pg.mod.After(p.Modified) {
			p.Modified = pg.mod
		}
		if _, dup := p.Langs[pg.lang]; dup {
			continue
		}
		t := &Translation{Path: pg.rel, Title: pg.doc.String("title"), Description: pg.doc.String("description"),
			SEOTitle: pg.doc.String("seoTitle"), URL: pg.doc.String("url"), Slug: pg.doc.String("slug"), Body: pg.doc.Body}
		if t.Slug == "" {
			t.Slug = slugOf(pg.rel)
		}
		p.Langs[pg.lang] = t
		if pg.lang != def {
			var o []OptionTr
			pg.doc.Get("options", &o)
			for i := range p.Options {
				if i < len(o) && (o[i].Name != p.Options[i].Name || strings.Join(o[i].Values, "\x00") != strings.Join(p.Options[i].Values, "\x00")) {
					if p.Options[i].Tr == nil {
						p.Options[i].Tr = map[string]OptionTr{}
					}
					p.Options[i].Tr[pg.lang] = o[i]
				}
			}
		}
	}
	for _, f := range []*[]string{&p.Images, &p.Categories, &p.Collections, &p.Tags} {
		if *f == nil {
			*f = []string{}
		}
	}
	if p.Options == nil {
		p.Options = []Option{}
	}
	if p.Variants == nil {
		p.Variants = []Variant{}
	}
	return p
}

// Slugify turns a title into a URL slug.
func Slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	r := strings.NewReplacer("à", "a", "á", "a", "â", "a", "ä", "a", "ã", "a", "å", "a", "æ", "ae", "ç", "c", "è", "e", "é", "e", "ê", "e", "ë", "e",
		"ì", "i", "í", "i", "î", "i", "ï", "i", "ñ", "n", "ò", "o", "ó", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o", "œ", "oe", "ù", "u", "ú", "u",
		"û", "u", "ü", "u", "ý", "y", "ÿ", "y", "ß", "ss", "ł", "l", "ś", "s", "ź", "z", "ż", "z", "ć", "c", "ń", "n", "ą", "a", "ę", "e", "č", "c",
		"ř", "r", "š", "s", "ž", "z", "ě", "e", "ů", "u", "ő", "o", "ű", "u", "ș", "s", "ț", "t", "ă", "a", "'", "", "’", "")
	s = r.Replace(s)
	var b strings.Builder
	dash := false
	for _, c := range s {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteRune(c)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// Save creates or updates a product. key is the product being edited ("" for a
// new one). Languages without a title are left out (existing pages are kept).
func (s *Site) Save(key string, p *Product) (*Product, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.SKU = strings.TrimSpace(p.SKU)
	if !skuRe.MatchString(p.SKU) {
		return nil, fmt.Errorf("SKU %q: use letters, digits, dots, dashes or underscores", p.SKU)
	}
	if p.Price < 0 || p.CompareAt < 0 {
		return nil, errors.New("prices cannot be negative")
	}
	all, err := s.pages()
	if err != nil {
		return nil, err
	}
	var mine []page
	for _, pg := range all {
		k := keyOf(pg.doc)
		if key != "" && k == key {
			mine = append(mine, pg)
		} else if pg.doc.String("sku") == p.SKU {
			return nil, fmt.Errorf("SKU %q is already used by %s", p.SKU, pg.rel)
		}
	}
	if key != "" && len(mine) == 0 {
		return nil, ErrNotFound
	}
	if key == "" {
		key = "product-" + p.SKU
		for _, pg := range all {
			if keyOf(pg.doc) == key {
				key = fmt.Sprintf("product-%s-%d", p.SKU, time.Now().Unix())
			}
		}
	}
	byLang := map[string]page{}
	for _, pg := range mine {
		if _, ok := byLang[pg.lang]; !ok {
			byLang[pg.lang] = pg
		}
	}
	def := s.Default()
	if t := p.Langs[def]; t == nil || strings.TrimSpace(t.Title) == "" {
		if _, ok := byLang[def]; !ok {
			return nil, fmt.Errorf("a title in %s (the default language) is needed", def)
		}
	}
	type write struct {
		from, to string
		doc      *Doc
	}
	var writes []write
	taken := map[string]bool{}
	for _, lang := range s.Languages {
		t := p.Langs[lang]
		old, exists := byLang[lang]
		if t == nil || strings.TrimSpace(t.Title) == "" {
			continue // not translated (an existing page is left as it is)
		}
		slug := strings.TrimSpace(t.Slug)
		if slug == "" {
			slug = Slugify(t.Title)
		}
		if slug == "" {
			slug = Slugify(p.SKU)
		}
		if !slugRe.MatchString(slug) {
			return nil, fmt.Errorf("%s: slug %q may only hold lowercase letters, digits and dashes", lang, slug)
		}
		var doc *Doc
		var from, to string
		if exists {
			doc, from = old.doc, old.rel
			to = renamed(old.rel, slug)
		} else {
			doc = NewDoc()
			to, err = s.newPath(all, lang, slug)
			if err != nil {
				return nil, err
			}
			_ = doc.Set("title", t.Title)
			if len(all) > 0 {
				if v := all[0].doc.String("type"); v != "" {
					_ = doc.Set("type", v)
				}
			}
			if tmpl := s.sibling(all, lang); tmpl != nil {
				if v := tmpl.doc.String("type"); v != "" {
					_ = doc.Set("type", v)
				}
				if u := tmpl.doc.String("url"); u != "" {
					_ = doc.Set("url", replaceLast(u, slugOf(tmpl.rel), slug))
				}
				if tmpl.doc.Has("currency") {
					_ = doc.Set("currency", tmpl.doc.String("currency"))
				}
			}
			_ = doc.Set("translationKey", key)
			_ = doc.Set("date", time.Now().UTC().Format(time.RFC3339))
		}
		if to != from && (taken[to] || fileExists(filepath.Join(s.Dir, filepath.FromSlash(to)))) {
			return nil, fmt.Errorf("%s: a page already exists at %s", lang, to)
		}
		taken[to] = true
		if err := s.apply(doc, p, t, lang, slug, exists, old.rel); err != nil {
			return nil, err
		}
		writes = append(writes, write{from, to, doc})
	}
	if len(writes) == 0 {
		return nil, errors.New("nothing to save: give the product a title")
	}
	for _, w := range writes {
		b, err := w.doc.Bytes()
		if err != nil {
			return nil, err
		}
		dst := filepath.Join(s.Dir, filepath.FromSlash(w.to))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		if w.from != "" && w.from != w.to {
			src := filepath.Join(s.Dir, filepath.FromSlash(w.from))
			if path.Base(w.from) == "index"+path.Ext(w.from) || strings.HasPrefix(path.Base(w.from), "index.") {
				// Page bundle: move the folder with its images.
				if err := os.Rename(filepath.Dir(src), filepath.Dir(dst)); err != nil {
					return nil, err
				}
			} else if err := os.Rename(src, dst); err != nil {
				return nil, err
			}
		}
		if err := writeFile(dst, b); err != nil {
			return nil, err
		}
	}
	list, err := s.products()
	if err != nil {
		return nil, err
	}
	for _, x := range list {
		if x.Key == key {
			return x, nil
		}
	}
	return nil, ErrNotFound
}

// apply writes the shared and per-language fields into a page.
func (s *Site) apply(doc *Doc, p *Product, t *Translation, lang, slug string, exists bool, oldRel string) error {
	def := s.Default()
	sets := []error{
		doc.Set("title", strings.TrimSpace(t.Title)),
		doc.SetOrDelete("description", strings.TrimSpace(t.Description), strings.TrimSpace(t.Description) == ""),
		doc.Set("sku", p.SKU),
		doc.Set("price", p.Price),
		doc.SetOrDelete("compareAt", p.CompareAt, p.CompareAt == 0),
		doc.SetOrDelete("shipping", p.Shipping, p.Shipping == 0),
		doc.SetOrDelete(profileField, p.Profile, p.Profile == ""),
		doc.SetOrDelete("weight", p.Weight, p.Weight == 0),
		doc.SetOrDelete("draft", true, !p.Draft),
		doc.SetList("images", p.Images),
		doc.SetList("shopCategories", p.Categories),
		doc.SetList("shopCollections", p.Collections),
		doc.SetList("shopTags", p.Tags),
	}
	if doc.Has("seoTitle") || t.SEOTitle != "" {
		sets = append(sets, doc.SetOrDelete("seoTitle", t.SEOTitle, t.SEOTitle == ""))
	}
	if p.Stock != nil {
		sets = append(sets, doc.Set("stock", *p.Stock))
	} else {
		doc.Delete("stock")
	}
	if doc.Has("image") && len(p.Images) > 0 {
		sets = append(sets, doc.Set("image", p.Images[0]))
	}
	// Options and variants, translated for this language.
	type opt struct {
		Name   string   `yaml:"name"`
		Values []string `yaml:"values"`
	}
	opts := make([]opt, 0, len(p.Options))
	rename := make([]map[string]string, len(p.Options))
	for i, o := range p.Options {
		name, vals := strings.TrimSpace(o.Name), clean(o.Values)
		if name == "" || len(vals) == 0 {
			return fmt.Errorf("option %d needs a name and values", i+1)
		}
		rename[i] = map[string]string{}
		if tr, ok := o.Tr[lang]; ok && lang != def && len(clean(tr.Values)) == len(vals) {
			tv := clean(tr.Values)
			for j, v := range vals {
				rename[i][v] = tv[j]
			}
			if strings.TrimSpace(tr.Name) != "" {
				name = strings.TrimSpace(tr.Name)
			}
			vals = tv
		}
		opts = append(opts, opt{name, vals})
	}
	sets = append(sets, doc.SetOrDelete("options", opts, len(opts) == 0 && !doc.Has("options")))
	type variant struct {
		Options  map[string]string `yaml:"options"`
		Price    *float64          `yaml:"price,omitempty"`
		Disabled bool              `yaml:"disabled,omitempty"`
		Image    string            `yaml:"image,omitempty"`
		Stock    *int64            `yaml:"stock,omitempty"`
	}
	var vars []variant
	for _, v := range p.Variants {
		m := map[string]string{}
		for i, o := range p.Options {
			val, ok := v.Options[o.Name]
			if !ok || val == "" {
				continue
			}
			if r, ok := rename[i][val]; ok {
				val = r
			}
			m[opts[i].Name] = val
		}
		if len(m) == 0 || (v.Price == nil && !v.Disabled && v.Image == "" && v.Stock == nil) {
			continue
		}
		vars = append(vars, variant{m, v.Price, v.Disabled, v.Image, v.Stock})
	}
	sets = append(sets, doc.SetOrDelete("variants", vars, len(vars) == 0))
	// URL: keep an explicit url in step with the slug.
	if u := strings.TrimSpace(t.URL); u != "" && u != doc.String("url") {
		sets = append(sets, doc.Set("url", u))
	} else if exists && doc.Has("url") {
		sets = append(sets, doc.Set("url", replaceLast(doc.String("url"), slugOf(oldRel), slug)))
	}
	if doc.Has("slug") {
		sets = append(sets, doc.Set("slug", slug))
	}
	doc.Body = strings.ReplaceAll(t.Body, "\r\n", "\n")
	if doc.Body != "" && !strings.HasSuffix(doc.Body, "\n") {
		doc.Body += "\n"
	}
	return errors.Join(sets...)
}

func clean(v []string) []string {
	out := []string{}
	for _, x := range v {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// renamed returns rel with its slug changed (file name, or folder of a bundle).
func renamed(rel, slug string) string {
	if slugOf(rel) == slug {
		return rel
	}
	dir, base := path.Split(rel)
	ext := path.Ext(base)
	name := strings.TrimSuffix(base, ext)
	if name == "index" || strings.HasPrefix(base, "index.") {
		return path.Join(path.Dir(path.Clean(dir)), slug, base)
	}
	lang := ""
	if l := path.Ext(name); l != "" && len(l) <= 6 {
		lang = l
	}
	return dir + slug + lang + ext
}

func replaceLast(u, old, slug string) string {
	trail := strings.HasSuffix(u, "/")
	parts := strings.Split(strings.TrimSuffix(u, "/"), "/")
	if n := len(parts); n > 0 && (parts[n-1] == old || old == "") {
		parts[n-1] = slug
	} else if n > 0 {
		parts[n-1] = slug
	}
	out := strings.Join(parts, "/")
	if trail {
		out += "/"
	}
	return out
}

// sibling returns a product page of the language to copy conventions from.
func (s *Site) sibling(all []page, lang string) *page {
	var best *page
	for i := range all {
		if all[i].lang == lang {
			if best == nil || all[i].mod.After(best.mod) {
				best = &all[i]
			}
		}
	}
	return best
}

// newPath picks where a new page of this language goes: next to the other
// products of the language, else content/<lang>/products/.
func (s *Site) newPath(all []page, lang, slug string) (string, error) {
	count := map[string]int{}
	exts := map[string]string{}
	bundle := map[string]bool{}
	for _, pg := range all {
		if pg.lang != lang {
			continue
		}
		dir := path.Dir(pg.rel)
		base := path.Base(pg.rel)
		if strings.HasPrefix(base, "index.") {
			dir = path.Dir(dir)
			bundle[dir] = true
		}
		count[dir]++
		exts[dir] = path.Ext(base)
	}
	dir, n := "", 0
	for d, c := range count {
		if c > n || (c == n && d < dir) {
			dir, n = d, c
		}
	}
	langSuffix := ""
	if dir == "" {
		dir = "content/products"
		if s.perLangDirs() {
			dir = "content/" + lang + "/products"
		} else if lang != s.Default() {
			langSuffix = "." + lang
		}
		exts[dir] = ".md"
	} else if !s.perLangDirs() && lang != s.Default() {
		langSuffix = "." + lang
	}
	if bundle[dir] {
		return path.Join(dir, slug, "index"+langSuffix+exts[dir]), nil
	}
	return path.Join(dir, slug+langSuffix+exts[dir]), nil
}

// Delete moves the pages of a product to the trash.
func (s *Site) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	mine, err := s.pagesOf(key)
	if err != nil {
		return err
	}
	if len(mine) == 0 {
		return ErrNotFound
	}
	stamp := time.Now().Format("20060102-150405")
	for _, pg := range mine {
		src := filepath.Join(s.Dir, filepath.FromSlash(pg.rel))
		dst := filepath.Join(s.trash(), stamp, filepath.FromSlash(pg.rel))
		if strings.HasPrefix(path.Base(pg.rel), "index.") {
			src, dst = filepath.Dir(src), filepath.Dir(dst)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := moveFile(src, dst); err != nil {
			return err
		}
	}
	return nil
}

func (s *Site) trash() string {
	if s.TrashDir != "" {
		return s.TrashDir
	}
	return filepath.Join(s.Dir, ".shop-trash")
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Across devices: copy then remove (files only).
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		return err
	}
	return os.Remove(src)
}

func writeFile(p string, b []byte) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Duplicate copies a product under a new SKU, as a draft.
func (s *Site) Duplicate(key, sku string) (*Product, error) {
	p, err := s.Product(key)
	if err != nil {
		return nil, err
	}
	p.SKU = sku
	p.Draft = true
	for _, t := range p.Langs {
		t.Path, t.URL = "", ""
		t.Slug = t.Slug + "-" + Slugify(sku)
		if Slugify(sku) == "" {
			t.Slug += "-copy"
		}
	}
	return s.Save("", p)
}

// UpdateLists changes a list field on every page of the given products.
func (s *Site) UpdateLists(field string, fn func(key string, list []string) ([]string, bool)) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.pages()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, pg := range all {
		var list []string
		pg.doc.Get(field, &list)
		out, change := fn(keyOf(pg.doc), list)
		if !change {
			continue
		}
		if err := pg.doc.SetList(field, out); err != nil {
			return n, err
		}
		b, err := pg.doc.Bytes()
		if err != nil {
			return n, err
		}
		if err := writeFile(filepath.Join(s.Dir, filepath.FromSlash(pg.rel)), b); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
