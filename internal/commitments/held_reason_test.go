// A held commitment launch records a reason that names the cap or condition holding it.
package commitments_test

import (
	"github.com/jbuffin/admiral/internal/campaigns"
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

// held is the one reason a campaign commitment gives for the launches it holds.
func (g *rig) held(id string) string {
	g.t.Helper()
	c, ok := g.find(id)
	if !ok {
		g.t.Fatalf("commitment %s is closed, want it open", id)
	}
	return c.HeldReason
}

// noChildReasons fails for a child that carries a reason of its own; a cap or wait hold belongs to the commitment.
func (g *rig) noChildReasons(id string) {
	g.t.Helper()
	for url, ch := range g.children(id) {
		if ch.Reason != "" {
			g.t.Errorf("child %s carries reason %q, want the reason on the commitment", url, ch.Reason)
		}
	}
}

func (g *rig) count(event string) int { return strings.Count(g.ledgerText(), `"event":"`+event+`"`) }

const campaignCapMsg = "Ships per campaign: 2 of 2 running"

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
	if got := g.held(c.ID); got != stationCapMsg {
		t.Errorf("commitment reason = %q, want the station cap's message %q", got, stationCapMsg)
	}
	g.noChildReasons(c.ID)
	if n := g.count(ledger.EventChildWaiting); n != 4 {
		t.Errorf("%d waiting events over three passes, want one per child", n)
	}
	if n := g.count(ledger.EventHeld); n != 1 {
		t.Errorf("%d held events over three identical passes, want 1", n)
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
	if got := g.held(c.ID); got != stationCapMsg {
		t.Errorf("commitment reason = %q, want the station cap's message %q", got, stationCapMsg)
	}
	g.noChildReasons(c.ID)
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
		if ch := g.children(c.ID)[issue(n)]; ch.State != ledger.ChildWaiting {
			t.Errorf("child %d = %+v, want still waiting", n, ch)
		}
	}
	if got := g.held(c.ID); got != campaignCapMsg {
		t.Errorf("commitment reason = %q, want %q", got, campaignCapMsg)
	}
	g.noChildReasons(c.ID)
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
				if ch := g.children(c.ID)[issue(n)]; ch.State != ledger.ChildWaiting {
					t.Fatalf("child %d = %+v, want waiting", n, ch)
				}
			}
			if got := g.held(c.ID); got != campaignCapMsg {
				t.Errorf("commitment reason = %q, want %q", got, campaignCapMsg)
			}
			g.noChildReasons(c.ID)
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

func TestAChildOnAPRAnotherStationsMooredShipCarriesWaitsNamingThePR(t *testing.T) {
	g := newRig(t)
	c := g.work("claude")
	g.ships.launch = func(n int, req launcher.Request) (commitments.ShipRef, *launcher.Error) {
		return commitments.ShipRef{}, &launcher.Error{Status: 409, Msg: "this PR already has a ship", Cause: launcher.CauseIssueHeld, HeldStation: "Studio Mac"}
	}
	g.camp.set(readOf(ready(22)))
	g.tick()
	ch := g.children(c.ID)[issue(22)]
	if ch.State != ledger.ChildWaiting {
		t.Fatalf("child = %+v, want waiting, not failed", ch)
	}
	wantReasonNaming(t, issue(22), ch.Reason, "Studio Mac", "PR")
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

func TestHoldsThatAlternateOverManyPassesKeepChildEventsLinearAndPostNoTooLargeCard(t *testing.T) {
	g := newRig(t)
	c := g.work("claude")
	const n = 16
	var nodes []*campaigns.Node
	for i := 1; i <= n; i++ {
		nodes = append(nodes, ready(i))
	}
	read := readOf(nodes...)
	read.MaxShips = 2
	g.camp.set(read)
	stationFull := false
	var keys []string
	g.ships.launch = func(k int, req launcher.Request) (commitments.ShipRef, *launcher.Error) {
		if stationFull {
			return commitments.ShipRef{}, stationCapRefusal()
		}
		ref := commitments.ShipRef{Session: "ship-" + strconv.Itoa(k), Status: "underway"}
		g.ships.hold(req.CommitmentKey, ref)
		keys = append(keys, req.CommitmentKey)
		return ref, nil
	}
	for passes := 0; len(keys) < n; passes++ {
		if passes > 4*n {
			t.Fatalf("%d of %d children launched after %d passes", len(keys), n, passes)
		}
		stationFull = true
		g.tick()
		if got := g.held(c.ID); got != stationCapMsg {
			t.Fatalf("pass %d with the station full: reason = %q, want %q", passes, got, stationCapMsg)
		}
		stationFull = false
		g.tick()
		if left := n - len(keys); left > 0 {
			if got := g.held(c.ID); got != campaignCapMsg {
				t.Fatalf("pass %d with the campaign full, %d children left: reason = %q, want %q", passes, left, got, campaignCapMsg)
			}
			// A campaign ship ends, so the next pass finds room in the campaign and none in the station.
			key := keys[len(keys)-2]
			ref, _ := g.ships.Holder(key)
			ref.Status = "anchored"
			g.ships.hold(key, ref)
		}
	}
	if got := g.held(c.ID); got != "" {
		t.Errorf("reason = %q once every child launched, want it cleared", got)
	}
	if cards := g.cardsOf(c.ID, commitments.OutcomeTooLarge); len(cards) != 0 {
		t.Errorf("%d too_large cards %+v, want none", len(cards), cards)
	}
	// Each child records at most a waiting and a launched event, however often the hold changed.
	if got, _ := g.find(c.ID); got.ChildEvents > 2*n {
		t.Errorf("%d child events for %d children, want at most %d", got.ChildEvents, n, 2*n)
	}
	// The commitment records the reason once per change, which does not grow with the number of children.
	if got, most := g.count(ledger.EventHeld), 2*n+1; got > most {
		t.Errorf("%d held events over %d children, want at most %d", got, n, most)
	}
}

func TestChildrenAnotherStationHoldsCostOneWaitingEventEachWhileTheCampaignFlipsBetweenFullAndNot(t *testing.T) {
	g, c := capped(t, 2)
	read := readOf(ready(21), ready(22), ready(23), ready(24), ready(25))
	read.MaxShips = 2
	g.camp.set(read)
	claimed := true
	g.ships.launch = func(k int, req launcher.Request) (commitments.ShipRef, *launcher.Error) {
		if strings.HasSuffix(req.CommitmentKey, "/23") || strings.HasSuffix(req.CommitmentKey, "/24") {
			if claimed {
				return commitments.ShipRef{}, &launcher.Error{Status: 409, Msg: "this issue already has a ship", Cause: launcher.CauseIssueHeld, HeldStation: "Studio Mac"}
			}
		}
		ref := commitments.ShipRef{Session: "ship-" + strconv.Itoa(k), Status: "underway"}
		g.ships.hold(req.CommitmentKey, ref)
		return ref, nil
	}
	g.tick() // 21 and 22 launch; the campaign holds 23, 24 and 25
	flip := func() {
		g.setStatus(c, 21, "anchored")
		g.tick() // room for one: 23 and 24 are tried again and the other station's claim refuses them
		g.setStatus(c, 21, "underway")
		g.tick() // full again
	}
	flip()
	settled := g.count(ledger.EventChildWaiting)
	for i := 0; i < 10; i++ {
		flip()
	}
	if n := g.count(ledger.EventChildWaiting); n != settled {
		t.Errorf("%d waiting events after 11 flips, want the %d the first flip left", n, settled)
	}
	for _, n := range []int{23, 24} {
		if got := g.children(c.ID)[issue(n)].Reason; got != "Another station holds this issue: Studio Mac" {
			t.Errorf("child %d reason = %q, want the station named", n, got)
		}
	}
	if settled > 5 {
		t.Errorf("%d waiting events after the first flip, want at most a hold and a claim reason for each of 23 and 24, and one for 25", settled)
	}
}

func TestACountAboveTheCapMovesTheCommitmentsReasonOncePerCountAndSpendsNoChildEvent(t *testing.T) {
	g, c := capped(t, 3)
	g.tick() // 21, 22 and 23 launch; 24 waits for the campaign
	read := readOf(ready(21), ready(22), ready(23), ready(24))
	read.MaxShips = 1
	g.camp.set(read)
	g.tick()
	before, _ := g.find(c.ID)
	texts := []string{"Ships per campaign: 3 of 1 running", "Ships per campaign: 2 of 1 running", "Ships per campaign: 1 of 1 running"}
	if before.HeldReason != texts[0] {
		t.Fatalf("reason = %q, want %q", before.HeldReason, texts[0])
	}
	for i, n := range []int{23, 22} {
		g.setStatus(c, n, "anchored")
		g.tick()
		g.tick()
		if got := g.held(c.ID); got != texts[i+1] {
			t.Fatalf("reason = %q, want %q", got, texts[i+1])
		}
	}
	if got, _ := g.find(c.ID); got.ChildEvents != before.ChildEvents {
		t.Errorf("child events moved from %d to %d while the count fell, want none", before.ChildEvents, got.ChildEvents)
	}
	if n := g.count(ledger.EventHeld); n != 4 {
		t.Errorf("%d held events, want 4: 3 of 3, 3 of 1, 2 of 1, 1 of 1 (once per distinct text)", n)
	}
}

func TestAChildThatLeavesTheLaunchPlanLeavesNoStaleReasonBehind(t *testing.T) {
	g, c := capped(t, 1)
	g.tick()
	g.tick()
	if got := g.held(c.ID); got != "Ships per campaign: 1 of 1 running" {
		t.Fatalf("reason = %q, want the campaign's", got)
	}
	// Every waiting child closes, so nothing is held any more.
	g.camp.set(readOf(ready(21)))
	g.tick()
	if got := g.held(c.ID); got != "" {
		t.Errorf("reason = %q after the held children left the plan, want it cleared", got)
	}
	g.noChildReasons(c.ID)
}

func TestACapOrWaitHoldReplacesAnotherStationsReasonOnTheChild(t *testing.T) {
	g := newRig(t)
	c := g.work("claude")
	g.camp.set(readOf(ready(21)))
	refuse := &launcher.Error{Status: 409, Msg: "this issue already has a ship", Cause: launcher.CauseIssueHeld, HeldStation: "Studio Mac"}
	g.ships.launch = func(int, launcher.Request) (commitments.ShipRef, *launcher.Error) {
		return commitments.ShipRef{}, refuse
	}
	g.tick()
	g.tick()
	if got := g.children(c.ID)[issue(21)].Reason; got != "Another station holds this issue: Studio Mac" {
		t.Fatalf("child reason = %q, want the station named", got)
	}
	if got := g.held(c.ID); got != "" {
		t.Errorf("commitment reason = %q for a per-child hold, want none", got)
	}
	refuse = stationCapRefusal()
	g.tick()
	g.noChildReasons(c.ID)
	if got := g.held(c.ID); got != stationCapMsg {
		t.Errorf("commitment reason = %q, want %q", got, stationCapMsg)
	}
}

func TestAYesHeldByTheCampaignCapShowsWhyOnTheProposalAndLaunchesOnceThereIsRoom(t *testing.T) {
	g, c, id := askedThenReady(t, 1, 22)
	g.tick()
	g.props.reply(id, commitments.ProposalYes)
	g.tick()
	g.tick()
	got, _ := g.find(c.ID)
	if got.Proposal == nil || got.Proposal.Held != "Ships per campaign: 1 of 1 running" {
		t.Fatalf("proposal = %+v, want it open and held by the campaign cap", got.Proposal)
	}
	if n := g.count(ledger.EventProposalHeld); n != 1 {
		t.Errorf("%d proposal_held events over two passes, want 1", n)
	}
	g.setStatus(c, 22, "anchored")
	g.tick()
	g.tick()
	got, _ = g.find(c.ID)
	if got.Proposal != nil {
		t.Errorf("proposal = %+v after the child launched, want it cleared", got.Proposal)
	}
	if ch := got.Children[0]; ch.URL == issue(21) && ch.State != ledger.ChildLaunched {
		t.Errorf("child = %+v, want launched", ch)
	}
}

func TestAYesHeldByALauncherWaitShowsWhyOnTheProposalAndLaunchesOnceItEnds(t *testing.T) {
	g, c, id := askedThenReady(t, 3)
	wait := true
	g.ships.launch = func(k int, req launcher.Request) (commitments.ShipRef, *launcher.Error) {
		if wait {
			return commitments.ShipRef{}, refusal(http.StatusConflict, "the terminal host is restarting", "Waiting for the terminal host")
		}
		ref := commitments.ShipRef{Session: "ship-" + strconv.Itoa(k), Status: "underway"}
		g.ships.hold(req.CommitmentKey, ref)
		return ref, nil
	}
	g.props.reply(id, commitments.ProposalYes)
	g.tick()
	g.tick()
	got, _ := g.find(c.ID)
	if got.Proposal == nil || got.Proposal.Held != "Waiting for the terminal host" {
		t.Fatalf("proposal = %+v, want it open and held by the wait", got.Proposal)
	}
	if n := g.count(ledger.EventProposalHeld); n != 1 {
		t.Errorf("%d proposal_held events over two passes, want 1", n)
	}
	wait = false
	g.tick()
	if got, _ = g.find(c.ID); got.Proposal != nil {
		t.Errorf("proposal = %+v after the launch, want it cleared", got.Proposal)
	}
}
