package mcp

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestEveryToolCallIsASpanWithABoundedName(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	t.Cleanup(func() { otel.SetTracerProvider(prev) })

	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	serverSession, err := NewServer(Deps{}).Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = serverSession.Close() }()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	// Both calls are refused by the SDK before a handler runs.
	_, _ = session.CallTool(ctx, &mcp.CallToolParams{Name: "get_order", Arguments: map[string]any{"bogus": "secret"}})
	_, _ = session.CallTool(ctx, &mcp.CallToolParams{Name: "a-client-chosen-name"})

	ended := spans.Ended()
	if len(ended) != 2 {
		t.Fatalf("got %d spans, want 2", len(ended))
	}
	for i, want := range []string{"mcp.tool get_order", "mcp.tool unknown"} {
		s := ended[i]
		if s.Name() != want || s.Status().Code != codes.Error || s.Status().Description != "tool call failed" {
			t.Errorf("span %q status %+v, want %q", s.Name(), s.Status(), want)
		}
	}
}
