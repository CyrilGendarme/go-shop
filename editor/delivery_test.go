package editor

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDeliveryProfiles(t *testing.T) {
	src, err := os.ReadFile("../exampleSite/data/shop.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := site(t)
	const before = `site: {name: "X"}

shipping:                    # flat rate
  countries: [BE, FR, "NO", LU]   # delivery zone
  methods:
    - id: std
      title: {en: "Standard", fr: "Standard"}
      price: 10
      freeFrom: 75

# checkout rules
checkout:
  notes: true
`
	catalog := string(src[strings.Index(string(src), "catalog:"):strings.Index(string(src), "consent:")])
	write(t, s.Dir, "data/shop.yaml", before+"\n"+catalog)
	d, err := s.Delivery()
	if err != nil || len(d.Countries) != 4 || len(d.Methods) != 1 || d.Methods[0].Price != 10 || d.Methods[0].FreeFrom != 75 || len(d.Profiles) != 0 {
		t.Fatalf("delivery %+v %v", d, err)
	}
	five := 5.0
	id, err := s.SaveProfile("", DeliveryProfile{Title: map[string]string{"en": "Large print", "fr": "Grand tirage"},
		Prices: map[string]float64{"NO": 12.5, "*": 20, "FR": 8, "BE": 0}, PerItem: &five})
	if err != nil || id != "large-print" {
		t.Fatal(id, err)
	}
	y := read(t, s.Dir, "data/shop.yaml")
	for _, want := range []string{"# flat rate", "# delivery zone", "# checkout rules\ncheckout:\n  notes: true\n", `prices: {BE: 0, FR: 8, "NO": 12.5, '*': 20}`, "perItem: 5", catalog} {
		if !strings.Contains(y, want) {
			t.Errorf("shop.yaml lacks %q:\n%s", want, y)
		}
	}
	if err := yaml.Unmarshal([]byte(y), new(any)); err != nil {
		t.Fatal(err)
	}
	if n, err := s.SetProfileProducts(id, []string{"product-vase"}); err != nil || n != 2 {
		t.Fatalf("link: %d %v", n, err)
	}
	if fr := read(t, s.Dir, "content/fr/produits/vase.md"); !strings.Contains(fr, "deliveryProfile: large-print") {
		t.Errorf("fr page:\n%s", fr)
	}
	// Saving the product keeps the link, renaming the profile follows.
	p, err := s.Product("product-vase")
	if err != nil || p.Profile != id {
		t.Fatalf("product %+v %v", p, err)
	}
	if _, err := s.Save(p.Key, p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveProfile(id, DeliveryProfile{ID: "print", Title: map[string]string{"en": "Print"}, Prices: map[string]float64{"FR": 9}}); err != nil {
		t.Fatal(err)
	}
	d, _ = s.Delivery()
	if len(d.Profiles) != 1 || d.Profiles[0].ID != "print" || d.Profiles[0].PerItem != nil || d.Profiles[0].Prices["FR"] != 9 || len(d.Profiles[0].Prices) != 1 || len(d.Profiles[0].Products) != 1 {
		t.Fatalf("after rename %+v", d.Profiles)
	}
	for _, bad := range []DeliveryProfile{{ID: "a"}, {ID: "a", Prices: map[string]float64{"FR": -1}}, {ID: "a", Prices: map[string]float64{"France": 1}}, {ID: "print", Prices: map[string]float64{"FR": 1}}} {
		if _, err := s.SaveProfile("", bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if err := s.DeleteProfile("print"); err != nil {
		t.Fatal(err)
	}
	if fr := read(t, s.Dir, "content/fr/produits/vase.md"); strings.Contains(fr, "deliveryProfile") {
		t.Errorf("link left:\n%s", fr)
	}
	if y := read(t, s.Dir, "data/shop.yaml"); strings.Join(strings.Fields(y), " ") != strings.Join(strings.Fields(before+catalog), " ") { // comments may move
		t.Errorf("shop.yaml not back to the original:\n%s", y)
	}
}

func TestDeliveryMethodsAndCountries(t *testing.T) {
	s := site(t)
	const rest = "\n# checkout rules\ncheckout:\n  notes: true\n"
	write(t, s.Dir, "data/shop.yaml", `site: {name: "X"}

shipping:                    # flat rate
  countries: [BE, FR, "NO", LU]   # delivery zone
  methods:
    - id: std
      title: {en: "Standard", fr: "Standard"}
      priceCents: 1000
      freeFromCents: 7500
`+rest)
	std := DeliveryMethod{Title: map[string]string{"en": "Post", "fr": "Poste"}, Price: 4.9, FreeFrom: 50}
	if id, err := s.SaveMethod("std", std); err != nil || id != "std" {
		t.Fatal(id, err)
	}
	pick := DeliveryMethod{Title: map[string]string{"en": "Pickup", "fr": "Retrait"}, Countries: []string{"BE", "NO"}, Pickup: true}
	if id, err := s.SaveMethod("", pick); err != nil || id != "pickup" {
		t.Fatal(id, err)
	}
	if _, err := s.SaveMethod("", pick); err == nil {
		t.Error("duplicate accepted")
	}
	for name, m := range map[string]DeliveryMethod{
		"no name": {Price: 1}, "negative": {Title: std.Title, Price: -1}, "outside": {Title: std.Title, Countries: []string{"US"}},
	} {
		if _, err := s.SaveMethod("std", m); err == nil {
			t.Error(name, "accepted")
		}
	}
	y := read(t, s.Dir, "data/shop.yaml")
	for _, want := range []string{"# flat rate", "# delivery zone", rest, "price: 4.9", "freeFrom: 50", `countries: [BE, "NO"]`, "requiresAddress: false"} {
		if !strings.Contains(y, want) {
			t.Errorf("shop.yaml lacks %q:\n%s", want, y)
		}
	}
	if strings.Contains(y, "Cents") {
		t.Errorf("old amounts left:\n%s", y)
	}
	// Countries: order kept, new ones last, methods follow.
	if err := s.SaveCountries([]string{"US", "LU", "BE"}); err != nil {
		t.Fatal(err)
	}
	d, err := s.Delivery()
	if err != nil || strings.Join(d.Countries, " ") != "BE LU US" || strings.Join(d.Methods[1].Countries, " ") != "BE" || !d.Methods[1].Pickup || d.Methods[0].FreeFrom != 50 {
		t.Fatalf("delivery %+v %v", d, err)
	}
	for _, l := range [][]string{nil, {"*"}, {"LU"}} { // LU alone would open the pickup method to every country
		if s.SaveCountries(l) == nil {
			t.Error(l, "accepted")
		}
	}
	if s.DeleteMethod("std") == nil {
		t.Error("the last home delivery was deleted")
	}
	if err := s.DeleteMethod("pickup"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMethod("pickup"); err != ErrNotFound {
		t.Error(err)
	}
	// Free again: no amount left behind.
	std.FreeFrom, std.Price = 0, 0
	if _, err := s.SaveMethod("std", std); err != nil {
		t.Fatal(err)
	}
	if y := read(t, s.Dir, "data/shop.yaml"); strings.Contains(y, "freeFrom") || !strings.Contains(y, "price: 0") {
		t.Error(y)
	}
}
