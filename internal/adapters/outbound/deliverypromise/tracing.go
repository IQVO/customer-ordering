package deliverypromise

import (
	"context"
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// queryKey carries the query string past otelhttp.
type queryKey struct{}

// traced returns a copy of client whose transport starts a client span and
// propagates the trace context. otelhttp records the whole URL as url.full, so
// any query string is set aside before the span and restored after it: none of
// it, PII included, reaches telemetry.
func traced(client *http.Client) *http.Client {
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	inner := otelhttp.NewTransport(roundTripper(func(r *http.Request) (*http.Response, error) {
		if q, ok := r.Context().Value(queryKey{}).(string); ok {
			r = r.Clone(r.Context())
			r.URL.RawQuery = q
		}
		return base.RoundTrip(r)
	}))
	out := *client
	out.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.RawQuery != "" {
			r = r.Clone(context.WithValue(r.Context(), queryKey{}, r.URL.RawQuery))
			r.URL.RawQuery = ""
		}
		return inner.RoundTrip(r)
	})
	return &out
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
