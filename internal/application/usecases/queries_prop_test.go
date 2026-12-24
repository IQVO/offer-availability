package usecases_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/adapters/outbound/memory"
	"github.com/claudioed/offer-availability/internal/application/usecases"
	"github.com/claudioed/offer-availability/internal/domain/listing"
	"github.com/claudioed/offer-availability/internal/domain/shared"
)

// seedPropListings stores one listing per drawn number (unique owner, so the one-per-(item,node,owner)
// rule never trips) and returns what was stored.
func seedPropListings(t *rapid.T, store *memory.Store) []listing.Snapshot {
	pool := rapid.SliceOfNDistinct(rapid.IntRange(0, 40), 0, 14, func(n int) int { return n }).Draw(t, "ids")
	var all []listing.Snapshot
	for _, n := range pool {
		node := listing.NodeID(fmt.Sprintf("node-%d", n%3))
		item := listing.ItemID(fmt.Sprintf("item-%d", n%2))
		l, _, err := listing.CreateOwned(listing.ID(fmt.Sprintf("lst-%02d", n)), item, node, listing.OwnerRef(fmt.Sprintf("S-%d", n)), listing.Sellability{NodeActive: true}, time.Unix(0, 0))
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if err := store.Listings().Save(context.Background(), l); err != nil {
			t.Fatalf("Save: %v", err)
		}
		all = append(all, l.Snapshot())
	}
	return all
}

// walkPropPages follows nextCursor to the end, checking each page against its contract, and
// returns the ids visited.
func walkPropPages(t *rapid.T, q *usecases.ListListings, query usecases.ListListingsQuery, limit, total int) []string {
	var got []string
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > total+1 {
			t.Fatalf("the cursor never ends: %v after %d pages", got, pages)
		}
		query.Page = usecases.PageQuery{Limit: &limit, After: cursor}
		page, err := q.Execute(context.Background(), query)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		for _, l := range page.Items {
			got = append(got, l.ListingID)
		}
		more := len(page.Items) == limit && len(got) < total
		if len(page.Items) > limit || (page.NextCursor != "") != more {
			t.Fatalf("page of %d (limit %d) with cursor %q after %d of %d", len(page.Items), limit, page.NextCursor, len(got), total)
		}
		if page.NextCursor == "" {
			return got
		}
		if last := page.Items[len(page.Items)-1].ListingID; page.NextCursor != last {
			t.Fatalf("cursor %q is not the last id %q of the page", page.NextCursor, last)
		}
		cursor = page.NextCursor
	}
}

// TestListListingsKeysetPaginationProp: following nextCursor through ListListings, whatever the
// insertion order, filter and page size, visits exactly the matching listings once each in id
// order; every page but the last is full, the cursor is the page's last id and the last page has
// none; a page size outside 1..MaxLimit is a validation error.
func TestListListingsKeysetPaginationProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		store := memory.NewStore()
		all := seedPropListings(t, store)
		query := usecases.ListListingsQuery{
			NodeID:        rapid.SampledFrom([]listing.NodeID{"", "node-0", "node-1", "node-9"}).Draw(t, "node"),
			CatalogItemID: rapid.SampledFrom([]listing.ItemID{"", "item-0", "item-1"}).Draw(t, "item"),
		}
		var want []string
		for _, s := range all {
			if (query.NodeID == "" || s.NodeID == query.NodeID) && (query.CatalogItemID == "" || s.ItemID == query.CatalogItemID) {
				want = append(want, string(s.ID))
			}
		}
		slices.Sort(want)
		q := usecases.NewListListings(store.Listings())
		if got := walkPropPages(t, q, query, rapid.IntRange(1, 6).Draw(t, "limit"), len(want)); !slices.Equal(got, want) {
			t.Fatalf("pages visited %v, want %v", got, want)
		}
		for _, bad := range []int{-1, 0, usecases.MaxLimit + 1} {
			if _, err := q.Execute(context.Background(), usecases.ListListingsQuery{Page: usecases.PageQuery{Limit: &bad}}); !errors.Is(err, shared.ErrValidation) {
				t.Fatalf("limit %d: err = %v, want a validation error", bad, err)
			}
		}
	})
}
