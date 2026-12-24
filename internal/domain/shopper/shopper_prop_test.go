package shopper

import (
	"errors"
	"testing"

	"github.com/claudioed/customer-ordering/internal/domain/shared"
)

// FuzzRegisterEmail: Register never panics; an accepted e-mail is stored normalised, normalising
// it again is a no-op, and the shopper restores from its own snapshot.
func FuzzRegisterEmail(f *testing.F) {
	for _, s := range []string{"ana@example.com", " ANA@Example.COM ", "a@b", "<a@b.co>", "x@y.z\x00", "a b@c.de"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, email string) {
		s, err := Register(NewShopper{ID: "shopper-1", Email: email}, t0)
		if err != nil {
			if !errors.Is(err, shared.ErrValidation) {
				t.Fatalf("Register(%q) = %v, not a validation error", email, err)
			}
			return
		}
		if NormalizeEmail(s.Email()) != s.Email() {
			t.Fatalf("stored e-mail %q is not normalised", s.Email())
		}
		if _, err := Restore(s.Snapshot()); err != nil {
			t.Fatalf("an accepted e-mail %q does not restore: %v", email, err)
		}
	})
}
