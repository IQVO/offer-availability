package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/claudioed/offer-availability/internal/application/usecases"
)

// Never-failing, recording use-case fakes. With them EVERY outcome of HandleMessage is a
// deterministic one: nil (not ours / not a CloudEvent / applied) or a classified poison
// (errors.Is errPoison, dead-lettered without retry). A transient (non-poison) error can
// only come from a use case, so none is possible here; a panic would kill the process.
type (
	fzNodeUC struct {
		mu  sync.Mutex
		got []usecases.NodeEvent
	}
	fzSellerUC struct {
		mu  sync.Mutex
		got []usecases.SellerEvent
	}
	fzReceivedUC struct {
		mu  sync.Mutex
		got []usecases.ReceivedStockEvent
	}
	fzReturnsUC struct {
		mu  sync.Mutex
		got []usecases.ReturnCompletionEvent
	}
)

func (u *fzNodeUC) Execute(_ context.Context, ev usecases.NodeEvent) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.got = append(u.got, ev)
	return nil
}

func (u *fzSellerUC) Execute(_ context.Context, ev usecases.SellerEvent) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.got = append(u.got, ev)
	return nil
}

func (u *fzReceivedUC) Execute(_ context.Context, ev usecases.ReceivedStockEvent) (usecases.ReceivedStockResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.got = append(u.got, ev)
	return usecases.ReceivedStockResult{}, nil
}

func (u *fzReturnsUC) Execute(_ context.Context, ev usecases.ReturnCompletionEvent) (usecases.ReturnCompletionResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.got = append(u.got, ev)
	return usecases.ReturnCompletionResult{}, nil
}

// fzEventTypes are the CloudEvents types the consumers dispatch on, plus one they must
// ignore: the fuzzer picks one by index so a mutated payload reaches every decode path.
var fzEventTypes = []string{
	typeNodeRegistered, typeNodeActivated, typeNodeSuspended, typeNodeRetired,
	typeSellerSuspended, typeSellerReinstated, typeInboundShipmentReceived,
	typeReturnCompleted,
	"com.retailnetwork.logistics.somebody.else.Unrelated",
}

type fzRig struct {
	node     *fzNodeUC
	seller   *fzSellerUC
	received *fzReceivedUC
	returns  *fzReturnsUC
	handlers []fzHandler
}

type fzHandler struct {
	name   string
	handle func(context.Context, []byte) error
}

func newFzRig() *fzRig {
	r := &fzRig{node: &fzNodeUC{}, seller: &fzSellerUC{}, received: &fzReceivedUC{}, returns: &fzReturnsUC{}}
	lg := discard()
	n := &NodeConsumer{UseCase: r.node, Logger: lg}
	s := &SellerConsumer{UseCase: r.seller, Received: r.received, Logger: lg}
	rc := &ReturnsConsumer{Returns: r.returns, Logger: lg}
	r.handlers = []fzHandler{{"node", n.HandleMessage}, {"seller", s.HandleMessage}, {"returns", rc.HandleMessage}}
	return r
}

// check applies the outcome contract to one handler's result.
func (fzHandler) check(t *testing.T, name string, err error, what string, payload []byte) {
	t.Helper()
	if err != nil && !errors.Is(err, errPoison) {
		t.Fatalf("%s consumer returned the unclassified error %v for %s %q (only nil or poison is possible with never-failing use cases)", name, err, what, payload)
	}
}

// useCaseInputsAreWellFormed: whatever reached a use case carries the identity and the
// instant the consumer promises (the poison check is in the consumer, not downstream).
func (r *fzRig) useCaseInputsAreWellFormed(t *testing.T, id string) {
	t.Helper()
	for _, ev := range r.node.got {
		if ev.NodeID == "" || ev.At.IsZero() || !ev.Status.Valid() || ev.EventID != id {
			t.Fatalf("node use case got a malformed event %+v (envelope id %q)", ev, id)
		}
	}
	for _, ev := range r.seller.got {
		if ev.SellerID == "" || ev.At.IsZero() || !ev.Status.Valid() || ev.EventID != id {
			t.Fatalf("seller use case got a malformed event %+v (envelope id %q)", ev, id)
		}
	}
	r.receivedInputsAreWellFormed(t, id)
	r.returnsInputsAreWellFormed(t, id)
}

func (r *fzRig) receivedInputsAreWellFormed(t *testing.T, id string) {
	t.Helper()
	for _, ev := range r.received.got {
		if ev.SellerID == "" || ev.NodeID == "" || ev.ReceivedPresent != (ev.Received != nil) || ev.EventID != id {
			t.Fatalf("received-stock use case got a malformed event %+v (envelope id %q)", ev, id)
		}
	}
}

func (r *fzRig) returnsInputsAreWellFormed(t *testing.T, id string) {
	t.Helper()
	for _, ev := range r.returns.got {
		if ev.AuthorizationID == "" || ev.NodeID == "" || ev.ReceivedAt.IsZero() || ev.LinesPresent != (ev.Lines != nil) || ev.EventID != id {
			t.Fatalf("returns use case got a malformed event %+v (envelope id %q)", ev, id)
		}
	}
}

func fzEnvelope(id, typ string, data []byte) []byte {
	env := map[string]any{
		"specversion": "1.0", "id": id, "source": "/fuzz", "type": typ,
		"time": "2026-10-08T14:00:00Z", "datacontenttype": "application/json",
	}
	if json.Valid(data) {
		env["data"] = json.RawMessage(data)
	} else {
		env["data"] = string(data)
	}
	b, err := json.Marshal(env)
	if err != nil {
		return nil
	}
	return b
}

// FuzzConsumersHandleEventData: a well-formed CloudEvents 1.0 envelope around ANY data
// payload never panics a consumer; with never-failing use cases the outcome is nil or a
// classified poison; and every event that reaches a use case is well formed.
func FuzzConsumersHandleEventData(f *testing.F) {
	f.Add(uint8(0), "ev-1", []byte(`{"nodeId":"n-1"}`))
	f.Add(uint8(1), "ev-2", []byte(`{"nodeId":"n-1","activatedAt":"2026-10-08T14:00:00Z"}`))
	f.Add(uint8(2), "ev-3", []byte(`{"nodeId":"n-1","suspendedAt":"nope"}`))
	f.Add(uint8(4), "ev-4", []byte(`{"sellerId":"S-1","suspendedAt":"2026-10-08T14:00:00Z"}`))
	f.Add(uint8(6), "ev-5", []byte(`{"sellerId":"S-1","nodeId":"n-1","received":[{"catalogItemId":"i","gtin":"g","qtyEaches":-3}]}`))
	f.Add(uint8(7), "ev-6", []byte(`{"authorizationId":"r","nodeId":"n","lines":[{"catalogItemId":"i","qtyRestockable":2}]}`))
	f.Add(uint8(7), "ev-7", []byte(`{"authorizationId":"r","nodeId":"n","lines":null}`))
	f.Add(uint8(3), "ev-8", []byte(`null`))
	f.Add(uint8(5), "ev-9", []byte(`[]`))
	f.Add(uint8(8), "", []byte(`{"lines":{}}`))
	f.Fuzz(func(t *testing.T, typeIdx uint8, id string, data []byte) {
		typ := fzEventTypes[int(typeIdx)%len(fzEventTypes)]
		raw := fzEnvelope(id, typ, data)
		if raw == nil || !utf8.ValidString(id) { // json.Marshal rewrites invalid UTF-8: the id would not round-trip
			t.Skip()
		}
		rig := newFzRig()
		for _, h := range rig.handlers {
			h.check(t, h.name, h.handle(context.Background(), raw), "type "+typ+" data", data)
		}
		rig.useCaseInputsAreWellFormed(t, id)
	})
}

// FuzzConsumersHandleRawMessage: any bytes at all on a topic never panic a consumer and
// never make it return anything but nil (a non-CloudEvent is logged and skipped; a
// CloudEvent of a handled type with a bad payload is the only way to poison).
func FuzzConsumersHandleRawMessage(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add([]byte(`not json`))
	f.Add([]byte(`{"specversion":"1.0","id":"1","source":"/s","type":"` + typeReturnCompleted + `"}`))
	f.Add([]byte(`{"specversion":"1.0","id":"1","source":"/s","type":"` + typeNodeActivated + `","data":{"nodeId":"n"}}`))
	f.Add([]byte{0x00, 0xff, '{'})
	f.Fuzz(func(t *testing.T, raw []byte) {
		rig := newFzRig()
		for _, h := range rig.handlers {
			h.check(t, h.name, h.handle(context.Background(), raw), "raw", raw)
		}
	})
}
