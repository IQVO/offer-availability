package usecases_test

import (
	"slices"
	"time"

	"github.com/claudioed/offer-availability/internal/application/usecases"
	"github.com/claudioed/offer-availability/internal/application/views"
	"github.com/claudioed/offer-availability/internal/domain/feed"
	"github.com/claudioed/offer-availability/internal/domain/listing"
	"github.com/claudioed/offer-availability/internal/domain/shared"
)

// fsPrediction is what the model says one ApplyInventoryFeed call does: its error, the
// failure the result carries, the CloudEvents it publishes, and commit, which moves the
// model once the call succeeded.
type fsPrediction struct {
	label   string
	err     error
	failure error
	events  []fsEvent
	commit  func(h *fsHarness)
}

// fsMalformed is NewSubmission's rule, written from its doc: an asOf, a line per listing at
// most once, and a partial feed has a line.
func fsMalformed(cmd usecases.ApplyInventoryFeedCommand) bool {
	seen := map[listing.ID]bool{}
	for _, l := range cmd.Lines {
		if seen[l.ListingID] {
			return true
		}
		seen[l.ListingID] = true
	}
	return cmd.AsOf.IsZero() || (len(cmd.Lines) == 0 && !cmd.FullUpdate)
}

func (h *fsHarness) predict(cmd usecases.ApplyInventoryFeedCommand, now time.Time) fsPrediction {
	if fsMalformed(cmd) {
		return fsPrediction{label: "invalid", err: shared.ErrValidation}
	}
	prev, known := h.feeds[cmd.FeedID]
	switch {
	case known && (prev.view.State == string(feed.StateApplied) || prev.view.State == string(feed.StateSuperseded)):
		return fsPrediction{label: "already-applied", err: feed.ErrFeedAlreadyApplied}
	case known && prev.view.NodeID != string(cmd.NodeID):
		return fsPrediction{label: "resubmit-other-node", err: shared.ErrValidation}
	}
	v := views.InventoryFeed{FeedID: string(cmd.FeedID), NodeID: string(cmd.NodeID), FullUpdate: cmd.FullUpdate,
		AsOf: cmd.AsOf.UTC(), LineCount: len(cmd.Lines), ReceivedAt: now.UTC()}
	if mark := h.marks[cmd.NodeID]; !mark.IsZero() && cmd.AsOf.Before(mark) {
		v.State = string(feed.StateSuperseded)
		return fsPrediction{label: "superseded", commit: func(h *fsHarness) { h.feeds[cmd.FeedID] = &fsFeed{view: v} }}
	}
	if label, code, cause := h.firstBadLine(cmd); cause != nil {
		v.State, v.FailureCode = string(feed.StateFailed), code
		return fsPrediction{label: label, failure: cause, commit: func(h *fsHarness) { h.feeds[cmd.FeedID] = &fsFeed{view: v} }}
	}
	p := h.predictApplied(cmd, v, now)
	if known {
		h.cov.hit("resubmit-applied")
	}
	return p
}

// firstBadLine is the validate-first rule: the first line naming no listing of the node, or
// carrying a negative quantity, fails the feed.
func (h *fsHarness) firstBadLine(cmd usecases.ApplyInventoryFeedCommand) (string, string, error) {
	for _, line := range cmd.Lines {
		if l, ok := h.listings[line.ListingID]; !ok || l.node != cmd.NodeID {
			return "failed-not-on-node", feed.CodeListingNotOnNode, feed.ErrListingNotOnNode
		}
		if line.Qty < 0 {
			return "failed-negative", feed.CodeNegativeAvailability, listing.ErrNegativeAvailability
		}
	}
	return "", "", nil
}

type fsChange struct {
	id  listing.ID
	qty int
	bas listing.Basis
}

// predictApplied: each line replaces a listing's availability unless the listing already has
// an asOf at or after the feed's (stale); a full feed then zeroes, in id order, the node's
// other listings that hold stock and are older; the events are one ListingAvailabilityChanged
// per change, then InventoryFeedApplied.
func (h *fsHarness) predictApplied(cmd usecases.ApplyInventoryFeedCommand, v views.InventoryFeed, now time.Time) fsPrediction {
	asOf := cmd.AsOf.UTC()
	fresh := func(l *fsListing) bool { return l.asOf.IsZero() || asOf.After(l.asOf) }
	var changes []fsChange
	covered := map[listing.ID]bool{}
	for _, line := range cmd.Lines {
		covered[line.ListingID] = true
		if fresh(h.listings[line.ListingID]) {
			changes = append(changes, fsChange{line.ListingID, line.Qty, line.Basis})
			v.AppliedCount++
		} else {
			v.StaleCount++
		}
	}
	if cmd.FullUpdate {
		ids := slices.Clone(h.ids)
		slices.Sort(ids)
		for _, id := range ids {
			if l := h.listings[id]; !covered[id] && l.node == cmd.NodeID && l.qty > 0 && fresh(l) {
				changes = append(changes, fsChange{id, 0, l.basis})
				v.ZeroedCount++
			}
		}
	}
	at := now.UTC()
	v.State, v.AppliedAt = string(feed.StateApplied), &at
	events := make([]fsEvent, 0, len(changes)+1)
	for _, c := range changes {
		events = append(events, fsEvent{Type: fsTypeLAC, Subject: string(c.id), Qty: c.qty})
	}
	events = append(events, fsEvent{Type: fsTypeApplied, Subject: string(cmd.FeedID)})
	h.hitApplied(v)
	return fsPrediction{label: "applied", events: events, commit: func(h *fsHarness) {
		for _, c := range changes {
			l := h.listings[c.id]
			l.qty, l.basis, l.asOf, l.feedID = c.qty, c.bas, asOf, string(cmd.FeedID)
			l.version++
		}
		if asOf.After(h.marks[cmd.NodeID]) {
			h.marks[cmd.NodeID] = asOf
		}
		h.feeds[cmd.FeedID] = &fsFeed{view: v}
	}}
}

func (h *fsHarness) hitApplied(v views.InventoryFeed) {
	h.cov.hit("applied")
	if v.StaleCount > 0 {
		h.cov.hit("applied-stale")
	}
	if v.ZeroedCount > 0 {
		h.cov.hit("applied-zeroed")
	}
}
