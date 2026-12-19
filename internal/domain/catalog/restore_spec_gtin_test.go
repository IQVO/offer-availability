package catalog

import (
	"testing"
	"time"

	"github.com/claudioed/offer-availability/internal/domain/shared/gs1"
)

// TestRestoreKeepsTheGTINInTheSpec is the shrunk counterexample of TestCatalogItemModelProp:
// an item created with identifiers.gtin, stored and restored, returned a Spec() whose GTIN
// was zero while GTIN() still had it, so Restore(Snapshot(x)) was not x.
func TestRestoreKeepsTheGTINInTheSpec(t *testing.T) {
	g, err := gs1.NewGTIN("0304109000001")
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Title: "Bottle", LengthMm: 270, WidthMm: 75, HeightMm: 75, WeightG: 340, GTIN: g}
	it, _, err := Create("item-1", spec, time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	back, err := RestorePackaged(it.Snapshot(), it.PackLevels())
	if err != nil {
		t.Fatal(err)
	}
	if back.Spec() != spec || back.GTIN() != g {
		t.Fatalf("restored Spec() = %+v, GTIN() = %v; want %+v", back.Spec(), back.GTIN(), spec)
	}
}
