package ships

// Replaying the launches held for risks once the fleet accepts them, against a real tmux and a fake claude.

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/commitments"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/ledger"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/riskaccept"
	"github.com/jbuffin/admiral/internal/server"
)

// gated makes the fake-claude rig refuse every claude launch for risks until open is set.
func gated(r *wakeRig) *atomic.Bool {
	var open atomic.Bool
	r.s.RiskAccepted = func(string, string) (string, bool, error) { return "darwin", open.Load(), nil }
	return &open
}

func (r *wakeRig) routine(trigger, title string) launcher.Request {
	return launcher.Request{Fleet: "work", Harness: "claude", Dir: r.checkout, Skill: launcher.Skill{Kind: "none"},
		Title: title, Via: "routine", RoutineKey: "routine:" + trigger, TriggerID: trigger, Unattended: true, QuietGate: true}
}

func (r *wakeRig) refuseHeld(t *testing.T, req launcher.Request) {
	t.Helper()
	if _, lerr := r.s.Launch(r.ctx, req); lerr == nil || lerr.Cause != launcher.CauseRiskUnaccepted {
		t.Fatalf("Launch = %+v, want a risk_unaccepted refusal", lerr)
	}
}

func (r *wakeRig) heldKeys(t *testing.T) []string {
	t.Helper()
	got, err := inbox.HeldLaunches(r.home, "work", "claude", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	return heldKeys(got)
}

func (r *wakeRig) riskItems(t *testing.T) int {
	t.Helper()
	in := &inbox.Service{Home: r.home, Hub: server.NewHub()}
	in.Refresh()
	n := 0
	for _, it := range in.List() {
		if strings.Contains(strings.ToLower(string(it.Kind)), "risk_unaccepted") {
			n++
		}
	}
	return n
}

func results(res []riskaccept.HeldResult) map[string]riskaccept.HeldResult {
	out := map[string]riskaccept.HeldResult{}
	for _, h := range res {
		out[h.Key] = h
	}
	return out
}

func TestReplayStartsEachHeldLaunchAsTheUnattendedLaunchItWasAndClosesTheItem(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	open := gated(r)
	r.refuseHeld(t, r.routine("trg-1", "Nightly sweep"))
	r.refuseHeld(t, r.routine("trg-2", "Weekly digest"))
	open.Store(true)
	res := r.s.ReplayHeld(r.ctx, "work", "claude", "darwin")
	got := results(res)
	if len(res) != 2 || got["trg-1"].Outcome != riskaccept.OutcomeStarted || got["trg-2"].Outcome != riskaccept.OutcomeStarted || got["trg-1"].Ship == "" {
		t.Fatalf("results = %+v, want both started, each naming its ship", res)
	}
	r.started(t, 2)
	for _, h := range res {
		waitUntil(t, "the replayed ship in the list", func() bool { _, ok := r.shipsVia(t, h.Ship); return ok })
		if via, _ := r.shipsVia(t, h.Ship); via != "routine" {
			t.Errorf("ship %q via %q, want the routine's own via: a replay carries no more authority", h.Ship, via)
		}
	}
	if keys := r.heldKeys(t); len(keys) != 0 {
		t.Errorf("held = %v after both started, want none", keys)
	}
	if n := r.riskItems(t); n != 0 {
		t.Errorf("risk items = %d, want the item closed once nothing is held", n)
	}
}

func TestReplayDropsALaunchWhoseWorkAlreadyHasAShipAndStartsNoSecond(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	open := gated(r)
	child := r.routine("", "Fix the parser")
	child.Via, child.RoutineKey, child.CommitmentKey = "admiralbot", "", "commitment:c1"
	r.refuseHeld(t, child)
	open.Store(true)
	if _, lerr := r.s.Launch(r.ctx, child); lerr != nil {
		t.Fatalf("Launch after accepting = %v", lerr)
	}
	r.started(t, 1)
	if keys := r.heldKeys(t); len(keys) != 0 {
		t.Errorf("held = %v, want the entry gone once the child launched", keys)
	}
	if n := r.riskItems(t); n != 0 {
		t.Errorf("risk items = %d, want the item closed", n)
	}
	if res := r.s.ReplayHeld(r.ctx, "work", "claude", "darwin"); len(res) != 0 {
		t.Errorf("results = %+v, want nothing left to replay", res)
	}
}

func TestReplayDropsAHeldChildWhoseCampaignWasCanceled(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	open := gated(r)
	child := r.routine("", "Fix the parser")
	child.Via, child.RoutineKey, child.CommitmentKey = "admiralbot", "", "commitment:c9"
	r.refuseHeld(t, child)
	r.s.HeldWanted = func(req launcher.Request) bool { return req.CommitmentKey != "commitment:c9" }
	open.Store(true)
	res := r.s.ReplayHeld(r.ctx, "work", "claude", "darwin")
	if len(res) != 1 || res[0].Outcome != riskaccept.OutcomeDropped || !strings.Contains(res[0].Message, "canceled") {
		t.Fatalf("results = %+v, want dropped: canceled", res)
	}
	if keys := r.heldKeys(t); len(keys) != 0 {
		t.Errorf("held = %v, want the canceled child removed", keys)
	}
	if ships := r.s.List(); len(ships) != 0 {
		t.Errorf("ships = %+v, want none started for a canceled child", ships)
	}
}

func TestReplayKeepsALaunchRefusedAgainWithItsReasonAndAFlushedLaterReplayStartsIt(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	open := gated(r)
	req := r.routine("trg-1", "Nightly sweep")
	req.Resources = []string{"phone"}
	r.refuseHeld(t, req)
	r.refuseHeld(t, r.routine("trg-2", "Weekly digest"))
	open.Store(true)
	r.mu.Lock()
	r.refuseName, r.refuseWhy = "phone", "in use by another ship"
	r.mu.Unlock()
	res := r.s.ReplayHeld(r.ctx, "work", "claude", "darwin")
	got := results(res)
	if got["trg-1"].Outcome != riskaccept.OutcomeRefused || !strings.Contains(got["trg-1"].Message, "phone") || got["trg-2"].Outcome != riskaccept.OutcomeStarted {
		t.Fatalf("results = %+v, want trg-1 refused with its reason and trg-2 started", res)
	}
	if keys := r.heldKeys(t); len(keys) != 1 || keys[0] != "trg-1" {
		t.Errorf("held = %v, want only the refused launch", keys)
	}
	if n := r.riskItems(t); n != 1 {
		t.Errorf("risk items = %d, want the item kept while a launch is held", n)
	}
	r.mu.Lock()
	r.refuseWhy = ""
	r.mu.Unlock()
	res = r.s.ReplayHeld(r.ctx, "work", "claude", "darwin")
	if len(res) != 1 || res[0].Key != "trg-1" || res[0].Outcome != riskaccept.OutcomeStarted {
		t.Fatalf("second replay = %+v, want only trg-1, started: a started launch never runs twice", res)
	}
	if n := r.riskItems(t); n != 0 {
		t.Errorf("risk items = %d once nothing is held, want the item closed", n)
	}
}

func TestReplayWithNothingHeldStartsNothing(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	open := gated(r)
	r.refuseHeld(t, r.routine("trg-1", "Nightly sweep"))
	open.Store(true)
	if res := r.s.ReplayHeld(context.Background(), "work", "claude", "darwin"); len(res) != 1 {
		t.Fatalf("first replay = %+v, want the one held launch", res)
	}
	if res := r.s.ReplayHeld(context.Background(), "work", "claude", "darwin"); len(res) != 0 {
		t.Errorf("second replay = %+v, want none: each held launch runs at most once", res)
	}
}

type runnerShips struct{ s *Service }

func (r runnerShips) Launch(ctx context.Context, req launcher.Request) (commitments.ShipRef, *launcher.Error) {
	sh, lerr := r.s.Launch(ctx, req)
	return commitments.ShipRef{Session: sh.Session, Name: sh.Name, Status: sh.Status}, lerr
}

func (r runnerShips) Holder(key string) (commitments.ShipRef, bool) {
	sh, ok := r.s.Holder(key)
	return commitments.ShipRef{Session: sh.Session, Name: sh.Name, Status: sh.Status}, ok
}

type noCards struct{}

func (noCards) PostCard(string, commitments.Card) error { return nil }

func TestACommitmentTheGateRefusedStaysOpenUntilTheAcceptReplayStartsItThroughTheRealRunner(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 3)
	open := gated(r)
	led := ledger.New(r.home, time.Now)
	runner := &commitments.Runner{Home: r.home, Ledger: led, Fleets: func() []string { return []string{"work"} },
		Clock: commitments.Clock{Now: time.Now, After: time.After}, Ships: runnerShips{r.s}, Cards: noCards{}}
	r.s.HeldWanted = runner.Wanted
	spec := `{"fleet":"work","harness":"claude","dir":"` + r.checkout + `","skill":{"kind":"none"},"text":"fix the build"}`
	add := func() string {
		c, err := led.AddCommitment("work", ledger.Commitment{Text: "fix the build", Trigger: ledger.Trigger{Kind: ledger.TriggerTime, Subject: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}, Action: ledger.ActionLaunch, Launch: []byte(spec)}, "admiralbot")
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	openIDs := func() []string {
		list, err := led.Commitments("work")
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, c := range list {
			ids = append(ids, c.ID)
		}
		return ids
	}
	kept, canceled := add(), add()
	runner.Tick(r.ctx)
	if got := r.heldKeys(t); len(got) != 2 || len(openIDs()) != 2 {
		t.Fatalf("held = %v, open = %v after the refusal, want both held and both still open", got, openIDs())
	}
	if err := led.CancelCommitment("work", canceled); err != nil {
		t.Fatal(err)
	}
	open.Store(true)
	runner.Tick(r.ctx)
	if n := len(r.s.List()) + len(r.s.Pending()); n != 0 {
		t.Fatalf("%d ships after a record-only accept and a poll, want none: only the replay starts a held commitment", n)
	}
	got := results(r.s.ReplayHeld(r.ctx, "work", "claude", "darwin"))
	if got["commitment:"+kept].Outcome != riskaccept.OutcomeStarted || got["commitment:"+canceled].Outcome != riskaccept.OutcomeDropped {
		t.Fatalf("results = %+v, want the open commitment started and the canceled one dropped", got)
	}
	waitUntil(t, "the commitment's ship held under its key", func() bool { _, ok := r.s.Holder("commitment:" + kept); return ok })
	runner.Tick(r.ctx)
	if ids := openIDs(); len(ids) != 0 {
		t.Errorf("open commitments = %v, want the started one closed", ids)
	}
}

func TestAHeldEntryStoredForAnotherHarnessIsDroppedNotLaunched(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	open := gated(r)
	r.refuseHeld(t, r.routine("trg-1", "Nightly sweep"))
	open.Store(true)
	res := r.s.ReplayHeld(r.ctx, "work", "claude", "darwin")
	if len(res) != 1 || res[0].Outcome != riskaccept.OutcomeStarted {
		t.Fatalf("results = %+v, want the matching entry started", res)
	}
	h := inbox.HeldLaunch{Key: "x", What: "stray"}
	h.Request = []byte(`{"fleet":"work","harness":"copilot","dir":"` + r.checkout + `","skill":{"kind":"none"}}`)
	if got := r.s.replayOne(r.ctx, h, "work", "claude"); got.Outcome != riskaccept.OutcomeDropped {
		t.Errorf("replay of a copilot entry under claude = %+v, want dropped", got)
	}
}

func TestAFeedbackWakeRefusedForRisksIsReleasedWhenItLaterRunsAndTheItemCloses(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 3)
	open := gated(r)
	r.moored(t, 1)
	if _, lerr := r.s.FeedbackRound(r.ctx, "saltpaw", wakePR, "fix the nit", moor.WakeState{}); lerr == nil || lerr.Cause != launcher.CauseRiskUnaccepted {
		t.Fatalf("FeedbackRound = %+v, want a risk refusal", lerr)
	}
	if got := r.heldKeys(t); len(got) != 1 || got[0] != "wake:saltpaw" {
		t.Fatalf("held = %v, want the wake named", got)
	}
	open.Store(true)
	if _, lerr := r.s.FeedbackRound(r.ctx, "saltpaw", wakePR, "fix the nit", moor.WakeState{}); lerr != nil {
		t.Fatalf("FeedbackRound after accepting = %v", lerr)
	}
	if got := r.heldKeys(t); len(got) != 0 {
		t.Errorf("held = %v after the wake ran, want its name gone", got)
	}
	if n := r.riskItems(t); n != 0 {
		t.Errorf("risk items = %d, want the item closed", n)
	}
}
