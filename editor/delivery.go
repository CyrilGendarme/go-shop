package editor

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// profileField links a product to a delivery profile (front matter).
const profileField = "deliveryProfile"

// DeliveryProfile is an entry of shop.yaml shipping.profiles: the delivery prices per
// country of the products linked to it.
type DeliveryProfile struct {
	ID       string             `json:"id"`
	Title    map[string]string  `json:"title"`               // per language, "*" = every language
	Prices   map[string]float64 `json:"prices"`              // ISO country code, "*" = every other country
	FreeFrom *float64           `json:"free_from,omitempty"` // nil = as the delivery method, 0 = never
	PerItem  *float64           `json:"per_item,omitempty"`  // nil = as the delivery method
	Products []string           `json:"products"`            // product keys (read-only, see SetProfileProducts)
}

// DeliveryMethod is a delivery method of shop.yaml (read-only here).
type DeliveryMethod struct {
	ID       string            `json:"id"`
	Title    map[string]string `json:"title"`
	Price    float64           `json:"price"`
	FreeFrom float64           `json:"free_from,omitempty"`
}

// Delivery is what the admin panel shows about delivery prices.
type Delivery struct {
	Countries []string          `json:"countries"`
	Methods   []DeliveryMethod  `json:"methods"`
	Profiles  []DeliveryProfile `json:"profiles"`
}

var countryRe = regexp.MustCompile(`^(\*|[A-Z]{2})$`)

func number(m *yaml.Node, key string) *float64 {
	if i := findKey(m, key); i >= 0 {
		var v float64
		if m.Content[i+1].Decode(&v) == nil {
			return &v
		}
	}
	return nil
}

// amount reads a price in currency units, or its *Cents variant.
func amount(m *yaml.Node, key string) float64 {
	if v := number(m, key); v != nil {
		return *v
	}
	if v := number(m, key+"Cents"); v != nil {
		return *v / 100
	}
	return 0
}

func maps(m *yaml.Node, key string) []*yaml.Node {
	var out []*yaml.Node
	if i := findKey(m, key); i >= 0 && m.Content[i+1].Kind == yaml.SequenceNode {
		for _, n := range m.Content[i+1].Content {
			if n.Kind == yaml.MappingNode {
				out = append(out, n)
			}
		}
	}
	return out
}

// Delivery lists the shipping countries, the delivery methods and the profiles with
// the products linked to them.
func (s *Site) Delivery() (*Delivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.openYAML()
	if err != nil {
		return nil, err
	}
	pages, err := s.pages()
	if err != nil {
		return nil, err
	}
	members := map[string][]string{}
	seen := map[string]bool{}
	for _, pg := range pages {
		id, key := pg.doc.String(profileField), keyOf(pg.doc)
		if id != "" && !seen[id+"\x00"+key] {
			seen[id+"\x00"+key] = true
			members[id] = append(members[id], key)
		}
	}
	out := &Delivery{Countries: []string{}, Methods: []DeliveryMethod{}, Profiles: []DeliveryProfile{}}
	i := findKey(f.root, "shipping")
	if i < 0 || f.root.Content[i+1].Kind != yaml.MappingNode {
		return out, nil
	}
	ship := f.root.Content[i+1]
	if j := findKey(ship, "countries"); j >= 0 {
		for _, n := range ship.Content[j+1].Content {
			out.Countries = append(out.Countries, strings.ToUpper(n.Value))
		}
	}
	for _, n := range maps(ship, "methods") {
		out.Methods = append(out.Methods, DeliveryMethod{ID: scalar(n, "id"), Title: text(n, "title"), Price: amount(n, "price"), FreeFrom: amount(n, "freeFrom")})
	}
	for _, n := range maps(ship, "profiles") {
		p := DeliveryProfile{ID: scalar(n, "id"), Title: text(n, "title"), Prices: map[string]float64{}, FreeFrom: number(n, "freeFrom"), PerItem: number(n, "perItem")}
		if j := findKey(n, "prices"); j >= 0 && n.Content[j+1].Kind == yaml.MappingNode {
			pr := n.Content[j+1].Content
			for k := 0; k+1 < len(pr); k += 2 {
				var v float64
				if pr[k+1].Tag != "!!null" && pr[k+1].Decode(&v) == nil {
					p.Prices[strings.ToUpper(pr[k].Value)] = v
				}
			}
		}
		p.Products = append([]string{}, members[p.ID]...)
		out.Profiles = append(out.Profiles, p)
	}
	return out, nil
}

// SaveProfile creates or updates a delivery profile. oldID is the id being edited
// ("" for a new one); a new id is applied to the products.
func (s *Site) SaveProfile(oldID string, p DeliveryProfile) (string, error) {
	p.ID = strings.TrimSpace(p.ID)
	if p.ID == "" {
		p.ID = oldID
	}
	if p.ID == "" {
		for _, l := range append([]string{"*"}, s.Languages...) {
			if p.ID = Slugify(p.Title[l]); p.ID != "" {
				break
			}
		}
	}
	if !idRe.MatchString(p.ID) {
		return "", fmt.Errorf("id %q: use lowercase letters, digits and dashes", p.ID)
	}
	if len(p.Prices) == 0 {
		return "", errors.New("give a price for at least one country")
	}
	money := func(name string, v float64) error {
		if math.IsNaN(v) || v < 0 || v > 1e6 {
			return fmt.Errorf("%s: the price is not valid", name)
		}
		return nil
	}
	var codes []string
	for cc, v := range p.Prices {
		if !countryRe.MatchString(cc) {
			return "", fmt.Errorf("country %q: use a two-letter code", cc)
		}
		if err := money(cc, v); err != nil {
			return "", err
		}
		codes = append(codes, cc)
	}
	for name, v := range map[string]*float64{"free from": p.FreeFrom, "per extra item": p.PerItem} {
		if v != nil {
			if err := money(name, *v); err != nil {
				return "", err
			}
		}
	}
	s.mu.Lock()
	err := s.saveProfile(oldID, p, codes)
	s.mu.Unlock()
	if err == nil && oldID != "" && oldID != p.ID {
		_, err = s.setProfile(func(_, id string) string {
			if id == oldID {
				return p.ID
			}
			return id
		})
	}
	return p.ID, err
}

func (s *Site) saveProfile(oldID string, p DeliveryProfile, codes []string) error { // s.mu held
	f, err := s.openYAML()
	if err != nil {
		return err
	}
	ship := child(f.root, "shipping", yaml.MappingNode)
	// Countries in the order of shipping.countries, then the others, "*" last.
	pos := map[string]int{"*": 1 << 20}
	if j := findKey(ship, "countries"); j >= 0 {
		for k, n := range ship.Content[j+1].Content {
			pos[strings.ToUpper(n.Value)] = k + 1
		}
	}
	rank := func(cc string) int {
		if v, ok := pos[cc]; ok {
			return v
		}
		return 1 << 19
	}
	sort.Slice(codes, func(i, j int) bool {
		if a, b := rank(codes[i]), rank(codes[j]); a != b {
			return a < b
		}
		return codes[i] < codes[j]
	})
	list := child(ship, "profiles", yaml.SequenceNode)
	list.Style = 0
	var node *yaml.Node
	for _, n := range list.Content {
		id := scalar(n, "id")
		if oldID != "" && id == oldID {
			node = n
		} else if id == p.ID {
			return fmt.Errorf("a delivery profile %q already exists", p.ID)
		}
	}
	if node == nil {
		if oldID != "" {
			return ErrNotFound
		}
		node = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		list.Content = append(list.Content, node)
	}
	prices := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
	for _, cc := range codes {
		k := strNode(cc)
		if cc == "NO" { // read as "false" by YAML 1.1 parsers
			k.Style = yaml.DoubleQuotedStyle
		}
		v := &yaml.Node{}
		if err := v.Encode(p.Prices[cc]); err != nil {
			return err
		}
		prices.Content = append(prices.Content, k, v)
	}
	errs := []error{setKey(node, "id", p.ID), s.setText(node, "title", p.Title)}
	if i := findKey(node, "prices"); i >= 0 {
		node.Content[i+1] = prices
	} else {
		node.Content = append(node.Content, strNode("prices"), prices)
	}
	for key, v := range map[string]*float64{"freeFrom": p.FreeFrom, "perItem": p.PerItem} {
		if v == nil {
			if i := findKey(node, key); i >= 0 {
				node.Content = append(node.Content[:i], node.Content[i+2:]...)
			}
			continue
		}
		errs = append(errs, setKey(node, key, *v))
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	return f.saveKey("shipping")
}

// DeleteProfile removes a profile; its products go back to the delivery method's price.
func (s *Site) DeleteProfile(id string) error {
	s.mu.Lock()
	err := func() error {
		f, err := s.openYAML()
		if err != nil {
			return err
		}
		ship := child(f.root, "shipping", yaml.MappingNode)
		i := findKey(ship, "profiles")
		if i < 0 {
			return ErrNotFound
		}
		list := ship.Content[i+1]
		kept := []*yaml.Node{}
		for _, n := range list.Content {
			if scalar(n, "id") != id {
				kept = append(kept, n)
			}
		}
		if len(kept) == len(list.Content) {
			return ErrNotFound
		}
		list.Content = kept
		if len(kept) == 0 {
			ship.Content = append(ship.Content[:i], ship.Content[i+2:]...)
		}
		return f.saveKey("shipping")
	}()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	_, err = s.setProfile(func(_, cur string) string {
		if cur == id {
			return ""
		}
		return cur
	})
	return err
}

// SetProfileProducts links exactly these products (keys) to a profile. A product has
// one profile: it leaves the one it had.
func (s *Site) SetProfileProducts(id string, keys []string) (int, error) {
	d, err := s.Delivery()
	if err != nil {
		return 0, err
	}
	found := false
	for _, p := range d.Profiles {
		found = found || p.ID == id
	}
	if !found {
		return 0, ErrNotFound
	}
	return s.setProfile(func(key, cur string) string {
		if contains(keys, key) {
			return id
		}
		if cur == id {
			return ""
		}
		return cur
	})
}

// setProfile changes the profile of products on every page (each language).
func (s *Site) setProfile(fn func(key, cur string) string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.pages()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, pg := range all {
		cur := pg.doc.String(profileField)
		next := fn(keyOf(pg.doc), cur)
		if next == cur {
			continue
		}
		if err := pg.doc.SetOrDelete(profileField, next, next == ""); err != nil {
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
