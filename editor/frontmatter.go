// Package editor edits the Hugo source of a shop from the admin panel: product
// pages (front matter and text, in every language), the catalog terms of
// shop.yaml (categories, collections, tags) and uploaded images. It then runs
// the site build so the changes go live. Files keep their format: YAML front
// matter is edited node by node, so keys, quoting and comments that are not
// touched stay as they were.
package editor

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrFormat is returned for a page whose front matter is not YAML (TOML or JSON).
var ErrFormat = errors.New("only YAML front matter (---) can be edited")

// Doc is a content file: YAML front matter and body.
type Doc struct {
	front *yaml.Node // mapping
	Body  string
	crlf  bool
}

// NewDoc returns an empty page.
func NewDoc() *Doc { return &Doc{front: &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}} }

// ParseDoc reads a page. A file without front matter gets an empty one.
func ParseDoc(b []byte) (*Doc, error) {
	s := strings.TrimPrefix(string(b), "\ufeff")
	d := NewDoc()
	if strings.Contains(s, "\r\n") {
		d.crlf = true
		s = strings.ReplaceAll(s, "\r\n", "\n")
	}
	switch {
	case strings.HasPrefix(s, "+++"), strings.HasPrefix(s, "{"):
		return nil, ErrFormat
	case !strings.HasPrefix(s, "---\n"):
		d.Body = s
		return d, nil
	}
	rest := s[4:]
	var fm string
	if strings.HasPrefix(rest, "---\n") || rest == "---" {
		fm, d.Body = "", strings.TrimPrefix(strings.TrimPrefix(rest, "---"), "\n")
	} else if i := strings.Index(rest, "\n---\n"); i >= 0 {
		fm, d.Body = rest[:i+1], rest[i+5:]
	} else if strings.HasSuffix(rest, "\n---") {
		fm = rest[:len(rest)-3]
	} else {
		return nil, errors.New("front matter is not closed with ---")
	}
	if strings.TrimSpace(fm) != "" {
		var n yaml.Node
		if err := yaml.Unmarshal([]byte(fm), &n); err != nil {
			return nil, fmt.Errorf("front matter: %w", err)
		}
		if len(n.Content) == 1 && n.Content[0].Kind == yaml.MappingNode {
			d.front = n.Content[0]
		} else if len(n.Content) > 0 {
			return nil, errors.New("front matter is not a map")
		}
	}
	return d, nil
}

// Bytes writes the page back, with the line endings it had.
func (d *Doc) Bytes() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("---\n")
	if len(d.front.Content) > 0 {
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(d.front); err != nil {
			return nil, err
		}
		_ = enc.Close()
	}
	buf.WriteString("---\n")
	buf.WriteString(d.Body)
	out := buf.Bytes()
	if d.crlf {
		out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	return out, nil
}

func (d *Doc) find(key string) int {
	return findKey(d.front, key)
}

func findKey(m *yaml.Node, key string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

// Has reports whether the key is set.
func (d *Doc) Has(key string) bool { return d.find(key) >= 0 }

// Get decodes a value into v; false when the key is missing or does not fit.
func (d *Doc) Get(key string, v any) bool {
	i := d.find(key)
	if i < 0 {
		return false
	}
	return d.front.Content[i+1].Decode(v) == nil
}

// String returns a scalar value as text.
func (d *Doc) String(key string) string {
	var s string
	if i := d.find(key); i >= 0 && d.front.Content[i+1].Kind == yaml.ScalarNode {
		s = d.front.Content[i+1].Value
	}
	return s
}

// Set replaces or adds a key, keeping the old value's style (quoting, flow lists).
func (d *Doc) Set(key string, v any) error { return setKey(d.front, key, v) }

func setKey(m *yaml.Node, key string, v any) error {
	n := &yaml.Node{}
	if err := n.Encode(v); err != nil {
		return err
	}
	if i := findKey(m, key); i >= 0 {
		old := m.Content[i+1]
		keepStyle(old, n)
		n.HeadComment, n.LineComment, n.FootComment = old.HeadComment, old.LineComment, old.FootComment
		m.Content[i+1] = n
		return nil
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, n)
	return nil
}

const quotes = yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle

// keepStyle gives a new value the look of the old one: flow lists and maps,
// quoted strings, all the way down.
func keepStyle(old, n *yaml.Node) {
	if old == nil || n == nil {
		return
	}
	switch {
	case old.Kind == yaml.ScalarNode && n.Kind == yaml.ScalarNode:
		if n.Tag == "!!str" && old.Tag == "!!str" && !strings.Contains(n.Value, "\n") {
			n.Style = old.Style & quotes
		}
	case old.Kind == n.Kind && n.Kind == yaml.SequenceNode:
		n.Style |= old.Style & yaml.FlowStyle
		if len(old.Content) > 0 {
			for _, c := range n.Content {
				keepStyle(old.Content[0], c)
			}
		}
	case old.Kind == n.Kind && n.Kind == yaml.MappingNode:
		n.Style |= old.Style & yaml.FlowStyle
		var oldKey *yaml.Node
		if len(old.Content) > 0 {
			oldKey = old.Content[0]
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			keepStyle(oldKey, n.Content[i])
			if j := findKey(old, n.Content[i].Value); j >= 0 {
				keepStyle(old.Content[j+1], n.Content[i+1])
			} else if len(old.Content) > 1 {
				keepStyle(old.Content[1], n.Content[i+1])
			}
		}
	}
}

// Delete removes a key.
func (d *Doc) Delete(key string) {
	if i := d.find(key); i >= 0 {
		d.front.Content = append(d.front.Content[:i], d.front.Content[i+2:]...)
	}
}

// SetOrDelete sets the key, or removes it when empty is true.
func (d *Doc) SetOrDelete(key string, v any, empty bool) error {
	if empty {
		d.Delete(key)
		return nil
	}
	return d.Set(key, v)
}

// SetList sets a list; an empty list removes the key unless it was there.
func (d *Doc) SetList(key string, v []string) error {
	if len(v) == 0 && !d.Has(key) {
		return nil
	}
	if v == nil {
		v = []string{}
	}
	if !d.Has(key) {
		// A new list looks like the page's other lists.
		for _, k := range []string{"shopCategories", "shopCollections", "shopTags", "images", "tags"} {
			if i := d.find(k); i >= 0 && d.front.Content[i+1].Kind == yaml.SequenceNode {
				n := &yaml.Node{}
				if err := n.Encode(v); err != nil {
					return err
				}
				keepStyle(d.front.Content[i+1], n)
				d.front.Content = append(d.front.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, n)
				return nil
			}
		}
	}
	return d.Set(key, v)
}
