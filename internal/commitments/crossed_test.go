package commitments_test

import (
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/commitments"
	"github.com/jbuffin/admiral/internal/ledger"
)

func TestAnAnchoredTriggerOnACrossedShipFiresWhenTheRelayedListShowsItAnchored(t *testing.T) {
	g := newRig(t)
	status := "underway"
	g.r.Crossed = func(string) []commitments.CrossedShip {
		return []commitments.CrossedShip{
			{Session: "saltpaw", Launched: stamp(t0.Add(-2 * time.Hour)), Status: "anchored"}, // an earlier ship of the name
			{Session: "saltpaw", Launched: stamp(t0.Add(-time.Hour)), Status: status},
		}
	}
	c := g.add(shipTrigger(ledger.TriggerShipAnchored))
	g.tick()
	g.wantWaiting(c.ID)
	status = "anchored"
	g.tick()
	g.wantCard(c.ID, commitments.OutcomeReminded)
	g.tick()
	if n := len(g.cardsOf(c.ID, commitments.OutcomeReminded)); n != 1 {
		t.Errorf("%d reminded cards, want the commitment to fire once", n)
	}
}
