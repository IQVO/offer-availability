package mcp

import (
	"context"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

const tracerName = "github.com/claudioed/offer-availability/internal/adapters/inbound/mcp"

// toolNames bounds the client-chosen tool name that reaches a span.
var toolNames = []string{"browse_catalog", "get_catalog_item", "list_listings", "get_inventory_feed"}

// traceToolCalls wraps every tools/call, SDK-refused ones included, in one
// "mcp.tool <name>" span. Error text is never recorded: it can quote arguments.
func traceToolCalls(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		call, ok := req.(*mcp.CallToolRequest)
		if !ok {
			return next(ctx, method, req)
		}
		name := "unknown"
		if call.Params != nil && slices.Contains(toolNames, call.Params.Name) {
			name = call.Params.Name
		}
		ctx, span := otel.Tracer(tracerName).Start(ctx, "mcp.tool "+name)
		defer span.End()
		span.SetAttributes(attribute.String("mcp.tool", name))
		res, err := next(ctx, method, req)
		if r, isTool := res.(*mcp.CallToolResult); err != nil || (isTool && r != nil && r.IsError) {
			span.SetStatus(codes.Error, "tool call failed")
		}
		return res, err
	}
}
