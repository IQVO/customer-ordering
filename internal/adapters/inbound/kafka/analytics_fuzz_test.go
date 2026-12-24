package kafka

import (
	"context"
	"encoding/json"
	"testing"

	kafkago "github.com/segmentio/kafka-go"

	"github.com/claudioed/customer-ordering/internal/adapters/kafka/cloudevents"
)

// fuzzProjectedTypes are the three projected CloudEvents types plus an unrelated one.
var fuzzProjectedTypes = []string{
	cloudevents.Type(entityCustomerOrder, "CustomerOrderPlaced"), cloudevents.Type(entityCustomerOrder, "CustomerOrderCancelled"),
	cloudevents.Type(entityOrder, "ShopperNoticeDecided"), "com.retailnetwork.somebody.else.Unrelated",
}

// FuzzAnalyticsConsumerEventData: a well-formed CloudEvent around ANY data, of each projected
// type: HandleMessage never panics and, with a projection and a dead-letter writer that never
// fail, always returns nil (every deterministic problem is dead-lettered, never retried). A
// projected event reaching the projection is valid, and a message is either projected or dead
// lettered or skipped, never two of these.
func FuzzAnalyticsConsumerEventData(f *testing.F) {
	f.Add(uint8(0), []byte(`{"orderId":"o-1","placedAt":"2026-11-03T11:30:00Z","groups":[{"tier":"CONSOLIDATED"}]}`), "o-1", true)
	f.Add(uint8(1), []byte(`{"orderId":"o-1","cancelledAt":"2026-11-03T11:30:00Z"}`), "o-1", true)
	f.Add(uint8(2), []byte(`{"orderId":"o-1","family":"GROUP_LOST","noticeKey":"k","decidedAt":"2026-11-03T11:30:00Z"}`), "o-1", false)
	f.Add(uint8(0), []byte(`{"orderId":"o-1","placedAt":"2026-11-03T11:30:00Z","groups":[{"tier":"NEXT_DAY"}]}`), "o-2", true)
	f.Add(uint8(1), []byte(`[1]`), "o-1", true)
	f.Fuzz(func(t *testing.T, typeIdx uint8, data []byte, subject string, withTime bool) {
		env := map[string]any{
			"specversion": "1.0", "id": "ev-1", "source": "/fuzz", "type": fuzzProjectedTypes[int(typeIdx)%len(fuzzProjectedTypes)],
			"subject": subject, "datacontenttype": "application/json",
		}
		if withTime {
			env["time"] = "2026-11-03T12:00:00Z"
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
		proj, dlq := &fakeProjection{}, &runDLQ{}
		c := analyticsConsumer(proj, dlq, nil)
		if err := c.HandleMessage(context.Background(), kafkago.Message{Value: raw}); err != nil {
			t.Fatalf("returned %v for %s", err, raw)
		}
		if len(proj.events) > 1 || len(proj.events) == 1 && len(dlq.msgs) != 0 {
			t.Fatalf("%d projected and %d dead-lettered for one message", len(proj.events), len(dlq.msgs))
		}
		wire := wireSubject(t, subject)
		for _, e := range proj.events {
			if e.Validate() != nil || e.OrderID != wire {
				t.Fatalf("projected an invalid event %+v for subject %q", e, subject)
			}
		}
	})
}

// wireSubject is the subject as the consumer receives it: json.Marshal writes invalid UTF-8 as
// U+FFFD, so the envelope on the wire can differ from the raw fuzz string (nightly crasher
// 545d090156b8db54: subject "\x89-1" arrives as "\ufffd-1", and so does the data's orderId).
func wireSubject(t *testing.T, subject string) string {
	t.Helper()
	var wire string
	if b, err := json.Marshal(subject); err != nil || json.Unmarshal(b, &wire) != nil {
		t.Fatalf("subject %q does not round trip through JSON", subject)
	}
	return wire
}

// FuzzAnalyticsConsumerRawMessage: any bytes never panic the projector's consumer and are skipped (nil).
func FuzzAnalyticsConsumerRawMessage(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add([]byte(`not json`))
	f.Add([]byte{0x00, 0xff, '{'})
	f.Fuzz(func(t *testing.T, raw []byte) {
		proj, dlq := &fakeProjection{}, &runDLQ{}
		if err := analyticsConsumer(proj, dlq, nil).HandleMessage(context.Background(), kafkago.Message{Value: raw}); err != nil {
			t.Fatalf("returned %v for raw %q", err, raw)
		}
		if len(proj.events) > 1 || len(proj.events) == 1 && len(dlq.msgs) != 0 {
			t.Fatalf("%d projected and %d dead-lettered for one message %q", len(proj.events), len(dlq.msgs), raw)
		}
	})
}

// TestAnalyticsFuzzSeedsProject guards the oracle of FuzzAnalyticsConsumerEventData: the first seed is
// a well-formed placed event, so a projected-event branch is exercised and not only the skip branch.
func TestAnalyticsFuzzSeedsProject(t *testing.T) {
	raw, err := json.Marshal(map[string]any{
		"specversion": "1.0", "id": "ev-1", "source": "/fuzz", "type": fuzzProjectedTypes[0], "subject": "o-1",
		"time": "2026-11-03T12:00:00Z", "datacontenttype": "application/json",
		"data": map[string]any{"orderId": "o-1", "placedAt": "2026-11-03T11:30:00Z", "groups": []any{map[string]any{"tier": "CONSOLIDATED"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	proj, dlq := &fakeProjection{}, &runDLQ{}
	if err := analyticsConsumer(proj, dlq, nil).HandleMessage(context.Background(), kafkago.Message{Value: raw}); err != nil || len(proj.events) != 1 || len(dlq.msgs) != 0 {
		t.Fatalf("err=%v projected=%d dead-lettered=%d", err, len(proj.events), len(dlq.msgs))
	}
}
