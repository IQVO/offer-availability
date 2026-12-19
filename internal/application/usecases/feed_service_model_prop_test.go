package usecases_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/adapters/kafka/cloudevents"
	"github.com/claudioed/offer-availability/internal/adapters/outbound/kafka"
	"github.com/claudioed/offer-availability/internal/adapters/outbound/memory"
	"github.com/claudioed/offer-availability/internal/application/usecases"
	"github.com/claudioed/offer-availability/internal/application/views"
	"github.com/claudioed/offer-availability/internal/domain/catalog"
	"github.com/claudioed/offer-availability/internal/domain/feed"
	"github.com/claudioed/offer-availability/internal/domain/listing"
	"github.com/claudioed/offer-availability/internal/domain/nodestatus"
)

// The application-layer model test of the main use case, ApplyInventoryFeed (ADR 0002, A9-A11,
// G23), over the memory adapters. The feedId is the command's idempotency key: an APPLIED or
// SUPERSEDED feedId sent again is ErrFeedAlreadyApplied and publishes nothing; a FAILED one is
// evaluated again. The model predicts the stored feed, every listing, the node's mark and the
// CloudEvents the outbox publishes (type, subject, count, quantities), read back through the
// real Kafka encoder and the CloudEvents decoder.

var fsEpoch = time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)

const (
	fsTypeLAC     = "com.retailnetwork.commerce.offer-availability.listing.ListingAvailabilityChanged"
	fsTypeApplied = "com.retailnetwork.commerce.offer-availability.inventoryfeed.InventoryFeedApplied"
)

type fsListing struct {
	node    listing.NodeID
	qty     int
	basis   listing.Basis
	asOf    time.Time
	feedID  string
	version int64
}

type fsFeed struct {
	view views.InventoryFeed
}

// fsEvent is one published CloudEvent as the model predicts it.
type fsEvent struct {
	Type    string
	Subject string
	Qty     int
}

type fsHarness struct {
	ctx      context.Context
	store    *memory.Store
	clock    *memory.Clock
	uc       *usecases.ApplyInventoryFeed
	enc      *kafka.Encoder
	listings map[listing.ID]*fsListing
	ids      []listing.ID // creation order
	feeds    map[feed.ID]*fsFeed
	marks    map[listing.NodeID]time.Time
	seen     int // outbox events already checked
	sent     []usecases.ApplyInventoryFeedCommand
	cov      *modelCoverage
}

func newFSHarness(t *rapid.T, cov *modelCoverage) *fsHarness {
	s := memory.NewStore()
	h := &fsHarness{
		ctx: context.Background(), store: s, clock: memory.NewClock(fsEpoch), listings: map[listing.ID]*fsListing{},
		feeds: map[feed.ID]*fsFeed{}, marks: map[listing.NodeID]time.Time{}, cov: cov,
	}
	n := 0
	h.enc = &kafka.Encoder{NewID: func() string { n++; return fmt.Sprintf("ce-%d", n) }}
	d := usecases.Deps{
		Catalog: s.Catalog(), Listings: s.Listings(), Feeds: s.Feeds(), Marks: s.Marks(), Nodes: s.Nodes(), Sellers: s.Sellers(),
		Inbox: s.Inbox(), Outbox: s.Outbox(), UoW: s.UnitOfWork(), Clock: h.clock, IDs: &memory.SequentialIDs{},
		FeedChunkSize: rapid.IntRange(1, 4).Draw(t, "chunk"),
	}
	h.uc = usecases.NewApplyInventoryFeed(d)
	h.seed(t, d)
	return h
}

// seed creates the items and listings through the real use cases: 1-4 listings on node-1 and
// one on node-2 (a feed for node-1 must never touch it).
func (h *fsHarness) seed(t *rapid.T, d usecases.Deps) {
	for _, node := range []nodestatus.ID{"node-1", "node-2"} {
		v, err := nodestatus.New(node, nodestatus.StatusActive, fsEpoch)
		if err != nil || h.store.Nodes().Save(h.ctx, v) != nil {
			t.Fatalf("seed node %s: %v", node, err)
		}
	}
	k := rapid.IntRange(1, 4).Draw(t, "listings")
	for i := range k + 1 {
		item, err := usecases.NewCreateCatalogItem(d).Execute(h.ctx, usecases.CreateCatalogItemCommand{Title: fmt.Sprintf("Item %d", i), LengthMm: 1, WidthMm: 1, HeightMm: 1, WeightG: 1})
		if err != nil {
			t.Fatalf("seed item: %v", err)
		}
		node := listing.NodeID("node-1")
		if i == k {
			node = "node-2"
		}
		l, err := usecases.NewCreateListing(d).Execute(h.ctx, usecases.CreateListingCommand{CatalogItemID: catalogIDOf(item), NodeID: node})
		if err != nil {
			t.Fatalf("seed listing: %v", err)
		}
		id := listing.ID(l.ListingID)
		h.listings[id] = &fsListing{node: node, basis: listing.BasisUnknown, version: 1}
		h.ids = append(h.ids, id)
	}
	h.seen = len(h.store.Outbox().Events())
}

// drawCommand draws a feed request: a small pool of feedIds (so ids are re-sent), mostly
// node-1, lines naming known listings, the node-2 one or an unknown id, quantities with a
// rare negative one, and now and then a malformed request.
func (h *fsHarness) drawCommand(t *rapid.T) usecases.ApplyInventoryFeedCommand {
	cmd := usecases.ApplyInventoryFeedCommand{
		FeedID:     feed.ID(fmt.Sprintf("F%d", rapid.IntRange(1, 10).Draw(t, "feedId"))),
		NodeID:     rapid.SampledFrom([]listing.NodeID{"node-1", "node-1", "node-1", "node-1", "node-2"}).Draw(t, "node"),
		FullUpdate: rapid.Bool().Draw(t, "full"),
		AsOf:       fsEpoch.Add(time.Duration(rapid.IntRange(1, 15).Draw(t, "asOf")) * time.Minute),
	}
	if mark := h.marks[cmd.NodeID]; !mark.IsZero() && rapid.IntRange(0, 1).Draw(t, "atMark") == 0 {
		cmd.AsOf = mark // the boundary: not superseded, but every listing it touched is stale
	}
	pool := append(append([]listing.ID(nil), h.ids...), "lst-zz")
	picked := rapid.SliceOfNDistinct(rapid.SampledFrom(pool), 0, 3, func(id listing.ID) listing.ID { return id }).Draw(t, "lines")
	for _, id := range picked {
		if id == "lst-zz" && rapid.IntRange(0, 2).Draw(t, "keepUnknown") > 0 {
			continue
		}
		qty := rapid.IntRange(0, 20).Draw(t, "qty")
		if rapid.IntRange(0, 9).Draw(t, "negative") == 0 {
			qty = -1
		}
		basis := rapid.SampledFrom([]listing.Basis{listing.BasisPhysical, listing.BasisThroughputConstrained}).Draw(t, "basis")
		cmd.Lines = append(cmd.Lines, feed.Line{ListingID: id, Qty: qty, Basis: basis})
	}
	switch rapid.IntRange(0, 11).Draw(t, "malformed") {
	case 0:
		cmd.AsOf = time.Time{}
	case 1:
		if len(cmd.Lines) > 0 {
			cmd.Lines = append(cmd.Lines, cmd.Lines[0])
		}
	}
	if len(cmd.Lines) == 0 && !cmd.FullUpdate && rapid.Bool().Draw(t, "keepEmptyPartial") {
		cmd.FullUpdate = true
	}
	return cmd
}

func (h *fsHarness) send(t *rapid.T) {
	h.execute(t, h.drawCommand(t))
}

// replay re-sends a command already sent: the feedId is the idempotency key.
func (h *fsHarness) replay(t *rapid.T) {
	if len(h.sent) == 0 {
		h.send(t)
		return
	}
	h.execute(t, rapid.SampledFrom(h.sent).Draw(t, "replayed"))
}

func (h *fsHarness) execute(t *rapid.T, cmd usecases.ApplyInventoryFeedCommand) {
	h.clock.Advance(time.Minute)
	now := h.clock.Now()
	p := h.predict(cmd, now)
	h.cov.hit(p.label)
	res, err := h.uc.Execute(h.ctx, cmd)
	if !errors.Is(err, p.err) || (p.err == nil) != (err == nil) {
		t.Fatalf("%s: Execute(%+v) error %v, want %v", p.label, cmd, err, p.err)
	}
	if p.err == nil {
		h.sent = append(h.sent, cmd)
		p.commit(h)
		want := usecases.FeedResult{Feed: h.feeds[cmd.FeedID].view}
		if !reflect.DeepEqual(res.Feed, want.Feed) || !errors.Is(res.Failure, p.failure) || (p.failure == nil) != (res.Failure == nil) {
			t.Fatalf("%s: result %+v (failure %v), want %+v (failure %v)", p.label, res.Feed, res.Failure, want.Feed, p.failure)
		}
	}
	h.checkPublished(t, p.label, p.events)
}

// checkPublished decodes the outbox events this command appended through the real encoder
// and the CloudEvents 1.0 decoder and compares type, subject and quantity with the model.
func (h *fsHarness) checkPublished(t *rapid.T, label string, want []fsEvent) {
	all := h.store.Outbox().Events()
	fresh := all[h.seen:]
	h.seen = len(all)
	msgs, err := h.enc.Encode(fresh...)
	if err != nil {
		t.Fatalf("%s: encode: %v", label, err)
	}
	got := make([]fsEvent, 0, len(msgs))
	for i, m := range msgs {
		e, err := cloudevents.Decode(m.Value)
		if err != nil {
			t.Fatalf("%s: not a CloudEvent: %v", label, err)
		}
		qty := 0
		if lac, ok := fresh[i].(listing.ListingAvailabilityChanged); ok {
			qty = lac.AvailableQty
		}
		got = append(got, fsEvent{Type: e.Type(), Subject: e.Subject(), Qty: qty})
	}
	if len(want) == 0 && len(got) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: published\n got %+v\nwant %+v", label, got, want)
	}
}

func (h *fsHarness) check(t *rapid.T) {
	for _, id := range h.ids {
		l, err := h.store.Listings().Get(h.ctx, id)
		if err != nil {
			t.Fatalf("listing %s: %v", id, err)
		}
		m := h.listings[id]
		got := l.Snapshot()
		if got.Qty != m.qty || got.Basis != m.basis || !got.AsOf.Equal(m.asOf) || got.FeedID != m.feedID || got.Version != m.version || got.NodeID != m.node {
			t.Fatalf("listing %s = %+v, model %+v", id, got, *m)
		}
	}
	for id, m := range h.feeds {
		f, err := h.store.Feeds().Get(h.ctx, id)
		if err != nil || !reflect.DeepEqual(views.InventoryFeedFrom(f), m.view) {
			t.Fatalf("feed %s = %+v (%v), model %+v", id, f, err, m.view)
		}
	}
	if _, err := h.store.Feeds().Get(h.ctx, "F99"); err == nil {
		t.Fatalf("a feed nobody sent is stored")
	}
}

func (h *fsHarness) state() string { return fmt.Sprintf("%d-feeds", len(h.feeds)) }

func catalogIDOf(v views.CatalogItem) catalog.ID { return catalog.ID(v.CatalogItemID) }

func runFeedServiceModel(t *rapid.T, cov *modelCoverage) {
	h := newFSHarness(t, cov)
	cov.repeat(t, map[string]func(*rapid.T){"send": h.send, "send2": h.send, "replay": h.replay}, h.check, h.state)
}

// TestApplyInventoryFeedServiceModelProp drives ApplyInventoryFeed with random feeds and
// re-sent feedIds against the model above.
func TestApplyInventoryFeedServiceModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runFeedServiceModel(t, nil) })
}

// TestApplyInventoryFeedServiceModelPropCoverage: every outcome of the use case is reached.
func TestApplyInventoryFeedServiceModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	rapid.Check(t, func(t *rapid.T) { runFeedServiceModel(t, cov) })
	cov.require(t, []string{"1-feeds", "3-feeds"},
		"invalid", "already-applied", "superseded", "failed-not-on-node", "failed-negative", "applied", "applied-stale",
		"applied-zeroed", "resubmit-other-node", "resubmit-applied")
}
