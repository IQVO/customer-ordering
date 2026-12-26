package notice

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/customer-ordering/internal/domain/shared"
)

// This file is the model-based test of the NotificationPolicy document (fleet standard,
// section 2). The aggregate's only command is the factory Publish(current, rows, now) and its
// lifecycle is the publication CHAIN the use case runs: Publish against the CURRENT version,
// store the result, repeat. The model is the current version, a family -> notifier map and the
// publish instant; every publish is either the next link of the chain or exactly one broken
// rule (a family missing, repeated or unknown, an unknown notifier, the zero instant, a
// current version outside 0..MaxVersion-1), and a refused publish leaves the chain where it
// was. The invariant reads every family back (an unknown family answers NOBODY) and checks
// Restore(Snapshot()) for every published version. An explicit 5-60 step loop keeps the step
// count, and with it the chain length, under the harness's control.

// ntModel is the model of the current policy.
type ntModel struct {
	version int
	rows    map[Family]Notifier
	at      time.Time
}

type ntHarness struct {
	t       *rapid.T
	current *Policy
	m       ntModel
	cov     *modelCoverage
}

var ntEpoch = time.Date(2026, 10, 23, 10, 0, 0, 0, time.UTC)

func newNtHarness(t *rapid.T, cov *modelCoverage) *ntHarness {
	rows := map[Family]Notifier{}
	for _, r := range DefaultRows() {
		rows[r.Family] = r.Notifier
	}
	return &ntHarness{t: t, current: Default(), m: ntModel{rows: rows}, cov: cov}
}

// drawRows draws a complete document in random row order, then in half the draws breaks
// exactly one rule; it returns the fault's name ("" for a valid document).
func (h *ntHarness) drawRows() ([]Row, map[Family]Notifier, string) {
	want := map[Family]Notifier{}
	rows := make([]Row, len(Families))
	for i, f := range Families {
		n := rapid.SampledFrom([]Notifier{NotifierMarketplace, NotifierSeller, NotifierNobody}).Draw(h.t, "notifier")
		rows[i], want[f] = Row{Family: f, Notifier: n}, n
	}
	if rapid.Bool().Draw(h.t, "withoutOptional") {
		rows = slices.DeleteFunc(rows, func(r Row) bool { return IsOptionalFamily(r.Family) })
		delete(want, FamilyDisruptionDelay)
	}
	rows = rapid.Permutation(rows).Draw(h.t, "order")
	i := rapid.IntRange(0, len(rows)-1).Draw(h.t, "row")
	switch rapid.IntRange(0, 9).Draw(h.t, "rowsFault") {
	case 0:
		dropped := rapid.SampledFrom(Families[:len(Families)-1]).Draw(h.t, "dropped")
		i = slices.IndexFunc(rows, func(r Row) bool { return r.Family == dropped })
		return slices.Delete(rows, i, i+1), nil, "missing"
	case 1:
		rows[i].Family = rows[(i+1)%len(rows)].Family
		return rows, nil, "repeated"
	case 2:
		rows[i].Family = "GROUP_TELEPORTED"
		return rows, nil, "unknownFamily"
	case 3:
		rows[i].Notifier = rapid.SampledFrom([]Notifier{"", "CARRIER", "nobody"}).Draw(h.t, "badNotifier")
		return rows, nil, "unknownNotifier"
	case 4:
		return append(rows, rows[i]), nil, "extra"
	}
	return rows, want, ""
}

// publish runs the next link of the chain, sometimes against a current version outside the
// accepted range, the ceiling, or with the zero instant.
func (h *ntHarness) publish() {
	rows, want, rowsFault := h.drawRows()
	current, now := h.m.version, ntEpoch.Add(time.Duration(rapid.IntRange(1, 10_000).Draw(h.t, "minute"))*time.Minute)
	switch rapid.IntRange(0, 11).Draw(h.t, "chainFault") {
	case 0:
		current = -1
	case 1:
		current = MaxVersion
	case 2:
		current = MaxVersion - 1 // the last version that fits
	case 3:
		now = time.Time{}
	case 4:
		now = now.In(time.FixedZone("BRT", -3*3600)).Add(time.Duration(rapid.IntRange(1, 999).Draw(h.t, "ns")))
	}
	label, wantErr := ntPredict(current, rowsFault, now)
	p, err := Publish(current, rows, now)
	h.cov.hit("publish:" + label)
	if wantErr != nil {
		if !errors.Is(err, wantErr) || p != nil {
			h.t.Fatalf("Publish(%s) = %v, %v; the model expects %v and no policy", label, p, err, wantErr)
		}
		return
	}
	if err != nil {
		h.t.Fatalf("Publish = %v, the model expects version %d", err, current+1)
	}
	u := now.UTC()
	h.current, h.m = p, ntModel{version: current + 1, rows: want, at: u.Add(-time.Duration(u.Nanosecond() % 1000))}
}

// ntPredict is the documented rule order of Publish: the current version (0..MaxVersion-1),
// then the document, then the publish instant.
func ntPredict(current int, rowsFault string, now time.Time) (string, error) {
	switch {
	case current < 0:
		return "versionLow", ErrVersionNotNext
	case current >= MaxVersion:
		return "versionHigh", ErrVersionNotNext
	case rowsFault != "":
		return rowsFault, shared.ErrValidation
	case now.IsZero():
		return "zeroTime", shared.ErrValidation
	case current == MaxVersion-1:
		return "ceiling", nil
	}
	return "ok", nil
}

func (h *ntHarness) check() {
	p := h.current
	if p.Version() != h.m.version || !p.PublishedAt().Equal(h.m.at) || p.PublishedAt() != h.m.at {
		h.t.Fatalf("policy v%d at %s, the model expects v%d at %s", p.Version(), p.PublishedAt(), h.m.version, h.m.at)
	}
	want := make([]Row, 0, len(Families))
	for _, f := range Families {
		n, stored := h.m.rows[f]
		if stored {
			want = append(want, Row{Family: f, Notifier: n})
		} else {
			n = NotifierNobody
		}
		if got := p.Notifier(f); got != n {
			h.t.Fatalf("Notifier(%s) = %s, the model expects %s", f, got, n)
		}
	}
	if got := p.Notifier("GROUP_TELEPORTED"); got != NotifierNobody {
		h.t.Fatalf("an unknown family answers %s, want NOBODY", got)
	}
	snap := p.Snapshot()
	if !reflect.DeepEqual(snap, Snapshot{Version: h.m.version, Rows: want, PublishedAt: h.m.at}) {
		h.t.Fatalf("snapshot %+v, the model expects v%d rows %v", snap, h.m.version, want)
	}
	back, err := Restore(snap)
	switch {
	case h.m.version == 0 && !errors.Is(err, shared.ErrInvalidSnapshot):
		h.t.Fatalf("Restore of the default (version 0) = %v, want ErrInvalidSnapshot", err)
	case h.m.version > 0 && (err != nil || !reflect.DeepEqual(back.Snapshot(), snap)):
		h.t.Fatalf("Restore(Snapshot()) = %v", err)
	}
	h.cov.reach(ntState(h.m.version))
}

func ntState(v int) string {
	switch v {
	case 0:
		return "default"
	case MaxVersion:
		return "ceiling"
	case 1:
		return "first"
	}
	return "later"
}

func runNoticeModel(t *rapid.T, cov *modelCoverage) {
	h := newNtHarness(t, cov)
	cov.declare("publish")
	h.check()
	for range rapid.IntRange(5, 60).Draw(t, "steps") {
		h.publish()
		cov.ran("publish")
		h.check()
	}
}

// TestNotificationPolicyModelProp is the model-based test of the publication chain.
func TestNotificationPolicyModelProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) { runNoticeModel(rt, nil) })
}

// TestNotificationPolicyModelPropCoverage: every refusal rule and every chain state is reached.
func TestNotificationPolicyModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	rapid.Check(t, func(rt *rapid.T) { runNoticeModel(rt, cov) })
	cov.require(t, []string{"default", "first", "later", "ceiling"},
		"publish:ok", "publish:ceiling", "publish:missing", "publish:repeated", "publish:unknownFamily", "publish:unknownNotifier",
		"publish:extra", "publish:zeroTime", "publish:versionLow", "publish:versionHigh")
}
