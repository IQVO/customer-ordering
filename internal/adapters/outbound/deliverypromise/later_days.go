package deliverypromise

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/application/promising"
)

var _ ports.LaterDaysReader = (*Gateway)(nil)

type laterDaysResponse struct {
	Days []struct {
		DeliveryDay string    `json:"deliveryDay"`
		WindowStart time.Time `json:"windowStart"`
		WindowEnd   time.Time `json:"windowEnd"`
		TimeZone    string    `json:"timeZone"`
	} `json:"days"`
}

// LaterDays implements ports.LaterDaysReader: GET /promises/{id}/later-days. A
// read, so it carries no Idempotency-Key. An unknown promise (404) offers no
// day; a day that is not a date is dropped.
func (g *Gateway) LaterDays(ctx context.Context, promiseID string) ([]promising.LaterDay, error) {
	var resp laterDaysResponse
	err := g.withRetry(ctx, "later-days", func() error {
		return g.send(ctx, http.MethodGet, "/promises/"+url.PathEscape(promiseID)+"/later-days", "", nil, &resp)
	})
	var r *refusal
	if errors.As(err, &r) && r.status == "404" {
		return []promising.LaterDay{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]promising.LaterDay, 0, len(resp.Days))
	for _, d := range resp.Days {
		if _, perr := time.Parse(time.DateOnly, d.DeliveryDay); perr != nil {
			continue
		}
		out = append(out, promising.LaterDay{
			DeliveryDay: d.DeliveryDay, WindowStart: d.WindowStart.UTC().Format(time.RFC3339),
			WindowEnd: d.WindowEnd.UTC().Format(time.RFC3339), TimeZone: zone(d.TimeZone),
		})
	}
	return out, nil
}
