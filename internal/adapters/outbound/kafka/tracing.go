package kafka

import (
	"context"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// producerTracerName is the instrumentation scope of the producer spans.
const producerTracerName = "customer-ordering/outbound/kafka"

// startPublish starts one "<topic> publish" span per message, parented to the
// trace stored in its headers at write time, and replaces the headers so the
// consumer continues from this span. The messages' header slices are owned by
// the caller's Sink (see Headers); the returned func ends every span with the
// result of the write.
func startPublish(ctx context.Context, msgs []kafkago.Message) func(error) {
	propagator := otel.GetTextMapPropagator()
	spans := make([]trace.Span, len(msgs))
	for i := range msgs {
		stored := propagation.MapCarrier{}
		for _, h := range msgs[i].Headers {
			stored[h.Key] = string(h.Value)
		}
		spanCtx, span := otel.Tracer(producerTracerName).Start(propagator.Extract(ctx, stored), msgs[i].Topic+" publish",
			trace.WithSpanKind(trace.SpanKindProducer),
			trace.WithAttributes(
				semconv.MessagingSystemKafka,
				semconv.MessagingDestinationName(msgs[i].Topic),
				semconv.MessagingOperationName("publish"),
			),
		)
		spans[i] = span
		injected := propagation.MapCarrier{}
		propagator.Inject(spanCtx, injected)
		for key, value := range injected {
			msgs[i].Headers = setHeader(msgs[i].Headers, key, value)
		}
	}
	return func(err error) {
		for _, span := range spans {
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, "kafka write failed")
			}
			span.End()
		}
	}
}

// setHeader replaces the first header named key, or appends one.
func setHeader(hs []kafkago.Header, key, value string) []kafkago.Header {
	for i := range hs {
		if hs[i].Key == key {
			hs[i].Value = []byte(value)
			return hs
		}
	}
	return append(hs, kafkago.Header{Key: key, Value: []byte(value)})
}
