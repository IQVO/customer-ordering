package notice

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"
)

var propNotifiers = []Notifier{NotifierMarketplace, NotifierSeller, NotifierNobody}

func propRows(t *rapid.T) []Row {
	rows := make([]Row, len(Families))
	for i, f := range Families {
		rows[i] = Row{Family: f, Notifier: rapid.SampledFrom(propNotifiers).Draw(t, "notifier")}
	}
	if rapid.Bool().Draw(t, "withoutOptional") {
		rows = slices.DeleteFunc(rows, func(r Row) bool { return IsOptionalFamily(r.Family) })
	}
	return rapid.Permutation(rows).Draw(t, "order")
}

// requiredIndexes lists the rows a document cannot omit.
func requiredIndexes(rows []Row) []int {
	out := []int{}
	for i, r := range rows {
		if !IsOptionalFamily(r.Family) {
			out = append(out, i)
		}
	}
	return out
}

// TestPublishRestoreProp: a published policy is the next version, answers each family with the
// notifier of its row whatever the order of the rows, and restores from its snapshot (rows in
// catalogue order). A document missing a family, or repeating one, is refused.
func TestPublishRestoreProp(t *testing.T) {
	now := time.Date(2026, 10, 23, 10, 0, 0, 0, time.UTC)
	rapid.Check(t, func(rt *rapid.T) {
		current := rapid.IntRange(0, MaxVersion-1).Draw(rt, "current")
		rows := propRows(rt)
		p, err := Publish(current, rows, now)
		if err != nil {
			rt.Fatalf("Publish(valid) = %v", err)
		}
		if p.Version() != current+1 {
			rt.Fatalf("version %d, want %d", p.Version(), current+1)
		}
		for _, r := range rows {
			if p.Notifier(r.Family) != r.Notifier {
				rt.Fatalf("%s answers %s, row says %s", r.Family, p.Notifier(r.Family), r.Notifier)
			}
		}
		back, err := Restore(p.Snapshot())
		if err != nil || !reflect.DeepEqual(back.Snapshot(), p.Snapshot()) {
			rt.Fatalf("Restore(Snapshot()) = %v", err)
		}
		drop := rapid.SampledFrom(requiredIndexes(rows)).Draw(rt, "drop")
		if _, err := Publish(current, append(append([]Row{}, rows[:drop]...), rows[drop+1:]...), now); err == nil {
			rt.Fatalf("a document without %s was accepted", rows[drop].Family)
		}
		dup := append(append([]Row{}, rows[:drop]...), rows[drop+1:]...)
		if _, err := Publish(current, append(dup, dup[0]), now); err == nil {
			rt.Fatalf("a document repeating %s was accepted", dup[0].Family)
		}
	})
}

func propFact(t *rapid.T) (Family, Fact) {
	f := rapid.SampledFrom(Families).Draw(t, "family")
	at := func(label string) time.Time {
		return time.Date(2026, 10, 23, 10, 0, 0, 0, time.UTC).Add(time.Duration(rapid.IntRange(0, 5).Draw(t, label)) * time.Hour)
	}
	switch f {
	case FamilyDelayExpected:
		return f, DelayFact(at("latest"))
	case FamilyEtaWindowAssigned:
		return f, EtaFact(at("start"), at("end"))
	case FamilyDeliveryPointAdvisory:
		return f, PointFlagFact(rapid.SampledFrom([]string{"CLOSED", "FULL"}).Draw(t, "reason"))
	}
	if f == FamilyDisruptionDelay {
		return f, DisruptionFact("DISRUPTION", at("detected"))
	}
	return f, StatusFact(rapid.SampledFrom([]string{"SHIPPED", "DELIVERED", "LOST"}).Draw(t, "status"))
}

// TestNoticeKeyProp: the key is a pure function of (order, group, family, fact) and tells two
// different occurrences apart: a re-assigned window is a new fact, a replay is the same key.
func TestNoticeKeyProp(t *testing.T) {
	type occ struct {
		order  string
		group  int
		family Family
		fact   Fact
	}
	rapid.Check(t, func(rt *rapid.T) {
		draw := func(label string) occ {
			f, fact := propFact(rt)
			return occ{rapid.SampledFrom([]string{"order-1", "order-2"}).Draw(rt, label+"order"), rapid.IntRange(1, 3).Draw(rt, label+"group"), f, fact}
		}
		a, b := draw("a"), draw("b")
		ka := NoticeKey(a.order, a.group, a.family, a.fact)
		if ka != NoticeKey(a.order, a.group, a.family, a.fact) || len(ka) != 64 {
			rt.Fatalf("NoticeKey is not a stable 64 hex digest: %q", ka)
		}
		same := a.order == b.order && a.group == b.group && a.family == b.family && a.fact.Digest() == b.fact.Digest()
		if kb := NoticeKey(b.order, b.group, b.family, b.fact); (ka == kb) != same {
			rt.Fatalf("keys equal=%v but occurrences equal=%v: %+v vs %+v", ka == kb, same, a, b)
		}
	})
}
