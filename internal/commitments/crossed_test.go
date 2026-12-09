package commitments_test

import (
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/commitments"
	"github.com/jbuffin/admiral/internal/ledger"
)

const farStation = "22222222222222222222222222222222"

// crossedTrigger names saltpaw on farStation, as the chat stores a promise on a ship the fleet launched there.
func crossedTrigger() ledger.Commitment {
	c := shipTrigger(ledger.TriggerShipAnchored)
	c.Trigger.Station = farStation
	return c
}

func far(status string, first, launched time.Time) commitments.CrossedShip {
	return commitments.CrossedShip{Session: "saltpaw", Station: farStation, FirstLaunched: stamp(first), Launched: stamp(launched), Status: status}
}

func TestAnAnchoredTriggerOnACrossedShipFiresWhenTheRelayedListShowsItAnchored(t *testing.T) {
	g := newRig(t)
	status := "underway"
	g.r.Crossed = func(string) []commitments.CrossedShip {
		return []commitments.CrossedShip{far(status, t0.Add(-time.Hour), t0.Add(-time.Hour))}
	}
	c := g.add(crossedTrigger())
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

func TestACrossedShipWokenOrHandedOffStillFiresItsAnchoredTrigger(t *testing.T) {
	g := newRig(t)
	first := t0.Add(-time.Hour)
	listed := far("underway", first, first)
	g.r.Crossed = func(string) []commitments.CrossedShip { return []commitments.CrossedShip{listed} }
	c := g.add(crossedTrigger())
	g.tick()
	g.wantWaiting(c.ID)
	listed = far("underway", first, t0.Add(10*time.Minute)) // a wake resets launched, not first_launched
	g.tick()
	g.wantWaiting(c.ID)
	listed = far("anchored", first, t0.Add(10*time.Minute))
	g.tick()
	g.wantCard(c.ID, commitments.OutcomeReminded)
}

func TestALaterShipOfTheSameNameDoesNotAnchorAnEarlierShipsTrigger(t *testing.T) {
	g := newRig(t)
	g.r.Crossed = func(string) []commitments.CrossedShip {
		return []commitments.CrossedShip{far("anchored", t0.Add(-time.Minute), t0.Add(-time.Minute))}
	}
	c := g.add(crossedTrigger())
	g.tick()
	g.wantWaiting(c.ID)
}

func TestAnotherStationsEntryDoesNotJudgeACrossedTrigger(t *testing.T) {
	g := newRig(t)
	other := far("anchored", t0.Add(-time.Hour), t0.Add(-time.Hour))
	other.Station = "33333333333333333333333333333333"
	g.r.Crossed = func(string) []commitments.CrossedShip { return []commitments.CrossedShip{other} }
	c := g.add(crossedTrigger())
	g.tick()
	g.wantWaiting(c.ID)
}

func TestARelayedEntryNeverJudgesATriggerOnALocalShip(t *testing.T) {
	for _, status := range []string{"anchored", "underway"} {
		t.Run(status, func(t *testing.T) {
			g := newRig(t)
			g.launched("saltpaw", t0.Add(-time.Hour))
			g.r.Crossed = func(string) []commitments.CrossedShip {
				return []commitments.CrossedShip{far(status, t0.Add(-time.Hour), t0.Add(-time.Hour))}
			}
			c := g.add(shipTrigger(ledger.TriggerShipAnchored))
			g.tick()
			g.wantWaiting(c.ID) // the local log says nothing yet, whatever the peer lists
			g.endedError("saltpaw", t0.Add(time.Minute))
			g.clk.set(t0.Add(time.Hour))
			g.tick()
			g.wantCard(c.ID, commitments.OutcomeReminded)
		})
	}
}
