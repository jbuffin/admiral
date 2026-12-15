package ships

// An unattended launch the risk gate refuses is kept for the Accept that replays it; a wake is only named.

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/standing"
)

var gateNow = time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)

func (r *riskRig) routine(trigger, title string) launcher.Request {
	return launcher.Request{Fleet: "work", Harness: "copilot", Dir: r.home, Skill: launcher.Skill{Kind: "none"},
		Title: title, Via: "routine", RoutineKey: "routine:r1", TriggerID: trigger, Autopilot: true, QuietGate: true, Unattended: true}
}

func (r *riskRig) held(t *testing.T) []inbox.HeldLaunch {
	t.Helper()
	got, err := inbox.HeldLaunches(r.home, "work", "copilot", "darwin")
	if err != nil {
		t.Fatalf("HeldLaunches: %v", err)
	}
	return got
}

func (r *riskRig) refuse(t *testing.T, req launcher.Request) {
	t.Helper()
	if _, lerr := r.s.Launch(context.Background(), req); lerr == nil || lerr.Cause != launcher.CauseRiskUnaccepted {
		t.Fatalf("Launch = %+v, want a risk_unaccepted refusal", lerr)
	}
}

func heldKeys(hs []inbox.HeldLaunch) []string {
	out := []string{}
	for _, h := range hs {
		out = append(out, h.Key)
	}
	return out
}

func TestTwoDifferentRoutineRunsRefusedForRisksAreBothHeldUnderTheirTriggerAndTheSameRunRetriedReplacesItsEntry(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	r.s.riskNow = func() time.Time { return gateNow }
	r.refuse(t, r.routine("trg-1", "Nightly sweep"))
	r.refuse(t, r.routine("trg-2", "Weekly digest"))
	r.refuse(t, r.routine("trg-1", "Nightly sweep"))
	got := r.held(t)
	if !slices.Equal(heldKeys(got), []string{"trg-1", "trg-2"}) {
		t.Fatalf("held keys = %v, want one entry per trigger: the shared routine key must not merge two runs", heldKeys(got))
	}
	if got[0].What != "Nightly sweep" || !got[0].At.Equal(gateNow) || len(got[0].Request) == 0 {
		t.Errorf("held[0] = %+v, want its name, the injected clock's time and the request", got[0])
	}
}

func TestACommitmentChildIsHeldUnderItsCommitmentKeyAndAChatLaunchByAdmiralBotUnderTheChatKey(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	child := r.routine("", "Fix the parser")
	child.Via, child.RoutineKey, child.CommitmentKey = "admiralbot", "", "commitment:c1"
	r.refuse(t, child)
	chat := launcher.Request{Fleet: "work", Harness: "copilot", Dir: r.home, Skill: launcher.Skill{Kind: "none"}, ChatMessage: "m42", Title: "Look at the build"}
	if _, lerr := r.s.Launch(actor.WithFleet(context.Background(), "work"), chat); lerr == nil || lerr.Cause != "risk_unaccepted" {
		t.Fatalf("AdmiralBot launch = %+v, want a risk refusal", lerr)
	}
	// The same launch again is the same work: one entry.
	r.s.Launch(actor.WithFleet(context.Background(), "work"), chat)
	got := r.held(t)
	if len(got) != 2 || got[0].Key != "commitment:c1" || got[1].Key == "" {
		t.Fatalf("held = %+v, want the commitment child and one AdmiralBot launch", got)
	}
}

func TestAFeedbackWakeRefusedForRisksIsNamedAsWaitingAndHoldsNoRequest(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	r.refuse(t, r.routine("trg-1", "Nightly sweep"))
	session := r.moorRisky(t, "Saltpaw", "copilot", "")
	if _, lerr := r.s.FeedbackRound(context.Background(), session, prSeven, "fix the nit", moor.WakeState{}); lerr == nil {
		t.Fatal("the wake went through, want a refusal")
	}
	var wake *inbox.HeldLaunch
	for _, h := range r.held(t) {
		if h.Wake {
			wake = &h
		}
	}
	if wake == nil || wake.What != "Saltpaw" || len(wake.Request) != 0 {
		t.Errorf("held = %+v, want the wake named Saltpaw with no stored request: it retries on its own", r.held(t))
	}
}

func TestAnAttendedLaunchRefusedForRisksIsNotHeld(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	r.refuse(t, r.routine("trg-1", "Nightly sweep"))
	if len(r.held(t)) != 1 {
		t.Fatal("the routine run was not held")
	}
	hand := launcher.Request{Fleet: "work", Harness: "copilot", Dir: r.home, Skill: launcher.Skill{Kind: "none"}}
	r.refuse(t, hand)
	if got := r.held(t); len(got) != 1 {
		t.Errorf("held = %+v after a hand launch was refused, want only the routine run", got)
	}
}

func TestAHeldRequestRoundTripsEveryFieldTheReplayUses(t *testing.T) {
	t.Parallel()
	want := launcher.Request{
		Fleet: "work", Harness: "copilot", Dir: "/work/widgets", Clone: true, CloneRepo: "acme/widgets", Skill: launcher.Skill{Kind: "skill", Name: "tdd"},
		Source: "github", OrderID: "o1", Text: "do it", Note: "n", Model: "m", Effort: "high", Crew: []string{"scribe"}, Member: "scribe",
		Title: "Nightly sweep", URL: "https://github.com/acme/widgets/issues/9", Issues: []string{"https://github.com/acme/widgets/issues/9"},
		ChatMessage: "m42", Autopilot: true, Scout: true, Resources: []string{"phone"}, Reason: "why",
		ByFleet: "work", Via: "admiralbot", RoutineKey: "routine:r1", CommitmentKey: "commitment:c1", QuietGate: true, Unattended: true,
		TriggerID: "trg-1", WorkerLaunched: true, FromEvent: true, Restricted: standing.Investigate,
		EventText: "the event", Template: "run it", EventURL: "https://github.com/acme/widgets/pull/7",
	}
	raw, err := marshalHeld(want)
	if err != nil {
		t.Fatalf("marshalHeld: %v", err)
	}
	got, err := unmarshalHeld(raw)
	if err != nil {
		t.Fatalf("unmarshalHeld(%s): %v", raw, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip lost fields:\n got %+v\nwant %+v", got, want)
	}
}
