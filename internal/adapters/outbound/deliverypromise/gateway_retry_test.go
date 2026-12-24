package deliverypromise_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/claudioed/customer-ordering/internal/adapters/outbound/deliverypromise"
	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/application/promising"
)

// ADR 0020: bounded retry inside the gateway.

const promiseJSON = `{"promiseId":"pr-1","state":"PROVISIONAL"}`

// step is one scripted answer; a zero Status with Hang set blocks until the client gives up.
type step struct {
	status     int
	retryAfter string
	body       string
	hang       bool
}

type flaky struct {
	mu    sync.Mutex
	keys  []string
	paths []string
	steps []step
}

func (f *flaky) attempts() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.keys) }

// start serves steps in order (the last repeats) and returns a gateway whose
// pauses are recorded instead of slept.
func start(t *testing.T, client *http.Client, steps ...step) (*deliverypromise.Gateway, *flaky, *[]time.Duration) {
	t.Helper()
	f := &flaky{steps: steps}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		n := len(f.keys)
		f.keys = append(f.keys, r.Header.Get("Idempotency-Key"))
		f.paths = append(f.paths, r.URL.Path)
		s := f.steps[min(n, len(f.steps)-1)]
		f.mu.Unlock()
		_, _ = io.Copy(io.Discard, r.Body) // reading the body is what lets the server notice a client that gave up
		if s.hang {
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
			return
		}
		if s.retryAfter != "" {
			w.Header().Set("Retry-After", s.retryAfter)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(s.status)
		_, _ = w.Write([]byte(s.body))
	}))
	t.Cleanup(srv.Close)
	var waits []time.Duration
	sleeper := deliverypromise.WithSleeper(func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil })
	return deliverypromise.New(srv.URL, client, deliverypromise.WithRetries(2), sleeper), f, &waits
}

func make1(g *deliverypromise.Gateway, ctx context.Context) error {
	_, err := g.MakePromise(ctx, promising.MakeRequest{OrderID: "o", GroupNo: 1, OfferID: "of"})
	return err
}

func TestA503ThenOKSucceedsOnTheSecondAttemptWithTheSameKey(t *testing.T) {
	g, f, waits := start(t, nil, step{status: 503}, step{status: 201, body: promiseJSON})
	if err := make1(g, context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.attempts() != 2 || f.keys[0] != "o:1" || f.keys[1] != "o:1" {
		t.Fatalf("attempts %d keys %v", f.attempts(), f.keys)
	}
	if len(*waits) != 1 || (*waits)[0] < 150*time.Millisecond || (*waits)[0] > 250*time.Millisecond {
		t.Fatalf("first backoff = %v, want about 200ms", *waits)
	}
}

func TestEveryRetriedCallKeepsItsIdempotencyKey(t *testing.T) {
	g, f, _ := start(t, nil, step{status: 502}, step{status: 504}, step{status: 200, body: `{}`})
	if err := g.ConfirmPromise(context.Background(), "pr-1", "o", 2); err != nil {
		t.Fatal(err)
	}
	if f.attempts() != 3 {
		t.Fatalf("attempts = %d", f.attempts())
	}
	for _, k := range f.keys {
		if k != "o:2:confirm" {
			t.Fatalf("keys = %v", f.keys)
		}
	}
}

func TestTheAttemptsAreCappedAndTheBackoffDoubles(t *testing.T) {
	g, f, waits := start(t, nil, step{status: 503})
	if err := make1(g, context.Background()); !errors.Is(err, ports.ErrPromiseUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if f.attempts() != 3 {
		t.Fatalf("attempts = %d, want 3 (1 + 2 retries)", f.attempts())
	}
	if len(*waits) != 2 || (*waits)[1] < 300*time.Millisecond || (*waits)[1] > 500*time.Millisecond {
		t.Fatalf("waits = %v, want about 200ms then 400ms", *waits)
	}
}

func TestWithoutRetriesACallIsASingleAttempt(t *testing.T) {
	f := &flaky{steps: []step{{status: 503}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.keys = append(f.keys, r.Header.Get("Idempotency-Key"))
		f.mu.Unlock()
		w.WriteHeader(503)
	}))
	defer srv.Close()
	if err := make1(deliverypromise.New(srv.URL, nil), context.Background()); !errors.Is(err, ports.ErrPromiseUnavailable) || f.attempts() != 1 {
		t.Fatalf("err %v attempts %d", err, f.attempts())
	}
}

func TestRefusalsAndContractErrorsAreNeverRetried(t *testing.T) {
	problem := func(slug string) string { return `{"type":"/problems/` + slug + `","title":"t","detail":"d"}` }
	for _, c := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"400", 400, problem("malformed-request"), ports.ErrPromiseContract},
		{"401", 401, ``, ports.ErrPromiseContract},
		{"403", 403, ``, ports.ErrPromiseContract},
		{"404", 404, problem("offer-not-found"), ports.ErrPromiseOfferNotQuotable},
		{"409", 409, problem("promise-capacity-exhausted"), ports.ErrPromiseCapacityExhausted},
		{"422", 422, problem("validation-failed"), ports.ErrPromiseOfferNotQuotable},
		{"500", 500, `oops`, ports.ErrPromiseUnavailable},
		{"undecodable 201", 201, `not json`, ports.ErrPromiseUnavailable},
	} {
		g, f, waits := start(t, nil, step{status: c.status, body: c.body})
		if err := make1(g, context.Background()); !errors.Is(err, c.want) {
			t.Fatalf("%s: err = %v, want %v", c.name, err, c.want)
		}
		if f.attempts() != 1 || len(*waits) != 0 {
			t.Fatalf("%s: attempts %d waits %v, want a single attempt", c.name, f.attempts(), *waits)
		}
	}
}

func TestAContractErrorIsNotAnOutage(t *testing.T) {
	g, _, _ := start(t, nil, step{status: 400, body: `{"type":"/problems/malformed-request","title":"t","detail":"bad offerId"}`})
	err := make1(g, context.Background())
	if errors.Is(err, ports.ErrPromiseUnavailable) || !errors.Is(err, ports.ErrPromiseContract) {
		t.Fatalf("err = %v", err)
	}
}

func Test429IsRetried(t *testing.T) {
	g, f, _ := start(t, nil, step{status: 429}, step{status: 201, body: promiseJSON})
	if err := make1(g, context.Background()); err != nil || f.attempts() != 2 {
		t.Fatalf("err %v attempts %d", err, f.attempts())
	}
}

func TestRetryAfterIsHonouredAndCapped(t *testing.T) {
	g, _, waits := start(t, nil, step{status: 503, retryAfter: "1"}, step{status: 201, body: promiseJSON})
	if err := make1(g, context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(*waits) != 1 || (*waits)[0] != time.Second {
		t.Fatalf("waits = %v, want 1s (Retry-After beats the 200ms backoff)", *waits)
	}

	g, _, waits = start(t, nil, step{status: 503, retryAfter: "3600"}, step{status: 201, body: promiseJSON})
	if err := make1(g, context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(*waits) != 1 || (*waits)[0] != 2*time.Second {
		t.Fatalf("waits = %v, want the 2s cap", *waits)
	}

}

func TestAnHTTPDateRetryAfterIsHonouredToo(t *testing.T) {
	at := time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)
	g, _, waits := start(t, nil, step{status: 503, retryAfter: at}, step{status: 201, body: promiseJSON})
	if err := make1(g, context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(*waits) != 1 || (*waits)[0] != 2*time.Second {
		t.Fatalf("waits = %v, want the 2s cap of a 90s date", *waits)
	}
}

func TestTheContextDeadlineStopsTheRetrying(t *testing.T) {
	g, f, waits := start(t, nil, step{status: 503})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := make1(g, ctx); !errors.Is(err, ports.ErrPromiseUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if f.attempts() != 1 || len(*waits) != 0 {
		t.Fatalf("attempts %d waits %v: the 200ms backoff does not fit the 50ms left", f.attempts(), *waits)
	}
}

func TestACancelledContextIsNotRetried(t *testing.T) {
	g, f, _ := start(t, nil, step{status: 503})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := make1(g, ctx); !errors.Is(err, ports.ErrPromiseUnavailable) || f.attempts() > 1 {
		t.Fatalf("err %v attempts %d", err, f.attempts())
	}
}

func TestATimeoutThenSuccess(t *testing.T) {
	g, f, _ := start(t, &http.Client{Timeout: 300 * time.Millisecond}, step{hang: true}, step{status: 201, body: promiseJSON})
	if err := make1(g, context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.attempts() != 2 || f.keys[0] != f.keys[1] {
		t.Fatalf("attempts %d keys %v", f.attempts(), f.keys)
	}
}

func TestADeadConnectionIsRetriedAndThenUnavailable(t *testing.T) {
	var waits []time.Duration
	g := deliverypromise.New("http://127.0.0.1:1", nil, deliverypromise.WithRetries(2),
		deliverypromise.WithSleeper(func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }))
	if err := make1(g, context.Background()); !errors.Is(err, ports.ErrPromiseUnavailable) || len(waits) != 2 {
		t.Fatalf("err %v waits %v", err, waits)
	}
}

func TestQuoteIsRetriedButCancelIsNot(t *testing.T) {
	g, f, _ := start(t, nil, step{status: 503}, step{status: 200, body: `{"offers":[]}`})
	if _, err := g.QuoteOffers(context.Background(), promising.Destination{PostalPrefix: "787"}, nil); err != nil || f.attempts() != 2 {
		t.Fatalf("quote: err %v attempts %d", err, f.attempts())
	}
	g, f, _ = start(t, nil, step{status: 503}, step{status: 200, body: `{}`})
	if err := g.CancelPromise(context.Background(), "pr-1", "o", 1); !errors.Is(err, ports.ErrPromiseUnavailable) || f.attempts() != 1 {
		t.Fatalf("cancel: err %v attempts %d (the compensation worker owns that retry)", err, f.attempts())
	}
}

type observed struct {
	mu   sync.Mutex
	seen [][2]string
}

func (o *observed) PromiseRetried(_ context.Context, op, reason string) {
	o.mu.Lock()
	o.seen = append(o.seen, [2]string{op, reason})
	o.mu.Unlock()
}

func TestTheObserverSeesEveryRetry(t *testing.T) {
	obs := &observed{}
	f := &flaky{steps: []step{{status: 503}, {status: 429}, {status: 200, body: `{}`}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		n := len(f.keys)
		f.keys = append(f.keys, "")
		s := f.steps[min(n, len(f.steps)-1)]
		f.mu.Unlock()
		w.WriteHeader(s.status)
		_, _ = w.Write([]byte(s.body))
	}))
	defer srv.Close()
	g := deliverypromise.New(srv.URL, nil, deliverypromise.WithRetries(2), deliverypromise.WithObserver(obs),
		deliverypromise.WithSleeper(func(context.Context, time.Duration) error { return nil }))
	if err := g.ConfirmPromise(context.Background(), "pr-1", "o", 1); err != nil {
		t.Fatal(err)
	}
	want := [][2]string{{"confirm", "http-503"}, {"confirm", "http-429"}}
	if len(obs.seen) != 2 || obs.seen[0] != want[0] || obs.seen[1] != want[1] {
		t.Fatalf("seen = %v, want %v", obs.seen, want)
	}
}
