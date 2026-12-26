package kafka

import (
	"context"
	"errors"
	"testing"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/claudioed/customer-ordering/internal/application/outbox"
)

type spanCaptureWriter struct {
	msgs []kafkago.Message
	err  error
}

func (c *spanCaptureWriter) WriteMessages(_ context.Context, msgs ...kafkago.Message) error {
	c.msgs = msgs
	return c.err
}

func TestSinkStartsOneProducerSpanPerMessage(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTracerProvider(prevTP); otel.SetTextMapPropagator(prevProp) })

	const stored = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	msg := outbox.Message{Topic: "t", Headers: []outbox.Header{{Key: "traceparent", Value: stored}}}
	w := &spanCaptureWriter{err: errors.New("broker down")}
	if err := (Sink{W: w}).Send(context.Background(), msg, msg); err == nil {
		t.Fatal("want the write error")
	}

	ended := spans.Ended()
	if len(ended) != 2 {
		t.Fatalf("got %d spans, want 2", len(ended))
	}
	for i, s := range ended {
		if s.Name() != "t publish" || s.Status().Code != codes.Error {
			t.Errorf("span %q status %v", s.Name(), s.Status().Code)
		}
		if got := s.Parent().SpanID().String(); got != "b7ad6b7169203331" {
			t.Errorf("parent = %s, want the stored span", got)
		}
		want := "00-" + s.SpanContext().TraceID().String() + "-" + s.SpanContext().SpanID().String() + "-01"
		if len(w.msgs[i].Headers) != 1 || string(w.msgs[i].Headers[0].Value) != want {
			t.Errorf("headers = %v, want one traceparent %s", w.msgs[i].Headers, want)
		}
	}
	if msg.Headers[0].Value != stored {
		t.Error("the stored headers were mutated")
	}
}
