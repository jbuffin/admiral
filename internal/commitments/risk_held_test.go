package commitments_test

import (
	"net/http"
	"testing"

	"github.com/jbuffin/admiral/internal/commitments"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/ledger"
)

func riskRefusal() (commitments.ShipRef, *launcher.Error) {
	return commitments.ShipRef{}, &launcher.Error{Status: http.StatusConflict, Msg: "nobody has accepted the risks", Cause: launcher.CauseRiskUnaccepted, Fleet: fleet, Harness: "claude", Platform: "darwin"}
}

func wantedReq(id string) launcher.Request {
	return launcher.Request{Fleet: fleet, Harness: "claude", CommitmentKey: "commitment:" + id}
}

func TestACommitmentTheRiskGateRefusesStaysOpenAndIsStillWantedUntilTheEngineerCancelsIt(t *testing.T) {
	g := newRig(t)
	g.ships.launch = func(int, launcher.Request) (commitments.ShipRef, *launcher.Error) { return riskRefusal() }
	c := g.add(launchAt(t0))
	g.tick()
	if _, open := g.find(c.ID); !open {
		t.Fatal("the commitment closed on the risk refusal, want it open for the replay")
	}
	if !g.r.Wanted(wantedReq(c.ID)) {
		t.Error("Wanted = false after the refusal, want the held launch wanted")
	}
	calls := len(g.ships.requests())
	g.ships.launch = nil
	g.tick()
	if n := len(g.ships.requests()); n != calls {
		t.Fatalf("%d launches after a later poll, want none: only the held replay starts it", n-calls)
	}
	g.ships.hold("commitment:"+c.ID, commitments.ShipRef{Session: "ship-replayed"})
	g.tick()
	if _, open := g.find(c.ID); open {
		t.Fatal("the commitment is still open once a ship holds it, want it closed")
	}
	c = g.add(launchAt(t0))
	g.ships.launch = func(int, launcher.Request) (commitments.ShipRef, *launcher.Error) { return riskRefusal() }
	g.tick()
	if err := g.led.CancelCommitment(fleet, c.ID); err != nil {
		t.Fatal(err)
	}
	if g.r.Wanted(wantedReq(c.ID)) {
		t.Error("Wanted = true after the engineer canceled it")
	}
}

func TestAWithoutYouChildTheRiskGateRefusesStaysLaunchableAndIsWantedUntilItLaunches(t *testing.T) {
	g := newRig(t)
	c := g.work("claude")
	refuse := true
	g.ships.launch = func(int, launcher.Request) (commitments.ShipRef, *launcher.Error) {
		if refuse {
			return riskRefusal()
		}
		return commitments.ShipRef{Session: "ship-late"}, nil
	}
	g.camp.set(readOf(ready(21)))
	g.tick()
	ch := g.children(c.ID)[issue(21)]
	if ch.State == ledger.ChildFailed {
		t.Fatalf("child = %+v, want it left launchable after a risk refusal", ch)
	}
	req := wantedReq(c.ID)
	req.CommitmentKey += ":" + issue(21)
	if !g.r.Wanted(req) {
		t.Error("Wanted = false for the refused child, want it wanted")
	}
	refuse = false
	g.tick()
	if g.r.Wanted(req) {
		t.Errorf("Wanted = true once the child launched on its own, want a replay to start nothing: %+v", g.children(c.ID)[issue(21)])
	}
}
