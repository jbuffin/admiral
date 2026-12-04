// Auto-merge leaves every pull request and stack the server launched or ordered the ship on.

package ships

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
)

const launchedStack = "https://github.com/acme/widgets/stack/4"

// launchedOn is the server's own record, which a real launch writes.
func (f *mooredFixture) launchedOn(t *testing.T, session string, urls ...string) {
	t.Helper()
	if err := f.s.State.AddLaunchedOn(session, urls...); err != nil {
		t.Fatal(err)
	}
}

// wantAutoRefused merges as the poll would and expects the 409 that leaves a pull request alone.
func (f *mooredFixture) wantAutoRefused(t *testing.T, session, pr string) {
	t.Helper()
	_, _, refused := f.s.merge(context.Background(), session, mergeTarget{pr: pr, auto: true})
	if refused == nil || refused.status != http.StatusConflict {
		t.Errorf("auto merge of %q = refusal %+v, want 409", pr, refused)
	}
}

// inStack is the details of the first n layers as the recorded stack.
func inStack(n int) map[string]moor.Detail {
	out := stackedDetails(n)
	out[layerURL(7)].Stack.URL = launchedStack
	return out
}

// The ship has cleared its reviewing option, so only the server's record keeps the other PR out.
func TestAutoMergeLandsTheShipsOwnPRAndNotTheOneItWasLaunchedOn(t *testing.T) {
	t.Parallel()
	own, pointedAt := layerURL(7), layerURL(9)
	f, g, control := autoRig(t, independentDetails(2))
	g.set(own, ownStatus())
	g.set(pointedAt, ownStatus())
	session := f.moorAuto(t, "Nelson", "work", own, pointedAt)
	f.launchedOn(t, session, pointedAt)

	f.wantAutoRefused(t, session, pointedAt)
	wantMerges(t, g)

	pollAndAwaitControl(t, f, control)
	waitUntil(t, "the own PR's merge", func() bool { return len(g.mergeLog()) > 0 })
	f.s.landings.Wait()
	wantMerges(t, g, "pr "+own+" squash")
}

func TestAutoMergeCampaignLeavesThePRItsChildWasLaunchedOn(t *testing.T) {
	t.Parallel()
	own, pointedAt := layerURL(7), layerURL(9)
	f, g, _ := campaignRig(t, onCommitment)
	g.detail = independentDetails(2)
	g.set(own, ownStatus())
	g.set(pointedAt, ownStatus())
	key := campaignChild(onCommitment)
	if err := moor.Write(f.home, moor.Record{Name: "Nelson", Session: "nelson", Fleet: "work", Harness: "claude", Checkout: "/src/widgets",
		PRs: []string{own, pointedAt}, Commitment: key, MooredAt: time.Now().UTC().Truncate(time.Second)}); err != nil {
		t.Fatal(err)
	}
	f.launched(t, "nelson")
	if err := f.s.State.SetCommitmentKey("nelson", key); err != nil {
		t.Fatal(err)
	}
	f.launchedOn(t, "nelson", pointedAt)

	f.wantAutoRefused(t, "nelson", pointedAt)
	wantMerges(t, g)

	f.poll()
	wantMerges(t, g, "pr "+own+" squash")
}

func TestAutoMergeLeavesAStackHoldingAPRTheShipWasLaunchedOn(t *testing.T) {
	t.Parallel()
	own, pointedAt := layerURL(9), layerURL(7)
	f, g, control := autoRig(t, stackedDetails(2))
	g.set(own, ownStatus())
	g.set(pointedAt, ownStatus())
	session := f.moorAuto(t, "Nelson", "work", pointedAt, own)
	f.launchedOn(t, session, pointedAt)

	pollAndAwaitControl(t, f, control)
	f.wantAutoRefused(t, session, "")

	wantMerges(t, g)
}

// Every layer here passes the ownership check: the same gh user, opened after the first launch.
func TestAutoMergeLeavesEveryLayerOfAStackTheShipWasLaunchedOn(t *testing.T) {
	t.Parallel()
	for name, layers := range map[string]int{
		"a lone layer":        1,
		"the whole stack too": 2,
	} {
		t.Run(name, func(t *testing.T) {
			f, g, control := autoRig(t, inStack(layers))
			prs := []string{layerURL(7), layerURL(9)}[:layers]
			for _, u := range prs {
				g.set(u, ownStatus())
			}
			session := f.moorAuto(t, "Nelson", "work", prs...)
			f.launchedOn(t, session, launchedStack)

			pollAndAwaitControl(t, f, control)
			f.wantAutoRefused(t, session, "")

			wantMerges(t, g)
		})
	}
}

func TestAutoMergeLandsTheOwnPRBesideAStackTheShipWasLaunchedOn(t *testing.T) {
	t.Parallel()
	layer, own := layerURL(7), layerURL(11)
	details := inStack(1)
	details[own] = independentDetails(3)[own]
	f, g, control := autoRig(t, details)
	g.set(layer, ownStatus())
	g.set(own, ownStatus())
	session := f.moorAuto(t, "Nelson", "work", layer, own)
	f.launchedOn(t, session, launchedStack)

	f.wantAutoRefused(t, session, layer)
	wantMerges(t, g)

	pollAndAwaitControl(t, f, control)
	waitUntil(t, "the own PR's merge", func() bool { return len(g.mergeLog()) > 0 })
	f.s.landings.Wait()
	wantMerges(t, g, "pr "+own+" squash")
}

func TestAutoMergeToggleRefusesAShipLaunchedOnItsOnlyPRs(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	session := f.moor(t, "Nelson", "work", prSeven)
	f.launchedOn(t, session, prSeven)
	mux := guardedMux(f.s)

	if rec := toggle(mux, session, `{"on":true}`); rec.Code != http.StatusConflict {
		t.Errorf("PUT = %d %s, want 409", rec.Code, rec.Body)
	}
	if listedAutoMerge(t, mux)[session] {
		t.Errorf("a refused ship lists auto_merge true")
	}
}

// An issue is neither a pull request nor a stack, so a ship launched on one needs no stack read.
func TestAutoMergeNeedsNoStackReadForAShipLaunchedOnAnIssue(t *testing.T) {
	t.Parallel()
	f, g, control := autoRig(t, nil)
	g.detailErr = errors.New("the query failed")
	g.set(prSeven, ownStatus())
	session := f.moorAuto(t, "Nelson", "work", prSeven)
	f.launchedOn(t, session, "https://github.com/acme/widgets/issues/21")

	pollAndAwaitControl(t, f, control)
	waitUntil(t, "the own PR's merge", func() bool { return len(g.mergeLog()) > 0 })
	f.s.landings.Wait()
	wantMerges(t, g, "pr "+prSeven+" squash")
}

func TestAutoMergeLandsTheOwnStackBesideAnUnreadyPRTheShipWasLaunchedOn(t *testing.T) {
	t.Parallel()
	bottom, top, pointedAt := layerURL(7), layerURL(9), layerURL(11)
	details := stackedDetails(2)
	details[pointedAt] = independentDetails(3)[pointedAt]
	f, g, control := autoRig(t, details)
	g.set(bottom, ownStatus())
	g.set(top, ownStatus())
	g.set(pointedAt, pendingStatus())
	session := f.moorAuto(t, "Nelson", "work", bottom, top, pointedAt)
	f.launchedOn(t, session, pointedAt)

	pollAndAwaitControl(t, f, control)
	waitUntil(t, "the own stack's merge", func() bool { return len(g.mergeLog()) > 0 })
	f.s.landings.Wait()
	wantMerges(t, g, "stack 4 squash")
}

// A ship moored before the server kept the record has only the URL its record carries.
func TestAutoMergeLeavesThePRAMooredShipsRecordWasLaunchedOn(t *testing.T) {
	t.Parallel()
	own, pointedAt := layerURL(7), layerURL(9)
	f, g, control := autoRig(t, independentDetails(2))
	g.set(own, ownStatus())
	g.set(pointedAt, ownStatus())
	if err := moor.Write(f.home, moor.Record{Name: "Nelson", Session: "nelson", Fleet: "work", Harness: "claude", Checkout: "/src/widgets",
		URL: pointedAt + "/files", PRs: []string{own, pointedAt}, AutoMerge: true, MooredAt: time.Now().UTC().Truncate(time.Second)}); err != nil {
		t.Fatal(err)
	}
	f.launched(t, "nelson")

	pollAndAwaitControl(t, f, control)
	waitUntil(t, "the own PR's merge", func() bool { return len(g.mergeLog()) > 0 })
	f.s.landings.Wait()

	wantMerges(t, g, "pr "+own+" squash")
}
