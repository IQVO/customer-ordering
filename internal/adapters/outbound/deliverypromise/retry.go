package deliverypromise

import (
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Defaults of the bounded retry (ADR 0020).
const (
	// DefaultRetries is how many extra attempts a call gets after the first.
	DefaultRetries = 2
	// defaultBackoff is the wait before the first retry; each retry doubles it.
	defaultBackoff = 200 * time.Millisecond
	// maxRetryAfter caps what a Retry-After header can make a call wait.
	maxRetryAfter = 2 * time.Second
)

// Observer is told about every retry the gateway makes, for the
// delivery_promise_retries_total counter. operation is quote, make, confirm or later-days;
// reason is a short low-cardinality word (timeout, transport, http-503, ...).
type Observer interface {
	PromiseRetried(ctx context.Context, operation, reason string)
}

type retryPolicy struct {
	retries  int
	backoff  time.Duration
	maxAfter time.Duration
	sleep    func(context.Context, time.Duration) error
	observer Observer
}

func defaultRetryPolicy() retryPolicy {
	return retryPolicy{backoff: defaultBackoff, maxAfter: maxRetryAfter, sleep: sleepCtx}
}

// Option configures a Gateway.
type Option func(*Gateway)

// WithRetries allows n extra attempts (n <= 0: a single attempt) for the quote,
// make and confirm calls. CancelPromise is never retried here: the compensation
// worker owns that retry.
func WithRetries(n int) Option {
	return func(g *Gateway) { g.retry.retries = max(n, 0) }
}

// WithSleeper replaces the pause between attempts; tests use it to see the
// waits without sleeping them.
func WithSleeper(f func(context.Context, time.Duration) error) Option {
	return func(g *Gateway) { g.retry.sleep = f }
}

// WithObserver reports every retry to o.
func WithObserver(o Observer) Option { return func(g *Gateway) { g.retry.observer = o } }

// callError marks an answer worth another attempt: a transport error, a
// timeout or a 429/502/503/504. It wraps the error the port reports once the
// attempts are spent, so errors.Is keeps working.
type callError struct {
	err    error
	retry  bool
	reason string
	after  time.Duration // the Retry-After of the answer, 0 when none
}

func (e *callError) Error() string { return e.err.Error() }
func (e *callError) Unwrap() error { return e.err }

// retryableStatus: the answers that say "try again" and nothing else. A 500 is
// not among them: it may be a defect that repeats, and its call may have run.
func retryableStatus(status int) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

func transportReason(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	return "transport"
}

// parseRetryAfter reads delta-seconds or an HTTP-date; anything else is 0.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if at, err := http.ParseTime(v); err == nil && at.After(now) {
		return at.Sub(now)
	}
	return 0
}

// postWithRetry is post with up to retry.retries more attempts. Every attempt
// carries the SAME Idempotency-Key, so delivery-promise applies a make or a
// confirm once however many times it is sent; a quote is a pure computation.
// It stops at once on a non-retryable answer (4xx refusals, contract errors,
// undecodable bodies), when ctx is done, or when the wait would outlive the
// context deadline.
func (g *Gateway) postWithRetry(ctx context.Context, operation, path, idempotencyKey string, body, out any) error {
	return g.withRetry(ctx, operation, func() error { return g.post(ctx, path, idempotencyKey, body, out) })
}

// withRetry runs call with the bounded retry of ADR 0020.
func (g *Gateway) withRetry(ctx context.Context, operation string, call func() error) error {
	for attempt := 0; ; attempt++ {
		err := call()
		var ce *callError
		if err == nil || !errors.As(err, &ce) || !ce.retry || attempt >= g.retry.retries || ctx.Err() != nil {
			return err
		}
		wait := g.retry.wait(attempt, ce.after)
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= wait {
			return err
		}
		if g.retry.observer != nil {
			g.retry.observer.PromiseRetried(ctx, operation, ce.reason)
		}
		if g.retry.sleep(ctx, wait) != nil {
			return err
		}
	}
}

// wait is the pause before retry number attempt+1: the doubled backoff with
// +-25% jitter, or the capped Retry-After when that is longer.
func (p retryPolicy) wait(attempt int, retryAfter time.Duration) time.Duration {
	d := p.backoff << attempt
	d = d*3/4 + rand.N(d/2+1) //nolint:gosec // jitter, not a secret
	return max(d, min(retryAfter, p.maxAfter))
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
