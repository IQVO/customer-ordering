package shopper

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"pgregory.net/rapid"

	"github.com/claudioed/customer-ordering/internal/domain/shared"
	"github.com/claudioed/customer-ordering/internal/domain/shipto"
)

// propAddrHarness adds addresses under ids drawn from a pool larger than the cap, with valid and
// invalid addresses, and checks the cap, the replay rule (an id the shopper holds is a no-op that
// keeps the first address), the version and the persisted form.
type propAddrHarness struct {
	s     *Shopper
	known map[AddressID]shipto.ShipTo
}

func propAddrID(t *rapid.T) AddressID {
	return AddressID(fmt.Sprintf("addr-%d", rapid.IntRange(0, 29).Draw(t, "id")))
}

func (h *propAddrHarness) add(t *rapid.T) {
	id := propAddrID(t)
	a := addr()
	a.Line1 = rapid.SampledFrom([]string{"1 Sample Street", "2 Other Road"}).Draw(t, "line1")
	if rapid.IntRange(0, 5).Draw(t, "bad") == 0 {
		a.CountryCode = "usa"
	}
	before := h.s.Snapshot()
	err := h.s.AddSavedAddress(id, a)
	after := h.s.Snapshot()
	_, held := h.known[id]
	switch {
	case a.Validate() != nil:
		if !errors.Is(err, shared.ErrValidation) || !reflect.DeepEqual(before, after) {
			t.Fatalf("an invalid address gave %v or changed the shopper", err)
		}
	case held:
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatalf("a replayed add of %s gave %v or changed the shopper", id, err)
		}
	case len(before.SavedAddresses) >= MaxSavedAddresses:
		if !errors.Is(err, ErrTooManyAddresses) || !reflect.DeepEqual(before, after) {
			t.Fatalf("the %dth address gave %v or changed the shopper", len(before.SavedAddresses)+1, err)
		}
	default:
		if err != nil || after.Version != before.Version+1 || len(after.SavedAddresses) != len(before.SavedAddresses)+1 {
			t.Fatalf("a new address gave %v, version %d -> %d", err, before.Version, after.Version)
		}
		h.known[id] = a
	}
}

func (h *propAddrHarness) check(t *rapid.T) {
	snap := h.s.Snapshot()
	if len(snap.SavedAddresses) > MaxSavedAddresses || len(snap.SavedAddresses) != len(h.known) {
		t.Fatalf("holds %d addresses, expected %d (cap %d)", len(snap.SavedAddresses), len(h.known), MaxSavedAddresses)
	}
	for id, want := range h.known {
		if got, ok := h.s.Address(id); !ok || got != want {
			t.Fatalf("address %s = %+v, %v; want the first one saved %+v", id, got, ok, want)
		}
	}
	back, err := Restore(snap)
	if err != nil || !reflect.DeepEqual(back.Snapshot(), snap) {
		t.Fatalf("Restore(Snapshot()) = %v", err)
	}
}

// TestShopperSavedAddressesProp is the model test of the Shopper aggregate.
func TestShopperSavedAddressesProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		s, err := Register(NewShopper{ID: "shopper-1", Email: "ana@example.com"}, t0)
		if err != nil {
			rt.Fatal(err)
		}
		h := &propAddrHarness{s: s, known: map[AddressID]shipto.ShipTo{}}
		rt.Repeat(map[string]func(*rapid.T){"add": h.add, "": h.check})
	})
}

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
