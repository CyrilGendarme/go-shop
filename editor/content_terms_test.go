package editor

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestContentTerms(t *testing.T) {
	s := &Site{Dir: t.TempDir(), Languages: []string{"fr", "en"}}
	write(t, s.Dir, "content/en/shop-categories/clothing.md", "---\ntitle: Clothing\nurl: /en/minimalist-shop/clothing/\ntranslationKey: shopcat-clothing\ncategory: clothing\ntype: shopcategory\nlinkTitle: \"Clothing\"\n---\n")
	write(t, s.Dir, "content/fr/shop-categories/vetements.md", "---\ntitle: Vêtements\nurl: /fr/minimalist-shop/vetements/\ntranslationKey: shopcat-clothing\ncategory: clothing\ntype: shopcategory\n---\n")
	write(t, s.Dir, "content/en/products/kimono.md", "---\ntitle: Kimono\nsku: kimono\nprice: 50\nshopCategories:\n- clothing\n---\n")
	terms, err := s.Terms()
	if err != nil || len(terms["category"]) != 1 {
		t.Fatalf("%v %v", terms, err)
	}
	c := terms["category"][0]
	if c.Title["fr"] != "Vêtements" || c.Slug["en"] != "clothing" || c.Count != 1 {
		t.Fatalf("%+v", c)
	}
	if err := s.SaveTerm("category", "", Term{Title: map[string]string{"fr": "Voyage", "en": "Travel"}}); err != nil {
		t.Fatal(err)
	}
	en := read(t, s.Dir, "content/en/shop-categories/travel.md")
	for _, w := range []string{"url: /en/minimalist-shop/travel/", "translationKey: shopcat-voyage", "category: voyage", "type: shopcategory"} {
		if !strings.Contains(en, w) {
			t.Errorf("lacks %q:\n%s", w, en)
		}
	}
	if err := s.SaveTerm("category", "clothing", Term{ID: "wear", Title: map[string]string{"fr": "Habits", "en": "Clothing"}, Slug: map[string]string{"fr": "habits"}}); err != nil {
		t.Fatal(err)
	}
	if fr := read(t, s.Dir, "content/fr/shop-categories/habits.md"); !strings.Contains(fr, "url: /fr/minimalist-shop/habits/") || !strings.Contains(fr, "category: wear") {
		t.Errorf("renamed:\n%s", fr)
	}
	if p := read(t, s.Dir, "content/en/products/kimono.md"); !strings.Contains(p, "- wear") {
		t.Errorf("product:\n%s", p)
	}
	if err := s.DeleteTerm("category", "voyage"); err != nil || fileExists(filepath.Join(s.Dir, "content/en/shop-categories/travel.md")) {
		t.Fatalf("delete: %v", err)
	}
	if err := s.OrderTerms("category", []string{"wear"}); err != nil {
		t.Fatal(err)
	}
}
