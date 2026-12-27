package kafka

import (
	"context"
	"log/slog"

	"github.com/claudioed/customer-ordering/internal/application/usecases"
)

// last-mile-delivery's integration topic and the two answers consumed from it
// (ADR 0023; contract restated in apis/asyncapi.yaml).
const (
	LastMileTopic           = "retailnetwork.last-mile-delivery.events"
	typePrefixDeliveryHold  = "com.retailnetwork.logistics.last-mile-delivery.deliveryhold."
	TypeDeliveryHoldAccept  = typePrefixDeliveryHold + "DeliveryHoldAccepted"
	TypeDeliveryHoldRefused = typePrefixDeliveryHold + "DeliveryHoldRefused"
)

type deliveryHoldData struct {
	ChangeID     string `json:"changeId"`
	OrderID      string `json:"orderId"`
	GroupNo      int    `json:"groupNo"`
	AssignmentID string `json:"assignmentId"`
	Reason       string `json:"reason"`
}

func deliveryHoldHandler(c usecases.Consumer, what string, accepted bool) HandlerFunc {
	return handler(what, func(d deliveryHoldData) error {
		if err := need(what, "changeId", d.ChangeID, "orderId", d.OrderID, "assignmentId", d.AssignmentID); err != nil {
			return err
		}
		return needGroup(what, d.GroupNo)
	}, func(ctx context.Context, m usecases.Meta, d deliveryHoldData) error {
		return c.ApplyDeliveryHoldAnswer(ctx, m, usecases.DeliveryHoldAnswer{
			ChangeID: d.ChangeID, OrderID: d.OrderID, GroupNo: d.GroupNo, AssignmentID: d.AssignmentID, Accepted: accepted, Reason: d.Reason,
		})
	})
}

// LastMileHandlers maps last-mile-delivery's hold answers to the consumer use case.
func LastMileHandlers(c usecases.Consumer) map[string]HandlerFunc {
	return map[string]HandlerFunc{
		TypeDeliveryHoldAccept:  deliveryHoldHandler(c, "DeliveryHoldAccepted", true),
		TypeDeliveryHoldRefused: deliveryHoldHandler(c, "DeliveryHoldRefused", false),
	}
}

// NewLastMileConsumer reads last-mile-delivery's topic under groupID
// (LAST_MILE_CONSUMER_GROUP at the composition root).
func NewLastMileConsumer(brokers []string, groupID string, c usecases.Consumer, logger *slog.Logger) *Consumer {
	return NewConsumerForTopic("last-mile-delivery consumer", brokers, LastMileTopic, groupID, LastMileHandlers(c), logger)
}
