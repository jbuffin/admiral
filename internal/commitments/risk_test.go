package commitments_test

import (
	"net/http"
	"testing"

	"github.com/jbuffin/admiral/internal/commitments"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/ledger"
)

func TestAYesRefusedOnRiskAcceptanceIsNeitherFailedNorGivenUpAndLaunchesOnceItIsAccepted(t *testing.T) {
	g := newRig(t)
	c := g.work("claude")
	g.camp.set(readOf(withYou(21)))
	g.tick()
	q := g.asked(t, 1)[0]
	accepted := false
	g.ships.launch = func(n int, req launcher.Request) (commitments.ShipRef, *launcher.Error) {
		if !accepted {
			return commitments.ShipRef{}, &launcher.Error{Status: http.StatusConflict, Msg: "Nobody has accepted Copilot's risks on this Mac in this fleet",
				Cause: launcher.CauseRiskUnaccepted, Fleet: fleet, Harness: "copilot", Platform: "darwin"}
		}
		return commitments.ShipRef{Session: "ship-late"}, nil
	}
	g.props.reply(q.ID, commitments.ProposalYes)
	g.tick()
	if ch := g.children(c.ID)[issue(21)]; ch.State == ledger.ChildFailed {
		t.Errorf("child = %+v after the refusal, want it held, not failed", ch)
	}
	if cards := g.cardsOf(c.ID, commitments.OutcomeCantRun); len(cards) != 0 {
		t.Errorf("can't-run cards %+v, want none for a risk refusal", cards)
	}
	accepted = true
	g.tick()
	g.tick()
	if ch := g.children(c.ID)[issue(21)]; ch.State != ledger.ChildLaunched || ch.Ship != "ship-late" {
		t.Errorf("child = %+v once accepted, want launched on ship-late", ch)
	}
}
