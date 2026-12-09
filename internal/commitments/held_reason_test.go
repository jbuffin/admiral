// A held commitment launch records a reason that names the cap or condition holding it.
package commitments_test

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/commitments"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/ledger"
)

const stationCapMsg = "autopilot is at its cap of 10 ship(s) (Autopilot ships at once, max_ships)"

func stationCapRefusal() *launcher.Error {
	return &launcher.Error{Status: http.StatusConflict, Msg: stationCapMsg, Wait: "Waiting for room under the cap", Cause: launcher.CauseCap}
}

func wantReasonNaming(t *testing.T, what, reason string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(reason, p) {
			t.Errorf("%s reason = %q, want it to name %q", what, reason, p)
		}
	}
}

func TestEveryChildAStationCapRefusesIsHeldWithTheCapsNameAndCount(t *testing.T) {
	g, c := capped(t, 1)
	g.ships.launch = func(int, launcher.Request) (commitments.ShipRef, *launcher.Error) {
		return commitments.ShipRef{}, stationCapRefusal()
	}
	g.tick()
	g.tick()
	g.tick()
	if got, want := g.waitingChildren(c.ID), []string{issue(21), issue(22), issue(23), issue(24)}; !slices.Equal(got, want) {
		t.Fatalf("waiting %v, want %v", got, want)
	}
	for url, ch := range g.children(c.ID) {
		wantReasonNaming(t, url, ch.Reason, "Autopilot ships at once", "10")
	}
	if n := strings.Count(g.ledgerText(), `"`+ledger.EventChildWaiting+`"`); n != 4 {
		t.Errorf("%d waiting events over three passes, want one per child", n)
	}
}

func TestAStationCapHoldWithOneCampaignShipRunningLaunchesNoMoreAndSaysWhy(t *testing.T) {
	g, c := capped(t, 2)
	full := false
	g.ships.launch = func(n int, req launcher.Request) (commitments.ShipRef, *launcher.Error) {
		if n > 1 && !full {
			return commitments.ShipRef{}, stationCapRefusal()
		}
		ref := commitments.ShipRef{Session: "ship-" + strconv.Itoa(n), Name: "Ship " + strconv.Itoa(n), Status: "underway"}
		g.ships.hold(req.CommitmentKey, ref)
		return ref, nil
	}
	g.tick()
	g.tick()
	if got, want := g.waitingChildren(c.ID), []string{issue(22), issue(23), issue(24)}; !slices.Equal(got, want) {
		t.Fatalf("waiting %v, want %v", got, want)
	}
	for _, n := range []int{22, 23, 24} {
		wantReasonNaming(t, issue(n), g.children(c.ID)[issue(n)].Reason, "Autopilot ships at once", "10")
	}
	if ch := g.children(c.ID)[issue(21)]; ch.State != ledger.ChildLaunched {
		t.Fatalf("child 21 = %+v, want launched", ch)
	}

	full = true
	g.tick()
	g.tick()
	launched := 0
	for _, ch := range g.children(c.ID) {
		if ch.State == ledger.ChildLaunched {
			launched++
		}
	}
	if launched != 2 {
		t.Errorf("%d children launched once room appeared, want 2: the campaign's cap", launched)
	}
	for _, n := range []int{23, 24} {
		ch := g.children(c.ID)[issue(n)]
		if ch.State != ledger.ChildWaiting {
			t.Errorf("child %d = %+v, want still waiting", n, ch)
		}
		wantReasonNaming(t, issue(n), ch.Reason, "Ships per campaign", "2")
	}
}

func TestAChildTheCampaignCapHoldsSaysSoWhetherTheShipIsUnderwayOrNeedsYou(t *testing.T) {
	for _, status := range []string{"underway", "needs_you"} {
		t.Run(status, func(t *testing.T) {
			g, c := capped(t, 2)
			g.tick()
			g.setStatus(c, 21, status)
			g.tick()
			g.tick()
			for _, n := range []int{23, 24} {
				ch := g.children(c.ID)[issue(n)]
				if ch.State != ledger.ChildWaiting {
					t.Fatalf("child %d = %+v, want waiting", n, ch)
				}
				wantReasonNaming(t, issue(n), ch.Reason, "Ships per campaign", "2")
			}
		})
	}
}

func TestAChildAnotherStationHoldsIsWaitingWithTheStationNamed(t *testing.T) {
	g := newRig(t)
	c := g.work("claude")
	g.ships.launch = func(n int, req launcher.Request) (commitments.ShipRef, *launcher.Error) {
		return commitments.ShipRef{}, &launcher.Error{Status: 409, Msg: "this issue already has a ship", Cause: launcher.CauseIssueHeld, HeldStation: "Studio Mac"}
	}
	g.camp.set(readOf(ready(21)))
	g.tick()
	ch := g.children(c.ID)[issue(21)]
	if ch.State != ledger.ChildWaiting {
		t.Fatalf("child = %+v, want waiting, not failed", ch)
	}
	wantReasonNaming(t, issue(21), ch.Reason, "Studio Mac")
	if n := len(g.cards.cards()); n != 0 {
		t.Errorf("%d cards %+v, want none", n, g.cards.cards())
	}
}

func TestASingleLaunchTheStationCapRefusesWaitsWithTheCapsNameAndCountOnce(t *testing.T) {
	g := newRig(t)
	g.ships.launch = func(int, launcher.Request) (commitments.ShipRef, *launcher.Error) {
		return commitments.ShipRef{}, stationCapRefusal()
	}
	c := dueLaunch(g)
	g.tick()
	got, ok := g.find(c.ID)
	if !ok || !got.Waiting {
		t.Fatalf("commitment = %+v (open %v), want waiting", got, ok)
	}
	wantReasonNaming(t, "commitment", got.WaitReason, "Autopilot ships at once", "10")
	g.tick()
	g.tick()
	if n := strings.Count(g.ledgerText(), `"`+ledger.EventFired+`"`); n != 1 {
		t.Errorf("%d fired events over three identical holds, want 1:\n%s", n, g.ledgerText())
	}
}
