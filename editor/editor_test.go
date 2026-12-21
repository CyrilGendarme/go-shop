package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func site(t *testing.T) *Site {
	dir := t.TempDir()
	write(t, dir, "content/en/products/vase.md", "---\ntitle: \"Vase\"\ntype: product\nurl: \"/en/product/vase/\"\nsku: \"vase\"\nprice: 25\noptions: [{\"name\": \"Size\", \"values\": [\"S\", \"L\"]}]\nshopCategories: [\"home\"]\ntranslationKey: \"product-vase\"\n# keep me\nartist: cyril\n---\nA vase.\n")
	write(t, dir, "content/fr/produits/vase.md", "---\r\ntitle: Vase\r\ntype: product\r\nsku: vase\r\nprice: 25\r\noptions:\r\n  - {name: Taille, values: [P, G]}\r\nshopCategories: [home]\r\ntranslationKey: product-vase\r\n---\r\nUn vase.\r\n")
	write(t, dir, "content/en/_index.md", "---\ntitle: Home\n---\n")
	write(t, dir, "data/shop.yaml", "shop:\n  name: Test # the name\ncatalog:\n  categories:\n    - id: home\n      title: {fr: Maison, en: Home}\n    - id: vases\n      parent: home\n      title: Vases\n")
	return &Site{Dir: dir, Languages: []string{"en", "fr"}}
}

func TestProducts(t *testing.T) {
	s := site(t)
	list, err := s.Products()
	if err != nil || len(list) != 1 {
		t.Fatalf("products: %v %v", list, err)
	}
	p := list[0]
	if p.SKU != "vase" || p.Price != 25 || p.Langs["fr"].Title != "Vase" || p.Langs["en"].Slug != "vase" || len(p.Options) != 1 {
		t.Fatalf("read: %+v", p)
	}
	if tr := p.Options[0].Tr["fr"]; tr.Name != "Taille" || tr.Values[1] != "G" {
		t.Fatalf("option translation: %+v", p.Options[0])
	}

	// Edit: price, slug, a variant, a collection.
	p.Price = 29.5
	p.Langs["en"].Slug = "big-vase"
	p.Collections = []string{"summer"}
	big := 35.0
	p.Variants = []Variant{{Options: map[string]string{"Size": "L"}, Price: &big}}
	if _, err := s.Save(p.Key, p); err != nil {
		t.Fatal(err)
	}
	en := read(t, s.Dir, "content/en/products/big-vase.md")
	for _, want := range []string{"price: 29.5", `url: "/en/product/big-vase/"`, "# keep me", "artist: cyril", `options: [{"name": "Size", "values": ["S", "L"]}]`, "Size: L", "shopCollections:"} {
		if !strings.Contains(en, want) {
			t.Errorf("en page lacks %q:\n%s", want, en)
		}
	}
	if fileExists(filepath.Join(s.Dir, "content/en/products/vase.md")) {
		t.Error("old file kept after slug change")
	}
	fr := read(t, s.Dir, "content/fr/produits/vase.md")
	if !strings.Contains(fr, "\r\n") || !strings.Contains(fr, "Taille: G") || !strings.Contains(fr, "values: [P, G]") {
		t.Errorf("fr page:\n%q", fr)
	}

	// New product in English only, then a duplicate.
	np, err := s.Save("", &Product{SKU: "lamp", Price: 40, Langs: map[string]*Translation{"en": {Title: "Désk Lamp", Body: "Light."}}})
	if err != nil {
		t.Fatal(err)
	}
	if np.Langs["en"].Path != "content/en/products/desk-lamp.md" || np.Key != "product-lamp" {
		t.Fatalf("new: %+v", np.Langs["en"])
	}
	if got := read(t, s.Dir, np.Langs["en"].Path); !strings.Contains(got, "url: /en/product/desk-lamp/") || !strings.Contains(got, "type: product") {
		t.Errorf("new page:\n%s", got)
	}
	if _, err := s.Save("", &Product{SKU: "lamp", Langs: map[string]*Translation{"en": {Title: "Other"}}}); err == nil {
		t.Error("duplicate SKU accepted")
	}
	d, err := s.Duplicate(np.Key, "lamp-2")
	if err != nil || !d.Draft || d.Langs["en"].Slug != "desk-lamp-lamp-2" {
		t.Fatalf("duplicate: %+v %v", d, err)
	}
	if err := s.Delete(d.Key); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Products(); len(list) != 2 {
		t.Fatalf("after delete: %d products", len(list))
	}
}

func TestTerms(t *testing.T) {
	s := site(t)
	terms, err := s.Terms()
	if err != nil {
		t.Fatal(err)
	}
	if len(terms["category"]) != 2 || terms["category"][0].Count != 1 || terms["category"][1].Title["*"] != "Vases" {
		t.Fatalf("terms: %+v", terms["category"])
	}
	// New collection, put the vase in it.
	if err := s.SaveTerm("collection", "", Term{Title: map[string]string{"en": "Summer 2026", "fr": "Été 2026"}}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.SetMembers("collection", "summer-2026", []string{"product-vase"}); err != nil || n != 2 {
		t.Fatalf("members: %d %v", n, err)
	}
	// Rename the home category: products and the child follow.
	if err := s.SaveTerm("category", "home", Term{ID: "house", Title: map[string]string{"en": "House", "fr": "Maison"}}); err != nil {
		t.Fatal(err)
	}
	y := read(t, s.Dir, "data/shop.yaml")
	for _, want := range []string{"id: house", "parent: house", "# the name", "{en: Summer 2026, fr: Été 2026}", "id: summer-2026"} {
		if !strings.Contains(y, want) {
			t.Errorf("shop.yaml lacks %q:\n%s", want, y)
		}
	}
	if fr := read(t, s.Dir, "content/fr/produits/vase.md"); !strings.Contains(fr, "shopCategories: [house]") || !strings.Contains(fr, "summer-2026") {
		t.Errorf("fr page after rename:\n%s", fr)
	}
	if err := s.DeleteTerm("category", "house"); err != nil {
		t.Fatal(err)
	}
	y = read(t, s.Dir, "data/shop.yaml")
	if strings.Contains(y, "parent:") || strings.Contains(y, "id: house") {
		t.Errorf("after delete:\n%s", y)
	}
	if fr := read(t, s.Dir, "content/fr/produits/vase.md"); !strings.Contains(fr, "shopCategories: []") {
		t.Errorf("category left on product:\n%s", fr)
	}
	if err := s.OrderTerms("collection", []string{"summer-2026"}); err != nil {
		t.Fatal(err)
	}
}

func TestUpload(t *testing.T) {
	s := site(t)
	m, err := s.Upload("My Photo.JPG", strings.NewReader("jpeg"))
	if err != nil || m.URL != "/images/shop/my-photo.jpg" {
		t.Fatalf("%+v %v", m, err)
	}
	if m2, _ := s.Upload("my photo.jpg", strings.NewReader("x")); m2.URL != "/images/shop/my-photo-2.jpg" {
		t.Fatalf("second: %+v", m2)
	}
	if _, err := s.Upload("x.exe", strings.NewReader("x")); err == nil {
		t.Error("exe accepted")
	}
	if l, _ := s.MediaList(); len(l) != 2 {
		t.Fatalf("list: %v", l)
	}
}

func TestForeignLanguageFolder(t *testing.T) {
	s := site(t)
	write(t, s.Dir, "content/ro/produse/vaza.md", "---\ntitle: Vaza\nurl: /ro/produs/vaza/\nsku: vase\nprice: 1\ntranslationKey: product-vase\n---\n")
	p, err := s.Save("", &Product{SKU: "lamp", Price: 40, Langs: map[string]*Translation{"en": {Title: "Lamp"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, s.Dir, p.Langs["en"].Path); !strings.Contains(got, "url: /en/product/lamp/") {
		t.Errorf("url copied from a language the site does not have:\n%s", got)
	}
}
