package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	inboundhttp "github.com/claudioed/customer-ordering/internal/adapters/inbound/http"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func fullEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL": "postgres://x", "KAFKA_BROKERS": "a:9092, b:9092", "DELIVERY_PROMISE_URL": "http://delivery-promise",
		"DELIVERY_PROMISE_CONSUMER_GROUP": "g1", "ORDER_SOURCING_CONSUMER_GROUP": "g2", "SHIPPING_CONSUMER_GROUP": "g3", "LAST_MILE_CONSUMER_GROUP": "g4",
	}
}

func TestLoadRuntimeAcceptsAFullEnvironment(t *testing.T) {
	rt, err := loadRuntime(envOf(fullEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if rt.databaseURL != "postgres://x" || len(rt.brokers) != 2 || rt.brokers[1] != "b:9092" || rt.deliveryPromiseURL != "http://delivery-promise" ||
		rt.groups["ORDER_SOURCING_CONSUMER_GROUP"] != "g2" || len(rt.groups) != 4 || rt.deliveryPromiseTimeout != 5*time.Second {
		t.Fatalf("runtime = %+v", rt)
	}
}

func TestLoadRuntimeReadsTheBudgetAndRetries(t *testing.T) {
	rt, err := loadRuntime(envOf(fullEnv()))
	if err != nil || rt.deliveryPromiseBudget != 10*time.Second || rt.deliveryPromiseRetries != 2 {
		t.Fatalf("defaults = %v %d err %v", rt.deliveryPromiseBudget, rt.deliveryPromiseRetries, err)
	}
	env := fullEnv()
	env["DELIVERY_PROMISE_BUDGET"], env["DELIVERY_PROMISE_RETRIES"] = "8s", "0"
	rt, err = loadRuntime(envOf(env))
	if err != nil || rt.deliveryPromiseBudget != 8*time.Second || rt.deliveryPromiseRetries != 0 {
		t.Fatalf("set = %v %d err %v", rt.deliveryPromiseBudget, rt.deliveryPromiseRetries, err)
	}
}

func TestLoadRuntimeRefusesABadBudgetOrRetriesNamingTheVariable(t *testing.T) {
	for _, c := range []struct{ name, value, env string }{
		{"DELIVERY_PROMISE_BUDGET", "soon", ""},
		{"DELIVERY_PROMISE_BUDGET", "0s", ""},
		{"DELIVERY_PROMISE_BUDGET", "-3s", ""},
		{"DELIVERY_PROMISE_RETRIES", "many", ""},
		{"DELIVERY_PROMISE_RETRIES", "-1", ""},
		{"DELIVERY_PROMISE_RETRIES", "1.5", ""},
	} {
		env := fullEnv()
		env[c.name] = c.value
		if _, err := loadRuntime(envOf(env)); err == nil || !strings.Contains(err.Error(), c.name) {
			t.Fatalf("%s=%q: %v", c.name, c.value, err)
		}
	}
}

func TestLoadRuntimeRefusesABudgetThatTheCallTimeoutAlreadySpends(t *testing.T) {
	for _, c := range []struct{ timeout, budget string }{
		{"", "5s"},    // the default 5s timeout equals the budget
		{"", "2s"},    // below the default timeout
		{"10s", ""},   // the default 10s budget equals the timeout
		{"30s", "9s"}, // clearly below
	} {
		env := fullEnv()
		if c.timeout != "" {
			env["DELIVERY_PROMISE_TIMEOUT"] = c.timeout
		}
		if c.budget != "" {
			env["DELIVERY_PROMISE_BUDGET"] = c.budget
		}
		_, err := loadRuntime(envOf(env))
		if err == nil || !strings.Contains(err.Error(), "DELIVERY_PROMISE_BUDGET") || !strings.Contains(err.Error(), "DELIVERY_PROMISE_TIMEOUT") {
			t.Fatalf("timeout %q budget %q: %v", c.timeout, c.budget, err)
		}
	}
}

func TestLoadRuntimeNamesTheMissingVariable(t *testing.T) {
	for _, name := range []string{"DATABASE_URL", "KAFKA_BROKERS", "DELIVERY_PROMISE_URL", "DELIVERY_PROMISE_CONSUMER_GROUP", "ORDER_SOURCING_CONSUMER_GROUP", "SHIPPING_CONSUMER_GROUP", "LAST_MILE_CONSUMER_GROUP"} {
		env := fullEnv()
		delete(env, name)
		_, err := loadRuntime(envOf(env))
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("without %s: %v", name, err)
		}
	}
	env := fullEnv()
	env["KAFKA_BROKERS"] = " , "
	if _, err := loadRuntime(envOf(env)); !errors.Is(err, errMissingBrokers) {
		t.Fatalf("blank brokers: %v", err)
	}
}

func TestLoadRuntimeReadsThePromiseTimeout(t *testing.T) {
	env := fullEnv()
	env["DELIVERY_PROMISE_TIMEOUT"] = "750ms"
	rt, err := loadRuntime(envOf(env))
	if err != nil || rt.deliveryPromiseTimeout != 750*time.Millisecond {
		t.Fatalf("timeout = %v err %v", rt.deliveryPromiseTimeout, err)
	}
	for _, bad := range []string{"soon", "0s", "-1s"} {
		env["DELIVERY_PROMISE_TIMEOUT"] = bad
		if _, err := loadRuntime(envOf(env)); err == nil || !strings.Contains(err.Error(), "DELIVERY_PROMISE_TIMEOUT") {
			t.Fatalf("%q: %v", bad, err)
		}
	}
}

func TestParseRelayInterval(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": time.Second, "250ms": 250 * time.Millisecond, "2": 2 * time.Second, "0.5": 500 * time.Millisecond, "junk": time.Second, "-3s": time.Second, "0": time.Second} {
		if got := parseRelayInterval(raw, quiet()); got != want {
			t.Fatalf("%q = %v, want %v", raw, got, want)
		}
	}
}

func TestOutboxMaxAttempts(t *testing.T) {
	for raw, want := range map[string]int{"": 20, "5": 5, "0": 0, "\t7": 7, "-1": 20, "many": 20} {
		if got := outboxMaxAttempts(raw, quiet()); got != want {
			t.Fatalf("%q = %d, want %d", raw, got, want)
		}
	}
}

func TestShutdownDrainDelay(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": DefaultShutdownDrainDelay, "0": 0, "0s": 0, "2s": 2 * time.Second, "-1s": DefaultShutdownDrainDelay, "x": DefaultShutdownDrainDelay} {
		t.Setenv("SHUTDOWN_DRAIN_DELAY", raw)
		if got := shutdownDrainDelay(quiet()); got != want {
			t.Fatalf("%q = %v, want %v", raw, got, want)
		}
	}
}

func TestNewLoggerLevels(t *testing.T) {
	for level, want := range map[string]slog.Level{"debug": slog.LevelDebug, "WARN": slog.LevelWarn, "warning": slog.LevelWarn, "error": slog.LevelError, "info": slog.LevelInfo, "": slog.LevelInfo, "loud": slog.LevelInfo} {
		l := newLogger(level)
		for _, lvl := range []slog.Level{slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError} {
			if got := l.Enabled(context.Background(), lvl); got != (lvl >= want) {
				t.Fatalf("level %q: enabled(%v) = %v", level, lvl, got)
			}
		}
	}
	if getenv("CUSTOMER_ORDERING_UNSET", "fallback") != "fallback" {
		t.Fatal("getenv fallback")
	}
	t.Setenv("CUSTOMER_ORDERING_SET", "v")
	if getenv("CUSTOMER_ORDERING_SET", "fallback") != "v" {
		t.Fatal("getenv value")
	}
	if joinBrokers([]string{"a:1", "b:2"}) != "a:1,b:2" {
		t.Fatal("joinBrokers")
	}
}

func TestReadinessNeedsPostgresAndKafka(t *testing.T) {
	g := newReadiness(func(context.Context) error { return errors.New("down") }, []string{"127.0.0.1:1"})
	failing := g.Failing(context.Background())
	if len(failing) != 2 || failing[0] != "postgres" || failing[1] != "kafka" {
		t.Fatalf("failing = %v", failing)
	}
}

func TestWatchWorkersReportsADeadWorker(t *testing.T) {
	alive, dead := &worker{name: "alive", done: make(chan struct{})}, &worker{name: "dead", done: make(chan struct{})}
	close(dead.done)
	select {
	case name := <-watchWorkers(nil, alive, dead):
		if name != "dead" {
			t.Fatalf("died = %s", name)
		}
	case <-time.After(time.Second):
		t.Fatal("no worker reported")
	}
	close(alive.done)
}

func TestAwaitIsBoundedAndNilSafe(t *testing.T) {
	await(quiet(), nil)
	done := &worker{name: "w", done: make(chan struct{})}
	close(done.done)
	await(quiet(), done)
}

func serveOnce(t *testing.T, ctx context.Context, consumers []*worker, relay *worker) (*bytes.Buffer, *inboundhttp.Readiness, error) {
	t.Helper()
	var buf bytes.Buffer
	t.Setenv("SHUTDOWN_DRAIN_DELAY", "0")
	readiness := inboundhttp.NewReadiness(0, 0)
	srv := &http.Server{Addr: "127.0.0.1:0", Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second}
	closed := 0
	err := serveUntilSignal(ctx, slog.New(slog.NewTextHandler(&buf, nil)), srv, readiness, consumers, func() { closed++ }, nil, func() { closed++ }, relay, func() { closed++ })
	if closed == 0 {
		t.Fatal("the workers must be closed on every exit path")
	}
	return &buf, readiness, err
}

func TestServeUntilSignalShutsDownCleanlyWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	consumer, relay := &worker{name: "c", done: make(chan struct{})}, &worker{name: "relay", done: make(chan struct{})}
	// The workers stop only AFTER the context ends, as on a real shutdown; closing
	// them first would look like a worker that died on its own.
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
		time.Sleep(50 * time.Millisecond)
		close(consumer.done)
		close(relay.done)
	}()
	_, readiness, err := serveOnce(t, ctx, []*worker{consumer}, relay)
	if err != nil || readiness.Ready() {
		t.Fatalf("err = %v ready = %v (readiness must flip first)", err, readiness.Ready())
	}
}

func TestServeUntilSignalExitsWhenAWorkerDies(t *testing.T) {
	relay := &worker{name: "outbox-relay", done: make(chan struct{})}
	close(relay.done)
	_, _, err := serveOnce(t, context.Background(), nil, relay)
	if err == nil || !strings.Contains(err.Error(), "outbox-relay stopped unexpectedly") {
		t.Fatalf("err = %v", err)
	}
}

func TestServeUntilSignalReturnsAListenError(t *testing.T) {
	taken := httptest.NewServer(http.NotFoundHandler())
	defer taken.Close()
	srv := &http.Server{Addr: strings.TrimPrefix(taken.URL, "http://"), Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second}
	relay := &worker{name: "relay", done: make(chan struct{})}
	err := serveUntilSignal(context.Background(), quiet(), srv, inboundhttp.NewReadiness(0, 0), nil, func() {}, nil, func() {}, relay, func() {})
	if err == nil {
		t.Fatal("binding a taken port must fail")
	}
}

func TestLoadRuntimeReadsTheConsolidationSecret(t *testing.T) {
	rt, err := loadRuntime(envOf(fullEnv()))
	if err != nil || rt.consolidationSecret != "" {
		t.Fatalf("unset secret = %q, %v: want empty and no error (the feature is off)", rt.consolidationSecret, err)
	}
	env := fullEnv()
	env["CONSOLIDATION_KEY_SECRET"] = "0123456789abcdef"
	if rt, err = loadRuntime(envOf(env)); err != nil || rt.consolidationSecret != "0123456789abcdef" {
		t.Fatalf("16-byte secret = %q, %v", rt.consolidationSecret, err)
	}
	env["CONSOLIDATION_KEY_SECRET"] = "short"
	if _, err = loadRuntime(envOf(env)); err == nil || !strings.Contains(err.Error(), "CONSOLIDATION_KEY_SECRET") {
		t.Fatalf("a short secret must be refused naming the variable: %v", err)
	}
}

func TestConsolidationKeyerWarnsOnceWithoutASecret(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	keyer, err := consolidationKeyer("", logger)
	if err != nil || keyer != nil {
		t.Fatalf("no secret = %v, %v: want a nil keyer", keyer, err)
	}
	if got := strings.Count(buf.String(), "CONSOLIDATION_KEY_SECRET is not set"); got != 1 || !strings.Contains(buf.String(), "level=WARN") {
		t.Fatalf("want exactly one WARN, got %d in %q", got, buf.String())
	}
	buf.Reset()
	keyer, err = consolidationKeyer("0123456789abcdef", logger)
	if err != nil || keyer == nil || buf.Len() != 0 {
		t.Fatalf("a good secret = %v, %v, log %q: want a keyer and silence", keyer, err, buf.String())
	}
	if got := keyer.KeyFor("s", "a"); len(got) != 64 {
		t.Fatalf("key = %q", got)
	}
}

func TestLoadRuntimeReadsTheDeliveryChangePolicy(t *testing.T) {
	for raw, want := range map[string]bool{"": false, "off": false, "later-day": true} {
		env := fullEnv()
		env["DELIVERY_CHANGE_POLICY"] = raw
		rt, err := loadRuntime(envOf(env))
		if err != nil || rt.deliveryChanges != want {
			t.Fatalf("policy %q: enabled=%v err=%v, want %v", raw, rt.deliveryChanges, err, want)
		}
	}
	env := fullEnv()
	env["DELIVERY_CHANGE_POLICY"] = "on"
	if _, err := loadRuntime(envOf(env)); err == nil || !strings.Contains(err.Error(), "DELIVERY_CHANGE_POLICY") {
		t.Fatalf("err = %v, want a boot error naming DELIVERY_CHANGE_POLICY", err)
	}
}
