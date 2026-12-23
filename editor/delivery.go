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

// DeliveryMethod is an entry of shop.yaml shipping.methods: a way to deliver and its
// standard price, used for the products without a profile.
type DeliveryMethod struct {
	ID          string            `json:"id"`
	Title       map[string]string `json:"title"`       // per language, "*" = every language
	Description map[string]string `json:"description"` // same, shown under the title ("2 to 3 days")
	Price       float64           `json:"price"`
	FreeFrom    float64           `json:"free_from,omitempty"` // cart total, 0 = never free
	PerItem     float64           `json:"per_item,omitempty"`  // added for each further item
	Countries   []string          `json:"countries,omitempty"` // empty = every delivery country
	Pickup      bool              `json:"pickup,omitempty"`    // collected by the customer: no address
}

// Delivery is what the admin panel shows about delivery prices.
type Delivery struct {
	Countries []string          `json:"countries"`
	Methods   []DeliveryMethod  `json:"methods"`
	Profiles  []DeliveryProfile `json:"profiles"`
}

func validMoney(name string, v float64) error {
	if math.IsNaN(v) || v < 0 || v > 1e6 {
		return fmt.Errorf("%s: the price is not valid", name)
	}
	return nil
}

// codes reads a list of country codes.
func codes(m *yaml.Node, key string) []string {
	var out []string
	if i := findKey(m, key); i >= 0 {
		for _, n := range m.Content[i+1].Content {
			out = append(out, strings.ToUpper(n.Value))
		}
	}
	return out
}

// setCodes writes a list of country codes on one line; an empty list removes the key.
func setCodes(m *yaml.Node, key string, list []string) {
	i := findKey(m, key)
	if len(list) == 0 {
		dropKey(m, key)
		return
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, cc := range list {
		n := strNode(cc)
		if cc == "NO" { // read as "false" by YAML 1.1 parsers
			n.Style = yaml.DoubleQuotedStyle
		}
		seq.Content = append(seq.Content, n)
	}
	if i >= 0 {
		old := m.Content[i+1]
		seq.LineComment = old.LineComment
		m.Content[i+1] = seq
		return
	}
	m.Content = append(m.Content, strNode(key), seq)
}

func dropKey(m *yaml.Node, key string) {
	if i := findKey(m, key); i >= 0 {
		m.Content = append(m.Content[:i], m.Content[i+2:]...)
	}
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
	out.Countries = append(out.Countries, codes(ship, "countries")...)
	for _, n := range maps(ship, "methods") {
		out.Methods = append(out.Methods, DeliveryMethod{ID: scalar(n, "id"), Title: text(n, "title"), Description: text(n, "description"),
			Price: amount(n, "price"), FreeFrom: amount(n, "freeFrom"), PerItem: amount(n, "perItem"),
			Countries: codes(n, "countries"), Pickup: scalar(n, "requiresAddress") == "false"})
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

// SaveMethod creates or updates a delivery method. oldID is the id being edited, which
// is kept ("" for a new one).
func (s *Site) SaveMethod(oldID string, m DeliveryMethod) (string, error) {
	if m.ID = oldID; m.ID == "" {
		for _, l := range append([]string{"*"}, s.Languages...) {
			if m.ID = Slugify(m.Title[l]); m.ID != "" {
				break
			}
		}
		if !idRe.MatchString(m.ID) {
			return "", errors.New("give the delivery method a name")
		}
	}
	named := false
	for _, v := range m.Title {
		named = named || strings.TrimSpace(v) != ""
	}
	if !named {
		return "", errors.New("give the delivery method a name")
	}
	for _, x := range []struct {
		name string
		v    float64
	}{{"price", m.Price}, {"free from", m.FreeFrom}, {"per extra item", m.PerItem}} {
		if err := validMoney(x.name, x.v); err != nil {
			return "", err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.openYAML()
	if err != nil {
		return "", err
	}
	ship := child(f.root, "shipping", yaml.MappingNode)
	zone := codes(ship, "countries")
	for _, cc := range m.Countries {
		if !contains(zone, cc) {
			return "", fmt.Errorf("%q is not a delivery country of the shop", cc)
		}
	}
	list := child(ship, "methods", yaml.SequenceNode)
	list.Style = 0
	var node *yaml.Node
	for _, n := range list.Content {
		id := scalar(n, "id")
		if oldID != "" && id == oldID {
			node = n
		} else if id == m.ID {
			return "", fmt.Errorf("a delivery method %q already exists", m.ID)
		}
	}
	if node == nil {
		if oldID != "" {
			return "", ErrNotFound
		}
		node = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		list.Content = append(list.Content, node)
	}
	errs := []error{setKey(node, "id", m.ID), s.setText(node, "title", m.Title), s.setText(node, "description", m.Description)}
	for _, x := range []struct {
		key  string
		v    float64
		keep bool // written when 0 too
	}{{"price", m.Price, true}, {"freeFrom", m.FreeFrom, false}, {"perItem", m.PerItem, false}} {
		dropKey(node, x.key+"Cents")
		if x.v == 0 && !x.keep {
			dropKey(node, x.key)
			continue
		}
		if cur := number(node, x.key); cur == nil || *cur != x.v {
			errs = append(errs, setKey(node, x.key, x.v))
		}
	}
	setCodes(node, "countries", m.Countries)
	if dropKey(node, "requiresAddress"); m.Pickup {
		errs = append(errs, setKey(node, "requiresAddress", false))
	}
	if err := errors.Join(errs...); err != nil {
		return "", err
	}
	return m.ID, f.saveKey("shipping")
}

// DeleteMethod removes a delivery method; the last home delivery stays, because the
// checkout and the profiles need one.
func (s *Site) DeleteMethod(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.openYAML()
	if err != nil {
		return err
	}
	list := child(child(f.root, "shipping", yaml.MappingNode), "methods", yaml.SequenceNode)
	kept, home := []*yaml.Node{}, false
	for _, n := range list.Content {
		if scalar(n, "id") != id {
			kept = append(kept, n)
			home = home || scalar(n, "requiresAddress") != "false"
		}
	}
	if len(kept) == len(list.Content) {
		return ErrNotFound
	}
	if !home {
		return errors.New("this is the last home delivery method: add another one first")
	}
	list.Content = kept
	return f.saveKey("shipping")
}

// SaveCountries sets the countries the shop delivers to. A country that is removed also
// leaves the delivery methods limited to some countries.
func (s *Site) SaveCountries(list []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.openYAML()
	if err != nil {
		return err
	}
	ship := child(f.root, "shipping", yaml.MappingNode)
	want := map[string]bool{}
	for _, cc := range list {
		if cc == "*" || !countryRe.MatchString(cc) {
			return fmt.Errorf("country %q: use a two-letter code", cc)
		}
		want[cc] = true
	}
	if len(want) == 0 {
		return errors.New("choose at least one country")
	}
	var next []string // the current order first, then the new ones
	for _, cc := range append(codes(ship, "countries"), list...) {
		if want[cc] {
			next = append(next, cc)
			delete(want, cc)
		}
	}
	for _, m := range maps(ship, "methods") {
		only := codes(m, "countries")
		var left []string
		for _, cc := range only {
			if contains(next, cc) {
				left = append(left, cc)
			}
		}
		if len(only) > 0 && len(left) == 0 { // an empty list would mean every country
			return fmt.Errorf("the delivery method %q is only for the countries you removed: change it first", scalar(m, "id"))
		}
		if len(left) != len(only) {
			setCodes(m, "countries", left)
		}
	}
	setCodes(ship, "countries", next)
	return f.saveKey("shipping")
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
	var list []string
	for cc, v := range p.Prices {
		if !countryRe.MatchString(cc) {
			return "", fmt.Errorf("country %q: use a two-letter code", cc)
		}
		if err := validMoney(cc, v); err != nil {
			return "", err
		}
		list = append(list, cc)
	}
	for name, v := range map[string]*float64{"free from": p.FreeFrom, "per extra item": p.PerItem} {
		if v != nil {
			if err := validMoney(name, *v); err != nil {
				return "", err
			}
		}
	}
	s.mu.Lock()
	err := s.saveProfile(oldID, p, list)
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
