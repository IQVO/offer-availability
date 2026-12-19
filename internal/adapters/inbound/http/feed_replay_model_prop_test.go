package http

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/adapters/outbound/memory"
)

// The Idempotency-Key model test of POST /inventory-feeds (ADR 0016): the REAL router and the
// REAL Idempotency-Key middleware (over memPool, the in-memory transactional pool of the
// replay-class suite), in front of the real use cases over the memory store. The model is a
// map key -> the request it was first used with and the answer it got; a key is "held" when
// the middleware stored that answer. Postconditions: a 2xx is always held and a 5xx never; a
// held key with the same request replays the identical status and body with
// Idempotency-Replayed: true and changes nothing (no outbox event, no aggregate write); a held
// key with another request is 409 idempotency-key-reused and changes nothing; a key that is
// not held runs the request again; a missing or malformed key is refused before anything runs.

type keyedAnswer struct {
	body   string // the request body the key was first used with
	status int
	resp   []byte
	held   bool
}

type replayHarness struct {
	store    *memory.Store
	pool     *memPool
	handler  http.Handler
	listings []string
	keys     map[string]*keyedAnswer
	order    []string
	n        int
	cov      *feedReplayCoverage
}

// feedReplayCoverage counts the outcomes across one rapid.Check run (Hughes section 4).
type feedReplayCoverage struct{ hits map[string]int }

func (c *feedReplayCoverage) hit(s string) {
	if c != nil {
		c.hits[s]++
	}
}

// newKeyedFeedRouter is newRig's server behind the real Idempotency-Key middleware.
func newKeyedFeedRouter(t *testing.T, r *rig, pool *memPool) http.Handler {
	t.Helper()
	srv := *r.server
	bind := func(ctx context.Context, tx pgx.Tx) context.Context { return context.WithValue(ctx, txCtxKey{}, tx) }
	srv.Idempotency = requireKey(pool, bind)
	h, err := NewRouter(&srv)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *replayHarness) post(key, body string) (int, http.Header, []byte) {
	req := httptest.NewRequest(http.MethodPost, "/inventory-feeds", strings.NewReader(body))
	if key != "" {
		req.Header.Set(IdempotencyKeyHeader, key)
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec.Code, rec.Header(), rec.Body.Bytes()
}

// drawBody draws one feed request from a small set, so feedIds and bodies repeat: lines on the
// seeded listings (positive, zero or negative quantities), an unknown listing, a malformed body.
func (h *replayHarness) drawBody(t *rapid.T) string {
	if rapid.IntRange(0, 9).Draw(t, "malformed") == 0 {
		return rapid.SampledFrom([]string{`{}`, `{"feedId":"F1"`, `{"feedId":"F1","nodeId":"node-1","fullUpdate":true,"asOf":"2026-10-23T12:00:00Z"}`}).Draw(t, "bad")
	}
	line := func(id string, qty int) string {
		return fmt.Sprintf(`{"listingId":%q,"availableQty":%d,"basis":"PHYSICAL"}`, id, qty)
	}
	var lines []string
	for _, id := range h.listings {
		if rapid.Bool().Draw(t, "line") {
			lines = append(lines, line(id, rapid.SampledFrom([]int{0, 3, 7, -1}).Draw(t, "qty")))
		}
	}
	if rapid.IntRange(0, 5).Draw(t, "unknown") == 0 {
		lines = append(lines, line("lst-zz", 1))
	}
	return fmt.Sprintf(`{"feedId":"F%d","nodeId":"node-1","fullUpdate":%v,"asOf":"2026-10-23T12:%02d:00Z","lines":[%s]}`,
		rapid.IntRange(1, 4).Draw(t, "feed"), rapid.Bool().Draw(t, "full"), rapid.IntRange(1, 9).Draw(t, "minute"), strings.Join(lines, ","))
}

// unchanged runs op and fails if it changed the store (any aggregate, mark or outbox event).
func (h *replayHarness) unchanged(t *rapid.T, what string, op func()) {
	before := h.store.Counts()
	op()
	if after := h.store.Counts(); after != before {
		t.Fatalf("%s changed the store: %+v -> %+v", what, before, after)
	}
}

func (h *replayHarness) fresh(t *rapid.T) {
	h.n++
	key := fmt.Sprintf("key-%d", h.n)
	h.run(t, key, h.drawBody(t))
}

// run sends body under key when the key holds no stored answer: the request executes.
func (h *replayHarness) run(t *rapid.T, key, body string) {
	before := h.store.Counts()
	status, hdr, resp := h.post(key, body)
	held := h.keyRows(key) == 1
	switch {
	case hdr.Get(IdempotencyReplayedHeader) != "":
		t.Fatalf("a request that executed carries %s", IdempotencyReplayedHeader)
	case status >= 200 && status < 300 && (!held || status != http.StatusCreated):
		t.Fatalf("a %d answer is not held under its key (held=%v)", status, held)
	case status >= 500 && held:
		t.Fatalf("a %d answer is held under its key", status)
	case strings.Contains(string(resp), `"state":"APPLIED"`) && h.store.Counts().OutboxEvents <= before.OutboxEvents:
		t.Fatalf("an applied feed published nothing")
	case !strings.Contains(string(resp), `"state":"APPLIED"`) && h.store.Counts().OutboxEvents != before.OutboxEvents:
		t.Fatalf("a %d answer that applied nothing published %d events", status, h.store.Counts().OutboxEvents-before.OutboxEvents)
	}
	h.cov.hit(fmt.Sprintf("run-%d-held-%v", status, held))
	if _, known := h.keys[key]; !known {
		h.order = append(h.order, key)
	}
	h.keys[key] = &keyedAnswer{body: body, status: status, resp: resp, held: held}
}

func (h *replayHarness) pickKey(t *rapid.T) (string, *keyedAnswer, bool) {
	if len(h.order) == 0 {
		return "", nil, false
	}
	k := rapid.SampledFrom(h.order).Draw(t, "key")
	return k, h.keys[k], true
}

// replay re-sends the first request of a key.
func (h *replayHarness) replay(t *rapid.T) {
	key, a, ok := h.pickKey(t)
	if !ok {
		h.fresh(t)
		return
	}
	if !a.held {
		h.cov.hit("retry-not-held")
		h.run(t, key, a.body)
		return
	}
	h.unchanged(t, "a replay", func() {
		status, hdr, resp := h.post(key, a.body)
		if status != a.status || !bytes.Equal(resp, a.resp) || hdr.Get(IdempotencyReplayedHeader) != "true" {
			t.Fatalf("replay of %s: %d %s (replayed=%q), want %d %s", key, status, resp, hdr.Get(IdempotencyReplayedHeader), a.status, a.resp)
		}
	})
	h.cov.hit("replay-identical")
}

// reuse sends another request under a held key.
func (h *replayHarness) reuse(t *rapid.T) {
	key, a, ok := h.pickKey(t)
	if !ok || !a.held {
		h.fresh(t)
		return
	}
	body := h.drawBody(t)
	if body == a.body {
		return
	}
	h.unchanged(t, "a reused key", func() {
		status, _, resp := h.post(key, body)
		if status != http.StatusConflict || !strings.Contains(string(resp), keyReusedSlug) {
			t.Fatalf("key %s reused with another body: %d %s, want 409 %s", key, status, resp, keyReusedSlug)
		}
	})
	h.cov.hit("reuse-409")
}

// badKey: no key, or one that is too long or not printable ASCII, is refused up front.
func (h *replayHarness) badKey(t *rapid.T) {
	key := rapid.SampledFrom([]string{"", strings.Repeat("k", MaxIdempotencyKeyLength+1), "key\x7f", "kéy"}).Draw(t, "badKey")
	h.unchanged(t, "a bad key", func() {
		if status, _, _ := h.post(key, h.drawBody(t)); status != http.StatusBadRequest {
			t.Fatalf("Idempotency-Key %q answered %d, want 400", key, status)
		}
	})
	if key != "" && h.keyRows(key) != 0 {
		t.Fatalf("a refused key %q left a row", key)
	}
	h.cov.hit("bad-key")
}

func (h *replayHarness) keyRows(key string) int {
	h.pool.store.mu.Lock()
	defer h.pool.store.mu.Unlock()
	if _, ok := h.pool.store.keys[key]; ok {
		return 1
	}
	return 0
}

func (h *replayHarness) check(t *rapid.T) {
	for _, k := range h.order {
		if held := h.keyRows(k) == 1; held != h.keys[k].held {
			t.Fatalf("key %s: held %v, the model says %v", k, held, h.keys[k].held)
		}
	}
}

func runFeedReplayModel(t *testing.T, cov *feedReplayCoverage) {
	rapid.Check(t, func(rt *rapid.T) {
		r := newRig(t) // seeding runs through the pass-through rig; the model drives the keyed router
		r.activate("node-1")
		listings := []string{r.createListing(r.createItem(), "node-1"), r.createListing(r.createItem(), "node-1")}
		pool := newMemPool()
		h := &replayHarness{store: r.store, pool: pool, handler: newKeyedFeedRouter(t, r, pool), listings: listings,
			keys: map[string]*keyedAnswer{}, cov: cov}
		rt.Repeat(map[string]func(*rapid.T){"fresh": h.fresh, "replay": h.replay, "replay2": h.replay, "reuse": h.reuse, "badKey": h.badKey, "": h.check})
	})
}

// TestFeedIdempotencyKeyModelProp runs random fresh / replayed / reused / malformed keys
// against POST /inventory-feeds and the key model above.
func TestFeedIdempotencyKeyModelProp(t *testing.T) { runFeedReplayModel(t, nil) }

// TestFeedIdempotencyKeyModelPropCoverage: every key outcome, and every answer class of the
// route (created, a FINAL 409/422 refusal, the OUTCOME 422 of a FAILED feed), is reached.
func TestFeedIdempotencyKeyModelPropCoverage(t *testing.T) {
	cov := &feedReplayCoverage{hits: map[string]int{}}
	runFeedReplayModel(t, cov)
	for _, want := range []string{"run-201-held-true", "run-409-held-true", "run-422-held-true", "run-400-held-true",
		"replay-identical", "reuse-409", "bad-key"} {
		if cov.hits[want] == 0 {
			t.Fatalf("generator never reached %s: %v", want, cov.hits)
		}
	}
}
