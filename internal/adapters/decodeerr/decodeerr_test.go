package decodeerr_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/claudioed/customer-ordering/internal/adapters/decodeerr"
)

func TestDescribeNeverQuotesThePayload(t *testing.T) {
	var v struct {
		N  int       `json:"n"`
		At time.Time `json:"at"`
	}
	for payload, want := range map[string]string{
		`{"n":"secret-value"}`:  `field "n"`,
		`{"n":1e999999}`:        `field "n"`,
		`{"at":"secret-value"}`: "invalid timestamp",
		`{secret-value`:         "invalid JSON at offset",
	} {
		err := json.Unmarshal([]byte(payload), &v)
		got := decodeerr.Describe(err).Error()
		if !strings.Contains(got, want) || strings.Contains(got, "secret") || strings.Contains(got, "999999") {
			t.Errorf("Describe(%s) = %q, want it to contain %q and no payload", payload, got, want)
		}
	}
	if got := decodeerr.Describe(errors.New("found bytes secret-value")).Error(); got != "cannot be decoded" {
		t.Errorf("unknown error described as %q", got)
	}
}
