package mcp

import (
	"strings"
	"testing"
)

// FuzzParseCatalogItemURI: an accepted URI names a non-empty id without a slash and
// rebuilds to the same URI, so what a client sends is exactly what was parsed;
// everything else is an error that carries no id.
func FuzzParseCatalogItemURI(f *testing.F) {
	for _, s := range []string{
		"", "warehouse://offer-availability/catalog/item-1", "warehouse://offer-availability/catalog/",
		"warehouse://offer-availability/catalog/a/b", "warehouse://offer-availability/catalog//",
		"http://x/catalog/item-1", "warehouse://offer-availability/catalog", "warehouse://offer-availability/catalog/\x00",
	} {
		f.Add(s)
	}
	const prefix = "warehouse://offer-availability/catalog/"
	f.Fuzz(func(t *testing.T, uri string) {
		id, err := parseCatalogItemURI(uri)
		if err != nil {
			if id != "" {
				t.Fatalf("parseCatalogItemURI(%q) returned id %q together with an error", uri, id)
			}
			return
		}
		if id == "" || strings.Contains(id, "/") {
			t.Fatalf("parseCatalogItemURI(%q) accepted the unusable id %q", uri, id)
		}
		if prefix+id != uri {
			t.Fatalf("parseCatalogItemURI(%q) = %q, which rebuilds to %q", uri, id, prefix+id)
		}
	})
}
