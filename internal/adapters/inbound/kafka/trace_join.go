package kafka

import (
	"context"
	"errors"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// tracedError remembers the consumer span a handling attempt failed in, so the
// run loop's log lines and the dead-letter publish join that trace after the
// span has ended.
type tracedError struct {
	err  error
	span trace.SpanContext
}

func (e *tracedError) Error() string { return e.err.Error() }
func (e *tracedError) Unwrap() error { return e.err }

// errCtx returns ctx carrying the consumer span err failed in, or ctx as is.
func errCtx(ctx context.Context, err error) context.Context {
	var traced *tracedError
	if errors.As(err, &traced) {
		return trace.ContextWithSpanContext(ctx, traced.span)
	}
	return ctx
}

// startDeadLetter starts the producer span of one dead-letter publish and
// replaces the copied traceparent, so a replay continues from it. The returned
// func ends the span with the result of the write.
func startDeadLetter(ctx context.Context, topic string, headers []kafkago.Header) ([]kafkago.Header, func(error)) {
	ctx, span := otel.Tracer(consumerTracerName).Start(ctx, topic+" publish",
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			semconv.MessagingSystemKafka,
			semconv.MessagingDestinationName(topic),
			semconv.MessagingOperationName("publish"),
		),
	)
	injected := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, injected)
	out := make([]kafkago.Header, 0, len(headers)+len(injected))
	for _, h := range headers {
		if _, replaced := injected[h.Key]; !replaced {
			out = append(out, h)
		}
	}
	for key, value := range injected {
		out = append(out, kafkago.Header{Key: key, Value: []byte(value)})
	}
	return out, func(err error) {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "kafka write failed")
		}
		span.End()
	}
}
