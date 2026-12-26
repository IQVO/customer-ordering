package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// tracerName is the OTel instrumentation scope for MCP tool spans.
const tracerName = "github.com/claudioed/customer-ordering/internal/adapters/inbound/mcp"

const methodCallTool = "tools/call"

// spanToolName bounds the client-chosen tool name to the registered set.
func spanToolName(name string) string {
	switch name {
	case "get_order", "get_order_tracking", "get_ship_to":
		return name
	}
	return "unknown"
}

// traceToolCalls starts one "mcp.tool <name>" span per tools/call, including
// calls the SDK refuses before any handler runs. Error text is never recorded:
// it can quote the caller's arguments.
func traceToolCalls(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != methodCallTool {
			return next(ctx, method, req)
		}
		name := "unknown"
		if params, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && params != nil {
			name = spanToolName(params.Name)
		}
		ctx, span := otel.Tracer(tracerName).Start(ctx, "mcp.tool "+name,
			trace.WithAttributes(attribute.String("mcp.tool.name", name)))
		defer span.End()

		res, err := next(ctx, method, req)
		if result, ok := res.(*mcp.CallToolResult); err != nil || (ok && result != nil && result.IsError) {
			span.SetStatus(codes.Error, "tool call failed")
		}
		return res, err
	}
}
