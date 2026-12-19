package shopper

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/customer-ordering/internal/domain/shared"
	"github.com/claudioed/customer-ordering/internal/domain/shipto"
)

// This file is the model-based test of the Shopper aggregate (fleet standard, section 2). It
// replaces the wave-1 TestShopperSavedAddressesProp, which had no illegal ids, no coverage
// assertion and rarely reached the MaxSavedAddresses cap. The model is the ordered list of
// saved ids, a map id -> address, the normalised e-mail and the version, written from the
// documentation of Register and AddSavedAddress (A16, A24). The harness is an explicit 5-80
// step loop: reaching the cap of 20 addresses needs ~20 accepted adds in one run, which a
// uniform t.Repeat over invalid and replayed adds reaches in too few of rapid's 100 runs; the
// weighted "advance" action adds the next fresh, valid address through the same checked command.

// shModel is the model of one shopper.
type shModel struct {
	id      ID
	email   string
	ids     []AddressID
	addrs   map[AddressID]shipto.ShipTo
	version int64
}

// shAddress is a drawn address and whether the documented rules accept it.
type shAddress struct {
	a     shipto.ShipTo
	valid bool
}

// shHarness drives one shopper and its model.
type shHarness struct {
	t   *rapid.T
	s   *Shopper
	m   *shModel
	cov *modelCoverage
}

var shIDPool = []AddressID{"", "bad id!", "-lead", AddressID(strings.Repeat("a", 65)), AddressID(strings.Repeat("a", 64))}

// shIDPattern: 1 to 64 of A-Z a-z 0-9 . _ : -, starting with a letter or a digit.
var shIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

func shValidID(id AddressID) bool { return shIDPattern.MatchString(string(id)) }

// drawAddress draws a valid address, or one with exactly one broken field, or one at a length
// boundary (exactly the maximum is accepted).
func (h *shHarness) drawAddress() shAddress {
	a := addr()
	a.Line1 = rapid.SampledFrom([]string{"1 Sample Street", "2 Other Road", "3 Third Avenue"}).Draw(h.t, "line1")
	switch rapid.IntRange(0, 15).Draw(h.t, "addressKind") {
	case 0:
		a.Name = ""
		return shAddress{a, false}
	case 1:
		a.CountryCode = "usa"
		return shAddress{a, false}
	case 2:
		a.PostalCode = "7-8"
		return shAddress{a, false}
	case 3:
		a.Line2 = " padded"
		return shAddress{a, false}
	case 4:
		a.Phone = "555\x01"
		return shAddress{a, false}
	case 5:
		a.Line1 = strings.Repeat("l", 101)
		return shAddress{a, false}
	case 6:
		a.Line1, a.Phone = strings.Repeat("l", 100), strings.Repeat("5", 40)
	case 7:
		a.Line2, a.PostalCode = "Apt 2", "787"
	}
	return shAddress{a, true}
}

// freshID is the smallest addr-N the shopper does not hold.
func (h *shHarness) freshID() AddressID {
	for n := 0; ; n++ {
		id := AddressID(fmt.Sprintf("addr-%d", n))
		if _, held := h.m.addrs[id]; !held {
			return id
		}
	}
}

func newShHarness(t *rapid.T, cov *modelCoverage) *shHarness {
	email := rapid.SampledFrom([]string{"ana@example.com", "  Ana@Example.COM ", "B.Two@Mail.Example.org"}).Draw(t, "email")
	m := &shModel{id: "shopper-1", email: strings.ToLower(strings.TrimSpace(email)), addrs: map[AddressID]shipto.ShipTo{}, version: 1}
	var initial []SavedAddress
	for i := range rapid.IntRange(0, 3).Draw(t, "initial") {
		id := AddressID(fmt.Sprintf("init-%d", i))
		initial = append(initial, SavedAddress{ID: id, ShipTo: addr()})
		m.ids, m.addrs[id] = append(m.ids, id), addr()
	}
	s, err := Register(NewShopper{ID: m.id, Email: email, SavedAddresses: initial}, t0.In(time.FixedZone("BRT", -3*3600)))
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if len(initial) > 0 {
		initial[0].ID = "mutated" // the caller's slice is not shared (the model comparison sees it)
	}
	return &shHarness{t: t, s: s, m: m, cov: cov}
}

// add fires AddSavedAddress and compares the outcome with the model.
func (h *shHarness) add(id AddressID, a shAddress) {
	_, held := h.m.addrs[id]
	label, want := "ok", error(nil)
	switch {
	case !shValidID(id):
		label, want = "badID", shared.ErrValidation
	case !a.valid:
		label, want = "badAddress", shared.ErrValidation
	case held:
		label = "noop" // a replayed add keeps the first address
	case len(h.m.ids) >= MaxSavedAddresses:
		label, want = "full", ErrTooManyAddresses
	}
	err := h.s.AddSavedAddress(id, a.a)
	h.cov.hit("add:" + label)
	switch {
	case want != nil && !errors.Is(err, want):
		h.t.Fatalf("AddSavedAddress(%q) = %v, the model expects %v (%s)", id, err, want, label)
	case want == nil && err != nil:
		h.t.Fatalf("AddSavedAddress(%q) = %v, the model expects success (%s)", id, err, label)
	case label == "ok":
		h.m.ids, h.m.addrs[id] = append(h.m.ids, id), a.a
		h.m.version++
	}
}

func (h *shHarness) drawAdd() {
	id := AddressID(fmt.Sprintf("addr-%d", rapid.IntRange(0, 24).Draw(h.t, "n")))
	if rapid.IntRange(0, 5).Draw(h.t, "badIDKind") == 0 {
		id = rapid.SampledFrom(shIDPool).Draw(h.t, "id")
	}
	h.add(id, h.drawAddress())
}

// advance adds the next fresh id with a valid address.
func (h *shHarness) advance() {
	a := addr()
	a.City = rapid.SampledFrom([]string{"Austin", "Dallas"}).Draw(h.t, "city")
	h.add(h.freshID(), shAddress{a, true})
}

// replay re-adds a held id with another (valid) address: a no-op that keeps the first one.
func (h *shHarness) replay() {
	if len(h.m.ids) == 0 {
		h.advance()
		return
	}
	a := addr()
	a.Line1 = "99 Replay Lane"
	h.add(rapid.SampledFrom(h.m.ids).Draw(h.t, "held"), shAddress{a, true})
}

// lookup reads Address of a held, an unknown or an invalid id.
func (h *shHarness) lookup() {
	ids := append(append([]AddressID{"addr-99"}, shIDPool...), h.m.ids...)
	id := rapid.SampledFrom(ids).Draw(h.t, "lookup")
	want, wantOK := h.m.addrs[id]
	if got, ok := h.s.Address(id); got != want || ok != wantOK {
		h.t.Fatalf("Address(%q) = %+v, %v; the model expects %+v, %v", id, got, ok, want, wantOK)
	}
}

func (h *shHarness) check() {
	want := make([]SavedAddress, len(h.m.ids))
	for i, id := range h.m.ids {
		want[i] = SavedAddress{ID: id, ShipTo: h.m.addrs[id]}
	}
	if got := h.s.SavedAddresses(); !reflect.DeepEqual(got, want) {
		h.t.Fatalf("saved addresses %+v, the model expects %+v", got, want)
	}
	got := [5]any{h.s.ID(), h.s.Email(), h.s.Status(), h.s.RegisteredAt(), h.s.Version()}
	if w := [5]any{h.m.id, h.m.email, StatusActive, t0, h.m.version}; got != w {
		h.t.Fatalf("shopper %v, the model expects %v", got, w)
	}
	h.checkRestore()
	switch n := len(h.m.ids); {
	case n == MaxSavedAddresses:
		h.cov.reach("full")
	case n > 0:
		h.cov.reach("some")
	}
}

// checkRestore: the snapshot restores to the same shopper; one address over the cap, or a
// duplicated id, is a corrupt snapshot.
func (h *shHarness) checkRestore() {
	snap := h.s.Snapshot()
	back, err := Restore(snap)
	if err != nil || !reflect.DeepEqual(back.Snapshot(), snap) {
		h.t.Fatalf("Restore(Snapshot()) = %v", err)
	}
	if len(snap.SavedAddresses) == 0 {
		return
	}
	bad := snap
	bad.SavedAddresses = append(slices.Clone(snap.SavedAddresses), snap.SavedAddresses[0])
	if _, err := Restore(bad); !errors.Is(err, shared.ErrInvalidSnapshot) {
		h.t.Fatalf("Restore of a duplicated address id = %v, want ErrInvalidSnapshot", err)
	}
	if len(snap.SavedAddresses) == MaxSavedAddresses {
		bad.SavedAddresses[len(bad.SavedAddresses)-1].ID = "addr-over"
		if _, err := Restore(bad); !errors.Is(err, shared.ErrInvalidSnapshot) {
			h.t.Fatalf("Restore of %d addresses = %v, want ErrInvalidSnapshot", len(bad.SavedAddresses), err)
		}
	}
}

func runShopperModel(t *rapid.T, cov *modelCoverage) {
	h := newShHarness(t, cov)
	actions := map[string]func(){"advance": h.advance, "add": h.drawAdd, "replay": h.replay, "lookup": h.lookup}
	menu := []string{"add", "add", "advance", "advance", "advance", "lookup", "replay"}
	cov.declare("advance", "add", "replay", "lookup")
	h.check()
	for range rapid.IntRange(5, 80).Draw(t, "steps") {
		name := rapid.SampledFrom(menu).Draw(t, "action")
		actions[name]()
		cov.ran(name)
		h.check()
	}
}

// TestShopperModelProp is the model-based test of the Shopper aggregate.
func TestShopperModelProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) { runShopperModel(rt, nil) })
}

// TestShopperModelPropCoverage: the generators reach the cap and every outcome of AddSavedAddress.
func TestShopperModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	rapid.Check(t, func(rt *rapid.T) { runShopperModel(rt, cov) })
	cov.require(t, []string{"some", "full"}, "add:ok", "add:noop", "add:full", "add:badID", "add:badAddress")
}
