// A campaign runs no more ships at once than its resolved cap.
package commitments_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/campaigns"
	"github.com/jbuffin/admiral/internal/commitments"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/ledger"
)

// capped is a rig whose launched ships are listed underway, over four ready children and the given cap.
func capped(t *testing.T, maxShips int) (*rig, ledger.Commitment) {
	t.Helper()
	g := newRig(t)
	c := g.work("claude")
	read := readOf(ready(21), ready(22), ready(23), ready(24))
	read.MaxShips = maxShips
	g.camp.set(read)
	g.ships.launch = func(n int, req launcher.Request) (commitments.ShipRef, *launcher.Error) {
		ref := commitments.ShipRef{Session: "ship-" + strconv.Itoa(n), Name: "Ship " + strconv.Itoa(n), Status: "underway"}
		g.ships.hold(req.CommitmentKey, ref)
		return ref, nil
	}
	return g, c
}

func (g *rig) launchedOrders() []string {
	var out []string
	for _, call := range g.ships.requests() {
		out = append(out, call.req.OrderID)
	}
	return out
}

func orders(ns ...int) []string {
	var out []string
	for _, n := range ns {
		out = append(out, campID+"/"+issue(n))
	}
	return out
}

func (g *rig) waitingChildren(id string) []string {
	var out []string
	for url, ch := range g.children(id) {
		if ch.State == ledger.ChildWaiting {
			out = append(out, url)
		}
	}
	slices.Sort(out)
	return out
}

func (g *rig) setStatus(c ledger.Commitment, n int, status string) {
	key := "commitment:" + c.ID + ":" + issue(n)
	ref, ok := g.ships.Holder(key)
	if !ok {
		g.t.Fatalf("no ship holds child %d", n)
	}
	ref.Status = status
	g.ships.hold(key, ref)
}

func TestACampaignLaunchesUpToItsCapAndMarksTheRestWaiting(t *testing.T) {
	for name, tc := range map[string]struct {
		cap               int
		launched, waiting []int
	}{
		"the default":          {3, []int{21, 22, 23}, []int{24}},
		"an override below it": {1, []int{21}, []int{22, 23, 24}},
		"an override at two":   {2, []int{21, 22}, []int{23, 24}},
		"an override above it": {4, []int{21, 22, 23, 24}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			g, c := capped(t, tc.cap)
			g.tick()
			g.tick()
			if got, want := g.launchedOrders(), orders(tc.launched...); !slices.Equal(got, want) {
				t.Errorf("launched %v, want %v", got, want)
			}
			var want []string
			for _, n := range tc.waiting {
				want = append(want, issue(n))
			}
			if got := g.waitingChildren(c.ID); !slices.Equal(got, want) {
				t.Errorf("waiting %v, want %v", got, want)
			}
		})
	}
}

func TestAChildHeldByTheCapIsMarkedWaitingOnce(t *testing.T) {
	g, _ := capped(t, 3)
	g.tick()
	g.tick()
	g.tick()
	if got := strings.Count(g.ledgerText(), `"`+ledger.EventChildWaiting+`"`); got != 1 {
		t.Errorf("%d waiting events, want 1:\n%s", got, g.ledgerText())
	}
}

func TestTheNextChildLaunchesWhenARunningShipStopsRunning(t *testing.T) {
	for _, status := range []string{"anchored", "sailing_off", "moored", "gone"} {
		t.Run(status, func(t *testing.T) {
			g, c := capped(t, 2)
			g.tick()
			g.setStatus(c, 21, status)
			g.tick()
			g.tick()
			if got, want := g.launchedOrders(), orders(21, 22, 23); !slices.Equal(got, want) {
				t.Errorf("launched %v, want exactly one more: %v", got, want)
			}
			if got, want := g.waitingChildren(c.ID), []string{issue(24)}; !slices.Equal(got, want) {
				t.Errorf("waiting %v, want %v", got, want)
			}
		})
	}
}

func TestAShipThatNeedsYouKeepsItsSlot(t *testing.T) {
	g, c := capped(t, 2)
	g.tick()
	g.setStatus(c, 21, "needs_you")
	g.tick()
	if got, want := g.launchedOrders(), orders(21, 22); !slices.Equal(got, want) {
		t.Errorf("launched %v, want %v", got, want)
	}
}

func TestAWithYouShipCountsTowardTheCap(t *testing.T) {
	g := newRig(t)
	c := g.work("claude")
	withYou := child(issue(21), campaigns.WithYou, campaigns.Underway)
	read := readOf(withYou, ready(22), ready(23))
	read.MaxShips = 2
	g.camp.set(read)
	g.appendRaw(`{"v":1,"ts":"` + stamp(t0) + `","event":"` + ledger.EventChildLaunched + `","id":"` + c.ID + `","url":"` + issue(21) + `","ship":"mine","mode":"with_you"}` + "\n")
	if got := g.children(c.ID)[issue(21)].State; got != ledger.ChildLaunched {
		t.Fatalf("seeded With-you child is %q, want launched", got)
	}
	g.ships.hold("commitment:"+c.ID+":"+issue(21), commitments.ShipRef{Session: "mine", Name: "Mine", Status: "underway"})
	g.tick()
	if got, want := g.launchedOrders(), orders(22); !slices.Equal(got, want) {
		t.Errorf("launched %v, want %v", got, want)
	}
}

// askedThenReady opens the proposal for child 21 while there is room, then adds ready Without-you children.
func askedThenReady(t *testing.T, maxShips int, ns ...int) (*rig, ledger.Commitment, string) {
	t.Helper()
	g, c := capped(t, maxShips)
	read := readOf(withYou(21))
	read.MaxShips = maxShips
	g.camp.set(read)
	g.tick()
	id := g.asked(t, 1)[0].ID
	nodes := []*campaigns.Node{withYou(21)}
	for _, n := range ns {
		nodes = append(nodes, ready(n))
	}
	read = readOf(nodes...)
	read.MaxShips = maxShips
	g.camp.set(read)
	return g, c, id
}

func TestAYesAndReadyChildrenInOnePassStayWithinTheCap(t *testing.T) {
	g, c, id := askedThenReady(t, 2, 22, 23)
	g.props.reply(id, commitments.ProposalYes)
	g.tick()
	if got, want := g.launchedOrders(), orders(21, 22); !slices.Equal(got, want) {
		t.Errorf("launched %v, want %v", got, want)
	}
	if got, want := g.waitingChildren(c.ID), []string{issue(23)}; !slices.Equal(got, want) {
		t.Errorf("waiting %v, want %v", got, want)
	}
}

func TestAYesAtTheCapWaitsAndLaunchesOnceAShipFinishes(t *testing.T) {
	g, c, id := askedThenReady(t, 1, 22)
	g.tick()
	g.props.reply(id, commitments.ProposalYes)
	g.tick()
	if got, want := g.launchedOrders(), orders(22); !slices.Equal(got, want) {
		t.Fatalf("launched %v at the cap, want only %v", got, want)
	}
	if w := g.props.withdrawals(); len(w) != 0 {
		t.Fatalf("withdrawn %v, want the answered question kept", w)
	}
	g.setStatus(c, 22, "anchored")
	g.tick()
	g.tick()
	if got, want := g.launchedOrders(), orders(22, 21); !slices.Equal(got, want) {
		t.Errorf("launched %v, want %v", got, want)
	}
	if ch := g.children(c.ID)[issue(21)]; ch.State != ledger.ChildLaunched || ch.Mode != ledger.ModeWithYou {
		t.Errorf("child = %+v, want launched with you", ch)
	}
}

func TestACampaignAtItsCapProposesNothingUntilASlotFrees(t *testing.T) {
	g, c := capped(t, 2)
	read := readOf(withYou(21), ready(22), ready(23))
	read.MaxShips = 2
	g.camp.set(read)
	g.tick()
	g.tick()
	g.asked(t, 0)
	g.setStatus(c, 22, "anchored")
	g.tick()
	g.asked(t, 1)
}
