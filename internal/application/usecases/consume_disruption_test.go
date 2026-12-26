package usecases_test

import (
	"testing"

	"github.com/claudioed/customer-ordering/internal/domain/notice"
)

func TestADisruptionRiskDecidesOneNoticePerRaise(t *testing.T) {
	f := newFx(t)
	id := f.place()
	count := func() int { return len(familyNotices(t, f, notice.FamilyDisruptionDelay)) }

	atRisk(t, f, id, "PREDICTED_LATE", at(10))
	if count() != 0 {
		t.Fatalf("another reason decided %d notices", count())
	}
	atRisk(t, f, id, "DISRUPTION", at(20))
	atRisk(t, f, id, "DISRUPTION", at(25)) // still the same disruption risk
	if count() != 1 {
		t.Fatalf("notices = %d, want 1", count())
	}
	got := familyNotices(t, f, notice.FamilyDisruptionDelay)[0]
	if got.Notifier != notice.NotifierNobody || got.GroupNo != 1 || got.Fact != notice.DisruptionFact("DISRUPTION", at(20)) {
		t.Fatalf("notice = %+v", got)
	}

	cleared(t, f, id, at(30))
	atRisk(t, f, id, "DISRUPTION", at(15)) // stale: detected before the clear
	if count() != 1 {
		t.Fatalf("a stale risk decided a notice: %d", count())
	}
	atRisk(t, f, id, "DISRUPTION", at(40))
	all := familyNotices(t, f, notice.FamilyDisruptionDelay)
	if len(all) != 2 || all[0].NoticeKey == all[1].NoticeKey {
		t.Fatalf("a risk raised again after a clear is a new notice: %+v", all)
	}
}
