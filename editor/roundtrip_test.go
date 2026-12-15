package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShopYAMLUntouched(t *testing.T) {
	src, err := os.ReadFile("../exampleSite/data/shop.yaml")
	if err != nil {
		t.Skip(err)
	}
	s := &Site{Dir: t.TempDir(), Languages: []string{"fr", "en"}}
	write(t, s.Dir, "data/shop.yaml", string(src))
	write(t, s.Dir, "content/fr/x.md", "---\ntitle: x\n---\n")
	if err := s.SaveTerm("collection", "", Term{ID: "noel", Title: map[string]string{"fr": "Noël", "en": "Christmas"}}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(s.Dir, "data/shop.yaml"))
	// Only the two new lines differ.
	if strings.Count(string(got), "\n") != strings.Count(string(src), "\n")+2 ||
		!strings.Contains(string(got), "    - id: noel\n      title: {fr: Noël, en: Christmas}\n") ||
		!strings.HasPrefix(string(got), string(src[:strings.Index(string(src), "catalog:")])) {
		t.Fatalf("shop.yaml changed beyond the catalog:\n%s", got)
	}
}
