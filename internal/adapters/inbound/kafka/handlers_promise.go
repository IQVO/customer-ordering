package kafka

import (
	"context"
	"fmt"

	"github.com/claudioed/customer-ordering/internal/application/usecases"
)

// DeliveryPromiseHandlers maps delivery-promise's events to the consumer use cases.
func DeliveryPromiseHandlers(c usecases.Consumer) map[string]HandlerFunc {
	return map[string]HandlerFunc{
		TypePromiseAtRisk: handler("PromiseAtRisk", func(d promiseAtRiskData) error {
			return need("PromiseAtRisk", "promiseId", d.PromiseID, "orderId", d.OrderID)
		}, func(ctx context.Context, m usecases.Meta, d promiseAtRiskData) error {
			return c.ApplyPromiseAtRisk(ctx, m, usecases.PromiseAtRisk{PromiseID: d.PromiseID, OrderID: d.OrderID, Reason: d.Reason, DetectedAt: d.DetectedAt})
		}),
		TypePromiseRiskCleared: handler("PromiseRiskCleared", func(d promiseRiskClearedData) error {
			return need("PromiseRiskCleared", "promiseId", d.PromiseID, "orderId", d.OrderID)
		}, func(ctx context.Context, m usecases.Meta, d promiseRiskClearedData) error {
			return c.ApplyPromiseRiskCleared(ctx, m, usecases.PromiseRiskCleared{
				PromiseID: d.PromiseID, OrderID: d.OrderID, GroupNo: d.GroupNo, ClearedReason: d.ClearedReason, ClearedAt: d.ClearedAt,
			})
		}),
		TypePromiseRevised: handler("PromiseRevised", func(d promiseRevisedData) error {
			if err := need("PromiseRevised", "promiseId", d.PromiseID, "orderId", d.OrderID); err != nil {
				return err
			}
			if d.RevisionNo < 1 || d.DeliverByEarliest.IsZero() || d.DeliverByLatest.IsZero() {
				return fmt.Errorf("%w: PromiseRevised needs revisionNo >= 1 and the new window", errBadPayload)
			}
			return nil
		}, func(ctx context.Context, m usecases.Meta, d promiseRevisedData) error {
			return c.ApplyPromiseRevised(ctx, m, usecases.PromiseRevised{
				PromiseID: d.PromiseID, OrderID: d.OrderID, RevisionNo: d.RevisionNo, DeliverByEarliest: d.DeliverByEarliest,
				DeliverByLatest: d.DeliverByLatest, TimeZone: revisedZone(d.TimeZone), ShipBy: d.ShipBy, NodeID: d.NodeID, Reason: d.Reason,
			})
		}),
		TypePromiseKept: handler("PromiseKept", func(d promiseKeptData) error {
			return need("PromiseKept", "promiseId", d.PromiseID, "orderId", d.OrderID)
		}, func(ctx context.Context, m usecases.Meta, d promiseKeptData) error {
			return c.ApplyPromiseKept(ctx, m, usecases.PromiseKept{PromiseID: d.PromiseID, OrderID: d.OrderID})
		}),
		TypePromiseBroken: handler("PromiseBroken", func(d promiseBrokenData) error {
			return need("PromiseBroken", "promiseId", d.PromiseID, "orderId", d.OrderID)
		}, func(ctx context.Context, m usecases.Meta, d promiseBrokenData) error {
			return c.ApplyPromiseBroken(ctx, m, usecases.PromiseBroken{PromiseID: d.PromiseID, OrderID: d.OrderID, LateByMinutes: d.LateByMinutes})
		}),
		TypePromiseUnkeepable: handler("PromiseUnkeepable", func(d promiseUnkeepableData) error {
			if err := need("PromiseUnkeepable", "promiseId", d.PromiseID, "orderId", d.OrderID); err != nil {
				return err
			}
			return needGroup("PromiseUnkeepable", d.GroupNo)
		}, func(ctx context.Context, m usecases.Meta, d promiseUnkeepableData) error {
			return c.ApplyPromiseUnkeepable(ctx, m, usecases.PromiseUnkeepable{PromiseID: d.PromiseID, OrderID: d.OrderID, GroupNo: d.GroupNo, Reason: d.Reason})
		}),
	}
}
