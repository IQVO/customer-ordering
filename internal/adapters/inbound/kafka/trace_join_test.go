package kafka

import (
	"context"
	"errors"
	"testing"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type spanDLQ struct{ msg kafkago.Message }

func (d *spanDLQ) WriteMessages(_ context.Context, msgs ...kafkago.Message) error {
	d.msg = msgs[0]
	return nil
}
func (d *spanDLQ) Close() error { return nil }

func TestDeadLetterPublishIsASpanUnderTheFailedConsumeSpan(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTracerProvider(prevTP); otel.SetTextMapPropagator(prevProp) })

	msg := kafkago.Message{Topic: "t", Headers: []kafkago.Header{{Key: "traceparent", Value: []byte("00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")}}}
	boom := errors.New("boom")
	cause := processTraced(context.Background(), "t", msg, func(context.Context) error { return boom })
	if !errors.Is(cause, boom) {
		t.Fatalf("cause = %v", cause)
	}
	dlq := &spanDLQ{}
	if err := publishDeadLetter(context.Background(), dlq, "t.dlq", msg, cause); err != nil {
		t.Fatal(err)
	}

	ended := spans.Ended()
	if len(ended) != 2 {
		t.Fatalf("got %d spans, want 2", len(ended))
	}
	consume, publish := ended[0], ended[1]
	if publish.Name() != "t.dlq publish" || publish.Parent().SpanID() != consume.SpanContext().SpanID() {
		t.Errorf("publish span %q parent %s", publish.Name(), publish.Parent().SpanID())
	}
	if got := trace.SpanContextFromContext(errCtx(context.Background(), cause)); got.SpanID() != consume.SpanContext().SpanID() {
		t.Error("the failure log context does not carry the consume span")
	}
	want := "00-0af7651916cd43dd8448eb211c80319c-" + publish.SpanContext().SpanID().String() + "-01"
	var got []string
	for _, h := range dlq.msg.Headers {
		if h.Key == "traceparent" {
			got = append(got, string(h.Value))
		}
	}
	if len(got) != 1 || got[0] != want {
		t.Errorf("traceparent headers = %v, want %s", got, want)
	}
}
