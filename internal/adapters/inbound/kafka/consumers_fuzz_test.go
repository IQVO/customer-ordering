package kafka_test

import (
	"encoding/json"
	"errors"
	"testing"

	kafkaconsumer "github.com/claudioed/customer-ordering/internal/adapters/inbound/kafka"
	"github.com/claudioed/customer-ordering/internal/domain/shared"
)

var fuzzedTypes = []string{
	kafkaconsumer.TypePromiseAtRisk, kafkaconsumer.TypePromiseRevised, kafkaconsumer.TypePromiseKept, kafkaconsumer.TypePromiseBroken,
	kafkaconsumer.TypePromiseUnkeepable, kafkaconsumer.TypePromiseRiskCleared,
	kafkaconsumer.TypeFulfillmentLocked, kafkaconsumer.TypeFulfillmentShipped, kafkaconsumer.TypeFulfillmentUnsourceable,
	kafkaconsumer.TypeFulfillmentCancelled, kafkaconsumer.TypeFulfillmentCancelRefuse,
	kafkaconsumer.TypeLabelIssued, kafkaconsumer.TypeLabelVoided, kafkaconsumer.TypePackageScanned, kafkaconsumer.TypePackageDelivered,
	kafkaconsumer.TypePackageReadyForCollection, kafkaconsumer.TypePackageCollected, kafkaconsumer.TypePackageException,
	kafkaconsumer.TypePackageLost, kafkaconsumer.TypePackageReturned, kafkaconsumer.TypePackageEtaWindowAssigned,
	kafkaconsumer.TypePackageDeliveryPointFlagged,
	"com.retailnetwork.somebody.else.Unrelated",
}

// fuzzConsumers are the three domain consumers over one world: one placed order of two groups.
func fuzzConsumers(w *world) []*kafkaconsumer.Consumer {
	promise := &kafkaconsumer.Consumer{
		Name: "delivery-promise", Topic: kafkaconsumer.DeliveryPromiseTopic, Handlers: kafkaconsumer.DeliveryPromiseHandlers(w.consumer()),
		Logger: testLogger(), Retry: fastRetry, DLQ: &fakeDLQWriter{}, DeadLetterInvalid: true,
	}
	return []*kafkaconsumer.Consumer{promise, w.sourcing(), w.shipping()}
}

// fuzzOutcomeOK classifies what HandleMessage may return with fakes that never fail: nil (handled or
// skipped), poison (dead-lettered at once), or shared.ErrValidation, the one documented retryable
// outcome. A payload that passes the adapter's required-field checks but is refused by the domain
// (FulfillmentLocked without a nodeId, a malformed assignment id, a tracking number with padding)
// comes back as a plain validation error, so the run loop retries it with capped backoff and
// dead-letters it after domainMaxHandlerAttempts (bounded; PBT.md "Observations"). Any other error
// would mean a transient failure that cannot happen with these fakes.
func fuzzOutcomeOK(err error) bool {
	return err == nil || errors.Is(err, kafkaconsumer.ErrPoison) || errors.Is(err, shared.ErrValidation)
}

// FuzzConsumersEventData drives the real use cases (in-memory store, one placed order) with a
// well-formed CloudEvent around ANY data payload, of every consumed type: it never panics, and the
// outcome is nil (handled or skipped) or classified as poison (dead-lettered at once), apart from the
// documented validation outcome of fuzzOutcomeOK. The event time is fuzzed too (present or absent).
func FuzzConsumersEventData(f *testing.F) {
	f.Add(uint8(0), []byte(`{"promiseId":"p-1","orderId":"order-1","reason":"x","detectedAt":"2026-10-23T10:00:00Z"}`), true)
	f.Add(uint8(1), []byte(`{"promiseId":"p-1","orderId":"order-1","revisionNo":2,"deliverByEarliest":"2026-10-25T10:00:00Z","deliverByLatest":"2026-10-26T10:00:00Z","timeZone":"America/Chicago"}`), true)
	f.Add(uint8(4), []byte(`{"promiseId":"p-1","orderId":"order-1","groupNo":1,"reason":"late"}`), true)
	f.Add(uint8(6), []byte(`{"assignmentId":"as-1","orderId":"order-1","groupNo":1,"nodeId":"fc-1","lockedAt":"2026-10-23T11:00:00Z"}`), true)
	f.Add(uint8(7), []byte(`{"assignmentId":"as-1","orderId":"order-1","groupNo":1,"trackingNumbers":["T1"],"shippedAt":"2026-10-23T12:00:00Z"}`), true)
	f.Add(uint8(9), []byte(`{"orderId":"order-1","groupNo":-5}`), false)
	f.Add(uint8(14), []byte(`{"trackingNumber":"T1","orderId":"order-1","deliveredAt":"2026-10-24T12:00:00Z"}`), true)
	f.Add(uint8(18), []byte(`{"trackingNumber":"T1","orderId":"order-1"}`), true)
	f.Add(uint8(19), []byte(`null`), true)
	f.Add(uint8(7), []byte(`[1,2]`), true)
	f.Add(uint8(14), []byte(`not json at all`), true)
	f.Fuzz(func(t *testing.T, typeIdx uint8, data []byte, withTime bool) {
		w := newWorld(t)
		typ := fuzzedTypes[int(typeIdx)%len(fuzzedTypes)]
		env := map[string]any{
			"specversion": "1.0", "id": "ev-1", "source": "/fuzz", "type": typ, "subject": orderID, "datacontenttype": "application/json",
		}
		if withTime {
			env["time"] = "2026-10-23T10:00:00Z"
		}
		if json.Valid(data) {
			env["data"] = json.RawMessage(data)
		} else {
			env["data"] = string(data)
		}
		raw, err := json.Marshal(env)
		if err != nil {
			t.Skip()
		}
		for _, c := range fuzzConsumers(w) {
			if err := c.HandleMessage(t.Context(), raw); !fuzzOutcomeOK(err) {
				t.Fatalf("%s returned an unexpected error %v for %s data %q", c.Name, err, typ, data)
			}
		}
	})
}

// FuzzConsumersRawMessage: any bytes on the topic never panic a consumer; bytes that are not a CloudEvent
// of a handled type are skipped (nil), a handled type with a broken payload is poison (a bare envelope
// of a handled type is one: the fuzzer found it, testdata/fuzz keeps it as a seed).
func FuzzConsumersRawMessage(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add([]byte(`not json`))
	f.Add([]byte{0x00, 0xff, '{'})
	f.Add(locked("ev-1", 1))
	f.Fuzz(func(t *testing.T, raw []byte) {
		w := newWorld(t)
		for _, c := range fuzzConsumers(w) {
			if err := c.HandleMessage(t.Context(), raw); !fuzzOutcomeOK(err) {
				t.Fatalf("%s returned %v for raw %q", c.Name, err, raw)
			}
		}
	})
}
