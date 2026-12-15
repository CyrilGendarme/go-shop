package editor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Kinds of catalog terms, with their shop.yaml list and product front matter field.
var Kinds = map[string]struct{ List, Field string }{
	"category":   {"categories", "shopCategories"},
	"collection": {"collections", "shopCollections"},
	"tag":        {"tags", "shopTags"},
}

// Term is a category, collection or tag of shop.yaml catalog. Text fields are per
// language; "*" holds a value shared by every language.
type Term struct {
	Kind        string            `json:"kind"`
	ID          string            `json:"id"`
	Title       map[string]string `json:"title"`
	Slug        map[string]string `json:"slug"`
	Description map[string]string `json:"description"`
	Image       string            `json:"image,omitempty"`
	Parent      string            `json:"parent,omitempty"`
	Count       int               `json:"count"`
	Products    []string          `json:"products"` // product keys
}

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ShopYAML returns the shop.yaml path (data/shop.yaml, else a root shop.yaml).
func (s *Site) ShopYAML() string {
	d := filepath.Join(s.Dir, "data", "shop.yaml")
	if fileExists(d) {
		return d
	}
	if r := filepath.Join(s.Dir, "shop.yaml"); fileExists(r) {
		return r
	}
	return d
}

type yamlFile struct {
	path string
	doc  *yaml.Node
	root *yaml.Node
	crlf bool
	text string // original text (LF), so only the catalog block is rewritten
}

func (s *Site) openYAML() (*yamlFile, error) {
	f := &yamlFile{path: s.ShopYAML()}
	b, err := os.ReadFile(f.path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	txt := string(b)
	if strings.Contains(txt, "\r\n") {
		f.crlf = true
		txt = strings.ReplaceAll(txt, "\r\n", "\n")
	}
	var n yaml.Node
	if strings.TrimSpace(txt) != "" {
		if err := yaml.Unmarshal([]byte(txt), &n); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(f.path), err)
		}
	}
	if len(n.Content) == 0 {
		n = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if n.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("shop.yaml is not a map")
	}
	f.doc, f.root, f.text = &n, n.Content[0], txt
	return f, nil
}

var topKey = regexp.MustCompile(`^[^\s#-][^:]*:`)

// save rewrites the catalog block only; the rest of shop.yaml stays as written.
func (f *yamlFile) save() error {
	i := findKey(f.root, "catalog")
	if i < 0 {
		return errors.New("no catalog in shop.yaml")
	}
	key := *f.root.Content[i]
	key.HeadComment, key.FootComment = "", ""
	val := f.root.Content[i+1]
	val.FootComment = ""
	block := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{&key, val}}
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(block); err != nil {
		return err
	}
	_ = enc.Close()
	lines := strings.Split(f.text, "\n")
	start, end := -1, len(lines)
	for j, l := range lines {
		if start < 0 && strings.HasPrefix(l, "catalog:") {
			start = j
		} else if start >= 0 && topKey.MatchString(l) {
			end = j
			break
		}
	}
	var out string
	if start < 0 {
		out = strings.TrimRight(f.text, "\n")
		if out != "" {
			out += "\n\n"
		}
		out += b.String()
	} else {
		// Keep the blank lines and comments that lead into the next key.
		for end > start+1 {
			t := strings.TrimSpace(lines[end-1])
			if t != "" && !strings.HasPrefix(t, "#") {
				break
			}
			end--
		}
		tail := strings.Join(lines[end:], "\n")
		out = strings.Join(lines[:start], "\n")
		if start > 0 {
			out += "\n"
		}
		out += b.String()
		if end < len(lines) {
			out += tail
		}
	}
	if f.crlf {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return err
	}
	return writeFile(f.path, []byte(out))
}

// child returns the mapping/sequence under key, creating it.
func child(m *yaml.Node, key string, kind yaml.Kind) *yaml.Node {
	if i := findKey(m, key); i >= 0 {
		if v := m.Content[i+1]; v.Kind == kind {
			return v
		}
		n := &yaml.Node{Kind: kind}
		m.Content[i+1] = n
		return n
	}
	n := &yaml.Node{Kind: kind}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, n)
	return n
}

func (f *yamlFile) list(kind string) *yaml.Node {
	return child(child(f.root, "catalog", yaml.MappingNode), Kinds[kind].List, yaml.SequenceNode)
}

func scalar(m *yaml.Node, key string) string {
	if i := findKey(m, key); i >= 0 && m.Content[i+1].Kind == yaml.ScalarNode {
		return m.Content[i+1].Value
	}
	return ""
}

func text(m *yaml.Node, key string) map[string]string {
	out := map[string]string{}
	i := findKey(m, key)
	if i < 0 {
		return out
	}
	v := m.Content[i+1]
	switch v.Kind {
	case yaml.ScalarNode:
		if v.Value != "" {
			out["*"] = v.Value
		}
	case yaml.MappingNode:
		_ = v.Decode(&out)
	}
	return out
}

// Terms lists the terms of every kind, with the products that use them.
func (s *Site) Terms() (map[string][]Term, error) {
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
	out := map[string][]Term{}
	for kind, k := range Kinds {
		members := map[string][]string{}
		seen := map[string]bool{}
		for _, pg := range pages {
			var ids []string
			pg.doc.Get(k.Field, &ids)
			key := keyOf(pg.doc)
			for _, id := range ids {
				if !seen[id+"\x00"+key] {
					seen[id+"\x00"+key] = true
					members[id] = append(members[id], key)
				}
			}
		}
		list := []Term{}
		known := map[string]bool{}
		if i := findKey(f.root, "catalog"); i >= 0 {
			if j := findKey(f.root.Content[i+1], k.List); j >= 0 {
				for _, n := range f.root.Content[i+1].Content[j+1].Content {
					if n.Kind != yaml.MappingNode {
						continue
					}
					t := Term{Kind: kind, ID: scalar(n, "id"), Title: text(n, "title"), Slug: text(n, "slug"),
						Description: text(n, "description"), Image: scalar(n, "image"), Parent: scalar(n, "parent")}
					t.Products = append([]string{}, members[t.ID]...)
					t.Count = len(t.Products)
					known[t.ID] = true
					list = append(list, t)
				}
			}
		}
		// Ids used by products but missing from shop.yaml.
		for id, keys := range members {
			if !known[id] {
				list = append(list, Term{Kind: kind, ID: id, Title: map[string]string{}, Slug: map[string]string{}, Description: map[string]string{},
					Products: keys, Count: len(keys), Parent: "", Image: ""})
			}
		}
		out[kind] = list
	}
	return out, nil
}

func (s *Site) setText(n *yaml.Node, key string, v map[string]string) error {
	vals := map[string]string{}
	for k, x := range v {
		if x = strings.TrimSpace(x); x != "" {
			vals[k] = x
		}
	}
	if len(vals) == 0 {
		if i := findKey(n, key); i >= 0 {
			n.Content = append(n.Content[:i], n.Content[i+2:]...)
		}
		return nil
	}
	if one, ok := vals["*"]; ok && len(vals) == 1 {
		return setKey(n, key, one)
	}
	delete(vals, "*")
	// Same text in every language: one value.
	same, first := true, ""
	for _, l := range s.Languages {
		if first == "" {
			first = vals[l]
		}
		if vals[l] == "" || vals[l] != first {
			same = false
		}
	}
	if same && len(s.Languages) > 1 {
		return setKey(n, key, first)
	}
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
	for _, l := range s.Languages {
		if x, ok := vals[l]; ok {
			m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: l}, strNode(x))
		}
	}
	if i := findKey(n, key); i >= 0 {
		n.Content[i+1] = m
	} else {
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, m)
	}
	return nil
}

func strNode(v string) *yaml.Node {
	n := &yaml.Node{}
	_ = n.Encode(v)
	return n
}

// SaveTerm creates or updates a term. oldID is the id being edited ("" for a new
// one); a new id is applied to products and child categories.
func (s *Site) SaveTerm(kind, oldID string, t Term) error {
	k, ok := Kinds[kind]
	if !ok {
		return fmt.Errorf("unknown kind %q", kind)
	}
	t.ID = strings.TrimSpace(t.ID)
	if t.ID == "" {
		for _, l := range append([]string{"*"}, s.Languages...) {
			if t.ID = Slugify(t.Title[l]); t.ID != "" {
				break
			}
		}
	}
	if !idRe.MatchString(t.ID) {
		return fmt.Errorf("id %q: use lowercase letters, digits and dashes", t.ID)
	}
	if t.Parent == t.ID {
		return errors.New("a category cannot be its own parent")
	}
	s.mu.Lock()
	f, err := s.openYAML()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	list := f.list(kind)
	var node *yaml.Node
	for _, n := range list.Content {
		id := scalar(n, "id")
		if oldID != "" && id == oldID {
			node = n
		} else if id == t.ID {
			s.mu.Unlock()
			return fmt.Errorf("%s %q already exists", kind, t.ID)
		}
	}
	if node == nil {
		node = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		list.Content = append(list.Content, node)
	}
	errs := []error{setKey(node, "id", t.ID), s.setText(node, "title", t.Title), s.setText(node, "slug", t.Slug), s.setText(node, "description", t.Description)}
	for key, v := range map[string]string{"image": t.Image, "parent": t.Parent} {
		if v = strings.TrimSpace(v); v != "" && (key != "parent" || kind == "category") {
			errs = append(errs, setKey(node, key, v))
		} else if i := findKey(node, key); i >= 0 {
			node.Content = append(node.Content[:i], node.Content[i+2:]...)
		}
	}
	if oldID != "" && oldID != t.ID && kind == "category" {
		for _, n := range list.Content {
			if scalar(n, "parent") == oldID {
				errs = append(errs, setKey(n, "parent", t.ID))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		s.mu.Unlock()
		return err
	}
	err = f.save()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if oldID != "" && oldID != t.ID {
		_, err = s.UpdateLists(k.Field, func(_ string, l []string) ([]string, bool) {
			return replaceID(l, oldID, t.ID)
		})
	}
	return err
}

func replaceID(l []string, from, to string) ([]string, bool) {
	out, change := []string{}, false
	for _, x := range l {
		if x == from {
			change = true
			if to == "" || contains(out, to) || contains(l, to) {
				continue
			}
			x = to
		}
		out = append(out, x)
	}
	return out, change
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// DeleteTerm removes a term from shop.yaml and from every product. Child
// categories move up to the deleted category's parent.
func (s *Site) DeleteTerm(kind, id string) error {
	k, ok := Kinds[kind]
	if !ok {
		return fmt.Errorf("unknown kind %q", kind)
	}
	s.mu.Lock()
	f, err := s.openYAML()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	list := f.list(kind)
	parent := ""
	kept := list.Content[:0]
	for _, n := range list.Content {
		if scalar(n, "id") == id {
			parent = scalar(n, "parent")
			continue
		}
		kept = append(kept, n)
	}
	list.Content = kept
	for _, n := range list.Content {
		if scalar(n, "parent") == id {
			if parent == "" {
				if i := findKey(n, "parent"); i >= 0 {
					n.Content = append(n.Content[:i], n.Content[i+2:]...)
				}
			} else {
				_ = setKey(n, "parent", parent)
			}
		}
	}
	err = f.save()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	_, err = s.UpdateLists(k.Field, func(_ string, l []string) ([]string, bool) { return replaceID(l, id, "") })
	return err
}

// OrderTerms sets the order of a kind's terms (ids not listed keep their place at the end).
func (s *Site) OrderTerms(kind string, ids []string) error {
	if _, ok := Kinds[kind]; !ok {
		return fmt.Errorf("unknown kind %q", kind)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.openYAML()
	if err != nil {
		return err
	}
	list := f.list(kind)
	pos := map[string]int{}
	for i, id := range ids {
		pos[id] = i
	}
	var first, rest []*yaml.Node
	first = make([]*yaml.Node, len(ids))
	for _, n := range list.Content {
		if i, ok := pos[scalar(n, "id")]; ok && first[i] == nil {
			first[i] = n
		} else {
			rest = append(rest, n)
		}
	}
	out := []*yaml.Node{}
	for _, n := range first {
		if n != nil {
			out = append(out, n)
		}
	}
	list.Content = append(out, rest...)
	return f.save()
}

// SetMembers puts exactly these products (keys) in a term.
func (s *Site) SetMembers(kind, id string, keys []string) (int, error) {
	k, ok := Kinds[kind]
	if !ok {
		return 0, fmt.Errorf("unknown kind %q", kind)
	}
	want := map[string]bool{}
	for _, x := range keys {
		want[x] = true
	}
	return s.UpdateLists(k.Field, func(key string, l []string) ([]string, bool) {
		has := contains(l, id)
		switch {
		case want[key] && !has:
			return append(append([]string{}, l...), id), true
		case !want[key] && has:
			return replaceID(l, id, "")
		}
		return l, false
	})
}
