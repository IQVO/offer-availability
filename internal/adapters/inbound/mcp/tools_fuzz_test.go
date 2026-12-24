package mcp_test

import (
	"context"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

var fuzzedTools = []string{"browse_catalog", "get_catalog_item", "list_listings", "get_inventory_feed"}

// FuzzToolArguments: any well-typed argument values, on any of the four read tools, give a
// tool RESULT (never a protocol error, never a panic): either structured content, or an
// isError result of the two classified kinds a read can raise. An "internal-error" would mean
// an input reached the repository in a shape the use case did not refuse.
func FuzzToolArguments(f *testing.F) {
	f.Add(uint8(0), 0, "", "", "", "")
	f.Add(uint8(0), 1, "!!not-a-cursor!!", "", "", "")
	f.Add(uint8(0), -5, "", "", "", "")
	f.Add(uint8(1), 0, "", "", "item-1", "")
	f.Add(uint8(2), 500, "", "node-a", "item-1", "")
	f.Add(uint8(2), 501, "AAAA", "n\x00", "", "")
	f.Add(uint8(3), 0, "", "", "", "feed-7")
	f.Add(uint8(3), 0, "", "", "", "../../etc/passwd")
	f.Fuzz(func(t *testing.T, tool uint8, limit int, after, node, item, feedID string) {
		h := seededWorld(t)
		name := fuzzedTools[int(tool)%len(fuzzedTools)]
		args := map[string]any{"limit": limit, "after": after, "nodeId": node, "catalogItemId": item, "feedId": feedID}
		switch name {
		case "get_catalog_item":
			args = map[string]any{"catalogItemId": item}
		case "get_inventory_feed":
			args = map[string]any{"feedId": feedID}
		case "browse_catalog":
			args = map[string]any{"limit": limit, "after": after}
		case "list_listings":
			args = map[string]any{"limit": limit, "after": after, "nodeId": node, "catalogItemId": item}
		}
		res, err := h.session.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s(%v): protocol error instead of a tool result: %v", name, args, err)
		}
		if res.IsError {
			got := text(res)
			if !strings.HasPrefix(got, "not-found: ") && !strings.HasPrefix(got, "validation-failed: ") {
				t.Fatalf("%s(%v): unclassified tool error %q", name, args, got)
			}
			return
		}
		if res.StructuredContent == nil {
			t.Fatalf("%s(%v): success without structured content", name, args)
		}
	})
}

// FuzzReadResource: any URI read through the session never panics the server and leaves the
// session usable (a following tool call still answers).
func FuzzReadResource(f *testing.F) {
	for _, s := range []string{"", "warehouse://offer-availability/catalog/item-1", "warehouse://offer-availability/catalog/a/b", "x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, uri string) {
		h := seededWorld(t)
		_, _ = h.session.ReadResource(context.Background(), &sdk.ReadResourceParams{URI: uri})
		if res, err := h.session.CallTool(context.Background(), &sdk.CallToolParams{Name: "browse_catalog", Arguments: map[string]any{}}); err != nil || res.IsError {
			t.Fatalf("the session is unusable after reading %q: %v", uri, err)
		}
	})
}
