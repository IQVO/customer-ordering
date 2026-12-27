package notice

import (
	"testing"
	"time"
)

// A document stored before DISRUPTION_DELAY existed stays valid and answers
// NOBODY for it (ADR 0024).
func TestAStoredDocumentWithoutTheDisruptionRowRestores(t *testing.T) {
	seven := DefaultRows()
	if len(seven) != 7 {
		t.Fatalf("default rows = %d", len(seven))
	}
	p, err := Restore(Snapshot{Version: 3, Rows: seven, PublishedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if n := p.Notifier(FamilyDisruptionDelay); n != NotifierNobody {
		t.Fatalf("omitted family = %s", n)
	}
	if got := p.Snapshot().Rows; len(got) != 7 {
		t.Fatalf("snapshot rows = %d", len(got))
	}
}

func TestTheDisruptionRowRoundTripsWhenPublished(t *testing.T) {
	rows := append(DefaultRows(), Row{Family: FamilyDisruptionDelay, Notifier: NotifierMarketplace})
	p, err := Publish(0, rows, at)
	if err != nil {
		t.Fatal(err)
	}
	if n := p.Notifier(FamilyDisruptionDelay); n != NotifierMarketplace || len(p.Snapshot().Rows) != 8 {
		t.Fatalf("notifier %s, rows %d", n, len(p.Snapshot().Rows))
	}
}

// Eight rows are not enough on their own: the seven older families stay required.
func TestTheDisruptionRowDoesNotStandInForARequiredFamily(t *testing.T) {
	rows := DefaultRows()[1:]
	rows = append(rows, Row{Family: FamilyDisruptionDelay, Notifier: NotifierNobody})
	if _, err := Publish(0, rows, at); err == nil {
		t.Fatal("a document without DELAY_EXPECTED was accepted")
	}
}

func TestADisruptionRaisedAgainIsANewFact(t *testing.T) {
	a := NoticeKey("o", 1, FamilyDisruptionDelay, DisruptionFact("DISRUPTION", at))
	if b := NoticeKey("o", 1, FamilyDisruptionDelay, DisruptionFact("DISRUPTION", at.Add(time.Hour))); a == b {
		t.Fatal("two detections share a key")
	}
}
