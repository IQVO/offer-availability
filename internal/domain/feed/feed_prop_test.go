package feed

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/domain/listing"
)

const propNode = listing.NodeID("node-1")

var propEpoch = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

// propWorld is the listings a feed run loads: some on the feed's node (with a random current
// availability), some on another node that must never be touched.
type propWorld struct {
	listings map[listing.ID]*listing.Listing
	onNode   []listing.ID
	offNode  []listing.ID
}

func propMinute(m int) time.Time { return propEpoch.Add(time.Duration(m) * time.Minute) }

func drawPropWorld(t *rapid.T) propWorld {
	w := propWorld{listings: map[listing.ID]*listing.Listing{}}
	n := rapid.IntRange(1, 6).Draw(t, "listings")
	for i := range n {
		node := propNode
		if rapid.IntRange(0, 4).Draw(t, "decoy") == 0 {
			node = "node-2"
		}
		id := listing.ID(fmt.Sprintf("lst-%d", i))
		l, _, err := listing.Create(id, "item-1", node, listing.Sellability{NodeActive: true}, propEpoch)
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if m := rapid.IntRange(0, 6).Draw(t, "seedAsOf"); m > 0 {
			qty := rapid.IntRange(0, 30).Draw(t, "seedQty")
			if _, err := l.ApplyAvailability(qty, listing.BasisPhysical, propMinute(m), "feed-0", propEpoch); err != nil {
				t.Fatalf("seed ApplyAvailability: %v", err)
			}
		}
		w.listings[id] = l
		if node == propNode {
			w.onNode = append(w.onNode, id)
		} else {
			w.offNode = append(w.offNode, id)
		}
	}
	return w
}

func (w propWorld) snapshots() map[listing.ID]listing.Snapshot {
	out := make(map[listing.ID]listing.Snapshot, len(w.listings))
	for id, l := range w.listings {
		out[id] = l.Snapshot()
	}
	return out
}

func drawPropSubmission(t *rapid.T, w propWorld) Submission {
	ids := make([]listing.ID, 0, len(w.listings))
	for id := range w.listings {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	picked := rapid.SliceOfNDistinct(rapid.SampledFrom(ids), 0, len(ids), func(id listing.ID) listing.ID { return id }).Draw(t, "lines")
	full := rapid.Bool().Draw(t, "full")
	if len(picked) == 0 && !full {
		full = true
	}
	lines := make([]Line, 0, len(picked))
	for _, id := range picked {
		lines = append(lines, Line{ListingID: id, Qty: rapid.IntRange(-1, 30).Draw(t, "qty"), Basis: listing.BasisPhysical})
	}
	sub, err := NewSubmission("feed-1", propNode, full, propMinute(rapid.IntRange(1, 8).Draw(t, "asOf")), lines)
	if err != nil {
		t.Fatalf("NewSubmission: %v", err)
	}
	return sub
}

// wantRefused is the model of the validate-first rule: the first offending line decides, and a
// listing that is not on the feed's node (or not loaded) beats a negative quantity on that line.
func (w propWorld) wantRefused(sub Submission) error {
	for _, line := range sub.Lines {
		if l, ok := w.listings[line.ListingID]; !ok || l.NodeID() != propNode {
			return ErrListingNotOnNode
		}
		if line.Qty < 0 {
			return listing.ErrNegativeAvailability
		}
	}
	return nil
}

// wantAfter is the model of the success case, listing by listing (A10): a line applies unless it
// is stale; a full feed zeroes the omitted listings of the node that hold stock and are not newer.
func (w propWorld) wantAfter(sub Submission, before map[listing.ID]listing.Snapshot) (map[listing.ID]listing.Snapshot, Result) {
	want := make(map[listing.ID]listing.Snapshot, len(before))
	for id, s := range before {
		want[id] = s
	}
	var res Result
	covered := map[listing.ID]bool{}
	for _, line := range sub.Lines {
		covered[line.ListingID] = true
		s := before[line.ListingID]
		if !s.AsOf.IsZero() && !sub.AsOf.After(s.AsOf) {
			res.Stale++
			continue
		}
		res.Applied++
		s.Qty, s.Basis, s.AsOf, s.FeedID, s.Version = line.Qty, line.Basis, sub.AsOf, string(sub.ID), s.Version+1
		want[line.ListingID] = s
	}
	if !sub.Full {
		return want, res
	}
	for id, s := range before {
		if covered[id] || s.NodeID != propNode || s.Qty == 0 || (!s.AsOf.IsZero() && !sub.AsOf.After(s.AsOf)) {
			continue
		}
		res.Zeroed++
		s.Qty, s.AsOf, s.FeedID, s.Version = 0, sub.AsOf, string(sub.ID), s.Version+1
		want[id] = s
	}
	return want, res
}

// TestFeedApplyModelProp checks Apply against the documented rules for random worlds and feeds:
// a refused feed changes nothing; an applied one changes exactly the listings the model names, with
// the counters, the changed set and the events agreeing; a partial feed never zeroes; a listing of
// another node is never touched; and applying the same asOf again is a no-op (all stale).
func TestFeedApplyModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := drawPropWorld(t)
		sub := drawPropSubmission(t, w)
		before := w.snapshots()
		res, err := Receive(sub, propEpoch).Apply(sub, w.listings, propEpoch)
		if want := w.wantRefused(sub); want != nil {
			if !errors.Is(err, want) {
				t.Fatalf("Apply error %v, want %v", err, want)
			}
			if got := w.snapshots(); !snapshotsEqual(got, before) {
				t.Fatalf("a refused feed changed the listings:\n%+v\n%+v", before, got)
			}
			return
		}
		if err != nil {
			t.Fatalf("Apply: %v", err)
		}
		w.checkApplied(t, sub, before, res)
		res2, err := Receive(sub, propEpoch).Apply(sub, w.listings, propEpoch)
		if err != nil || res2.Applied != 0 || res2.Zeroed != 0 || res2.Stale != len(sub.Lines) || len(res2.Changed) != 0 {
			t.Fatalf("applying the same feed twice is not idempotent: %+v, %v", res2, err)
		}
	})
}

// checkApplied compares a successful Apply with the model.
func (w propWorld) checkApplied(t *rapid.T, sub Submission, before map[listing.ID]listing.Snapshot, res Result) {
	wantSnaps, wantRes := w.wantAfter(sub, before)
	if got := w.snapshots(); !snapshotsEqual(got, wantSnaps) {
		t.Fatalf("listings after the feed:\n got %+v\nwant %+v", got, wantSnaps)
	}
	if res.Applied != wantRes.Applied || res.Stale != wantRes.Stale || res.Zeroed != wantRes.Zeroed {
		t.Fatalf("counters %d/%d/%d, want %d/%d/%d", res.Applied, res.Stale, res.Zeroed, wantRes.Applied, wantRes.Stale, wantRes.Zeroed)
	}
	if res.Applied+res.Stale != len(sub.Lines) || len(res.Changed) != res.Applied+res.Zeroed || len(res.Events) != len(res.Changed) {
		t.Fatalf("counters %+v do not add up for %d lines", res, len(sub.Lines))
	}
	if !sub.Full && res.Zeroed != 0 {
		t.Fatalf("a partial feed zeroed %d listings", res.Zeroed)
	}
	for _, id := range w.offNode {
		if w.listings[id].Snapshot() != before[id] {
			t.Fatalf("a listing of another node changed: %s", id)
		}
	}
}

func snapshotsEqual(a, b map[listing.ID]listing.Snapshot) bool {
	if len(a) != len(b) {
		return false
	}
	for id, s := range a {
		if o, ok := b[id]; !ok || s != o {
			return false
		}
	}
	return true
}

// TestNewSubmissionProp: an accepted submission has unique listings, no more than MaxLines, at
// least one line when partial, and owns its lines (changing the caller's slice afterwards does
// not change it).
func TestNewSubmissionProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 8).Draw(t, "n")
		lines := make([]Line, n)
		for i := range lines {
			id := rapid.SampledFrom([]listing.ID{"a", "b", "c", "d", "bad id", ""}).Draw(t, "id")
			lines[i] = Line{ListingID: id, Qty: rapid.IntRange(-2, 10).Draw(t, "qty"), Basis: listing.BasisPhysical}
		}
		full := rapid.Bool().Draw(t, "full")
		sub, err := NewSubmission("feed-1", propNode, full, propEpoch, lines)
		seen := map[listing.ID]bool{}
		dup, badID := false, false
		for _, l := range lines {
			dup = dup || seen[l.ListingID]
			badID = badID || !l.ListingID.Valid()
			seen[l.ListingID] = true
		}
		wantErr := dup || badID || (n == 0 && !full)
		if (err != nil) != wantErr {
			t.Fatalf("NewSubmission(full=%v, %+v) err = %v, want an error: %v", full, lines, err, wantErr)
		}
		if err != nil {
			return
		}
		if n > 0 {
			lines[0].Qty += 1000
			if sub.Lines[0].Qty == lines[0].Qty {
				t.Fatalf("the submission aliases the caller's lines")
			}
		}
	})
}
