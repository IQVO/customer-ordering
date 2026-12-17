package bdd

import (
	"context"
	"fmt"

	"github.com/cucumber/godog"

	"github.com/claudioed/customer-ordering/internal/application/usecases"
)

// registerRuleRiskClearedSteps feeds timed risk facts of delivery-promise
// (PromiseAtRisk.detectedAt, PromiseRiskCleared.clearedAt; ADR 0021).
func registerRuleRiskClearedSteps(sc *godog.ScenarioContext, w *world) {
	sc.Step(`^delivery-promise reports the promise of group (\d+) at risk with "([^"]*)" detected at minute (\d+)$`, func(n int, reason string, minute int) error {
		return w.consumer().ApplyPromiseAtRisk(context.Background(), w.meta("PromiseAtRisk"), usecases.PromiseAtRisk{
			PromiseID: fmt.Sprintf("p-%d", n), OrderID: w.orderID, Reason: reason, DetectedAt: at(minute),
		})
	})
	sc.Step(`^delivery-promise clears the risk of the promise of group (\d+) at minute (\d+)$`, func(n, minute int) error {
		return w.consumer().ApplyPromiseRiskCleared(context.Background(), w.meta("PromiseRiskCleared"), usecases.PromiseRiskCleared{
			PromiseID: fmt.Sprintf("p-%d", n), OrderID: w.orderID, GroupNo: n, ClearedReason: "PREDICTED_LATE", ClearedAt: at(minute),
		})
	})
}
