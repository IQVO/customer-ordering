package kafka

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	kafkago "github.com/segmentio/kafka-go"

	"github.com/claudioed/customer-ordering/internal/adapters/kafka/cloudevents"
	"github.com/claudioed/customer-ordering/internal/application/outbox"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
	"github.com/claudioed/customer-ordering/internal/domain/notice"
	"github.com/claudioed/customer-ordering/internal/domain/shared"
)

// Topic is this service's integration-event topic.
const Topic = "retailnetwork.customer-ordering.events"

// schemaVersion is the dataschema version of every payload below.
const schemaVersion = 1

// Wire payloads (CloudEvents `data`, camelCase JSON) pinned by
// apis/asyncapi.yaml. Timestamps are RFC 3339 UTC; arrays are always present.

type lineData struct {
	LineNo        int    `json:"lineNo"`
	CatalogItemID string `json:"catalogItemId"`
	Quantity      int    `json:"quantity"`
}

type placedGroupData struct {
	GroupNo           int        `json:"groupNo"`
	PromiseID         string     `json:"promiseId"`
	Tier              string     `json:"tier"`
	WitnessNodeID     string     `json:"witnessNodeId"`
	ShipBy            string     `json:"shipBy"`
	DeliverByEarliest string     `json:"deliverByEarliest"`
	DeliverByLatest   string     `json:"deliverByLatest"`
	TimeZone          string     `json:"timeZone,omitempty"`
	Lines             []lineData `json:"lines"`
	// ChosenDeliveryDay and ConsolidationEligible: CONSOLIDATED groups only,
	// omitted when unknown; an absent eligibility is never false (ADR 0013).
	ChosenDeliveryDay     string `json:"chosenDeliveryDay,omitempty"`
	ConsolidationEligible *bool  `json:"consolidationEligible,omitempty"`
}

type placedData struct {
	OrderID                 string            `json:"orderId"`
	ShopperID               string            `json:"shopperId"`
	PickupPointID           string            `json:"pickupPointId,omitempty"`
	DestinationPostalPrefix string            `json:"destinationPostalPrefix"`
	PlacedAt                string            `json:"placedAt"`
	Groups                  []placedGroupData `json:"groups"`
	// ConsolidationKey is the keyed hash of shopper and ship-to (ADR 0012);
	// omitted when the service has no secret.
	ConsolidationKey string `json:"consolidationKey,omitempty"`
}

type cancelledData struct {
	OrderID     string `json:"orderId"`
	Reason      string `json:"reason"`
	CancelledAt string `json:"cancelledAt"`
	GroupNos    []int  `json:"groupNos"`
}

// noticeFactData is the `fact` of ShopperNoticeDecided: only the codes of the
// family, already public on the CO/DP/ST events (ADR 0017).
type noticeFactData struct {
	DeliverByLatest string `json:"deliverByLatest,omitempty"`
	EtaStart        string `json:"etaStart,omitempty"`
	EtaEnd          string `json:"etaEnd,omitempty"`
	Reason          string `json:"reason,omitempty"`
	Status          string `json:"status,omitempty"`
	DetectedAt      string `json:"detectedAt,omitempty"`
}

type shopperNoticeDecidedData struct {
	OrderID       string         `json:"orderId"`
	GroupNo       int            `json:"groupNo"`
	Family        string         `json:"family"`
	Notifier      string         `json:"notifier"`
	PolicyVersion int            `json:"policyVersion"`
	NoticeKey     string         `json:"noticeKey"`
	DecidedAt     string         `json:"decidedAt"`
	Fact          noticeFactData `json:"fact"`
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// tsIfSet renders an optional fact instant, "" when the fact does not carry it.
func tsIfSet(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return ts(t)
}

// Encoder implements outbox.Encoder: each domain event becomes one outbox
// message holding the CloudEvents bytes, the Kafka key (the orderId) and the
// content-type header. The CloudEvents `id` is minted HERE, once, and persisted
// with the outbox row, so a relay retry republishes the same id.
type Encoder struct {
	// NewID mints a CloudEvents id; uuid.NewString when nil.
	NewID func() string
	// Topic overrides the destination topic (Topic when empty); tests use it
	// to isolate their topic on a shared broker.
	Topic string
}

// NewEncoder returns an Encoder minting random UUID v4 ids.
func NewEncoder() *Encoder { return &Encoder{NewID: uuid.NewString} }

var _ outbox.Encoder = (*Encoder)(nil)

// Encode encodes events in order. An event type it does not publish is a
// programming error and fails the whole call.
func (e *Encoder) Encode(events ...shared.Event) ([]outbox.Message, error) {
	newID := e.NewID
	if newID == nil {
		newID = uuid.NewString
	}
	out := make([]outbox.Message, 0, len(events))
	for _, ev := range events {
		data, err := payloadFor(ev)
		if err != nil {
			return nil, err
		}
		msg, err := buildMessage(ev, newID(), e.topic(), data)
		if err != nil {
			return nil, err
		}
		out = append(out, msg)
	}
	return out, nil
}

func (e *Encoder) topic() string {
	if e.Topic != "" {
		return e.Topic
	}
	return Topic
}

func buildMessage(ev shared.Event, id, topic string, data any) (outbox.Message, error) {
	value, err := cloudevents.New(cloudevents.Spec{
		ID: id, Entity: ev.Entity(), EventName: ev.EventName(), Subject: ev.SubjectID(), Time: ev.OccurredAt(),
		Stream: cloudevents.StreamEvents, Version: schemaVersion, Data: data,
	})
	if err != nil {
		return outbox.Message{}, fmt.Errorf("encode %s: %w", ev.EventName(), err)
	}
	ct := cloudevents.ContentTypeHeader()
	return outbox.Message{
		EventID: id, Topic: topic, EventType: cloudevents.Type(ev.Entity(), ev.EventName()), Subject: ev.SubjectID(),
		Key: []byte(ev.SubjectID()), DataSchema: cloudevents.DataSchema(cloudevents.StreamEvents, ev.EventName(), schemaVersion),
		Value: value, Headers: []outbox.Header{{Key: ct.Key, Value: string(ct.Value)}},
	}, nil
}

func payloadFor(ev shared.Event) (any, error) {
	switch e := ev.(type) {
	case customerorder.CustomerOrderPlaced:
		return placedPayload(e), nil
	case customerorder.CustomerOrderCancelled:
		return cancelledData{OrderID: string(e.OrderID), Reason: e.Reason, CancelledAt: ts(e.CancelledAt), GroupNos: append([]int{}, e.GroupNos...)}, nil
	case notice.ShopperNoticeDecided:
		return shopperNoticeDecidedData{
			OrderID: e.OrderID, GroupNo: e.GroupNo, Family: string(e.Family), Notifier: string(e.Notifier),
			PolicyVersion: e.PolicyVersion, NoticeKey: e.NoticeKey, DecidedAt: ts(e.DecidedAt), Fact: noticeFactData{
				DeliverByLatest: tsIfSet(e.Fact.DeliverByLatest), EtaStart: tsIfSet(e.Fact.EtaStart), EtaEnd: tsIfSet(e.Fact.EtaEnd),
				Reason: e.Fact.Reason, Status: e.Fact.Status, DetectedAt: tsIfSet(e.Fact.DetectedAt),
			},
		}, nil
	}
	if data, ok := deliveryChangePayload(ev); ok {
		return data, nil
	}
	return nil, fmt.Errorf("kafka encoder: %T is not a published event", ev)
}

func placedPayload(e customerorder.CustomerOrderPlaced) placedData {
	groups := make([]placedGroupData, len(e.Groups))
	for i, g := range e.Groups {
		lines := make([]lineData, len(g.Lines))
		for j, l := range g.Lines {
			lines[j] = lineData{LineNo: l.LineNo, CatalogItemID: l.CatalogItemID, Quantity: l.Quantity}
		}
		groups[i] = placedGroupData{
			GroupNo: g.GroupNo, PromiseID: g.PromiseID, Tier: string(g.Tier), WitnessNodeID: g.WitnessNodeID, ShipBy: ts(g.ShipBy),
			DeliverByEarliest: ts(g.DeliverByEarliest), DeliverByLatest: ts(g.DeliverByLatest), TimeZone: g.TimeZone, Lines: lines,
			ChosenDeliveryDay: g.ChosenDeliveryDay, ConsolidationEligible: g.ConsolidationEligible,
		}
	}
	return placedData{
		OrderID: string(e.OrderID), ShopperID: e.ShopperID, PickupPointID: e.PickupPointID, DestinationPostalPrefix: e.DestinationPostalPrefix,
		PlacedAt: ts(e.PlacedAt), Groups: groups,
		ConsolidationKey: e.ConsolidationKey,
	}
}

// Headers converts the stored outbox headers to Kafka headers.
func Headers(hs []outbox.Header) []kafkago.Header {
	out := make([]kafkago.Header, len(hs))
	for i, h := range hs {
		out[i] = kafkago.Header{Key: h.Key, Value: []byte(h.Value)}
	}
	return out
}

// Writer is the part of *kafkago.Writer the relay sink needs.
type Writer interface {
	WriteMessages(ctx context.Context, msgs ...kafkago.Message) error
}

// Sink writes outbox messages to Kafka; each message names its own topic, so
// the writer behind it has none (see NewWriter).
type Sink struct{ W Writer }

// Send writes msgs, in order, and returns when the broker acknowledged them.
func (s Sink) Send(ctx context.Context, msgs ...outbox.Message) error {
	out := make([]kafkago.Message, len(msgs))
	for i, m := range msgs {
		out[i] = kafkago.Message{Topic: m.Topic, Key: m.Key, Value: m.Value, Headers: Headers(m.Headers)}
	}
	end := startPublish(ctx, out)
	err := s.W.WriteMessages(ctx, out...)
	end(err)
	if err != nil {
		return fmt.Errorf("write %d messages to kafka: %w", len(out), err)
	}
	return nil
}
