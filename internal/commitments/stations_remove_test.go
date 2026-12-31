// A commitment waiting on a ship of a removed station can never fire.
package commitments_test

import (
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/commitments"
	"github.com/jbuffin/admiral/internal/ledger"
)

func TestACommitmentOnAShipOfARemovedStationIsDropped(t *testing.T) {
	g, far := crossedRig(t)
	paired := true
	g.r.IsPaired = func(station string) bool { return paired }
	far.launched("saltpaw", t0.Add(-time.Hour))
	far.setOffline(true)
	c := g.add(crossedTrigger(ledger.TriggerShipSailed))
	g.poll()
	g.wantWaiting(c.ID)

	paired = false
	g.poll()

	g.wantCard(c.ID, commitments.OutcomeDropped)
}
