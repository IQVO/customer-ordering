package deliverypromise

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/claudioed/customer-ordering/internal/application/errdesc"
	"github.com/claudioed/customer-ordering/internal/application/ports"
)

// The upstream problem detail is for the client only, never for telemetry.
func TestRefusalDetailStaysOutOfTelemetry(t *testing.T) {
	const detail = "no capacity for jane.doe@example.com"
	for _, c := range []struct {
		status int
		slug   string
		want   error
	}{
		{409, "promise-capacity-exhausted", ports.ErrPromiseCapacityExhausted},
		{404, "not-found", ports.ErrPromiseOfferNotQuotable},
		{400, "bad-request", ports.ErrPromiseContract},
	} {
		err := fmt.Errorf("make promise: %w", mapRefusal(c.status, []byte(`{"type":"x/`+c.slug+`","detail":"`+detail+`"}`)))
		if !errors.Is(err, c.want) || !strings.Contains(err.Error(), detail) {
			t.Errorf("%d: err = %v", c.status, err)
		}
		if got := errdesc.Safe(err); strings.Contains(got, detail) || !strings.Contains(got, c.want.Error()) {
			t.Errorf("%d: telemetry text = %q", c.status, got)
		}
	}
}
