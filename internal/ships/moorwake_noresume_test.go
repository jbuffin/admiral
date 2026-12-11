// What a poll decides for a moored ship with no resume text, seen without a terminal host.
package ships

import (
	"context"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
)

// noResumeAged moors a ship with no resume text, a half hour ago.
func (f *mooredFixture) noResumeAged(t *testing.T, name string, prs ...string) {
	t.Helper()
	f.moorAged(t, name, "work", prs...)
	recs := f.records(t)
	for _, rec := range recs {
		if rec.Name == name {
			rec.Resume = ""
			if err := moor.Write(f.home, rec); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestAReviewAFailingCheckAndBehindBaseDoNotMakeAShipWithNoResumeTextDue(t *testing.T) {
	t.Parallel()
	st := reviewed()
	st.Head, st.Mergeable, st.MergeState, st.StrictBase = "h1", "MERGEABLE", "BEHIND", true
	st.Contexts = []moor.CheckContext{{Kind: "CheckRun", Name: "ci", State: "FAILURE", AppSlug: "github-actions", HasWorkflowRun: true}}
	g := &pollGitHub{}
	g.set(prSeven, st)
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	f.noResumeAged(t, "Nelson", prSeven)

	f.s.PollMoored(context.Background())

	seen := f.wakeState(t, "Nelson").PRs[prSeven].Seen
	if seen["check:h1:ci"].IsZero() || seen["behind"].IsZero() {
		t.Fatalf("first-seen times = %v, want the check and the behind base kept", seen)
	}
	long := time.Now().Add(-20 * time.Minute).UTC().Truncate(time.Second)
	if err := moor.WriteWake(f.home, "Nelson", moor.WakeState{PRs: map[string]moor.PRWake{
		prSeven: {Seen: map[string]time.Time{"check:h1:ci": long, "behind": long}}}}); err != nil {
		t.Fatal(err)
	}

	f.s.PollMoored(context.Background())

	if sh, _ := f.ship(t, "Nelson"); sh.Waiting != "" || sh.Fix != nil {
		t.Errorf("waiting = %q, fix = %+v, want no round due and no Fix", sh.Waiting, sh.Fix)
	}
}

func TestAStrangersCommentOnAShipWithNoResumeTextIsNotProposed(t *testing.T) {
	t.Parallel()
	st := conflicting()
	st.Comments = []moor.Comment{{ID: "C1", Author: moor.Actor{Type: "User", Login: "stranger"}, Body: "rename it",
		CreatedAt: time.Now().Add(-15 * time.Minute).UTC().Truncate(time.Second), URL: prSeven + "#issuecomment-1"}}
	other := st
	other.Mergeable = "MERGEABLE"
	g := &pollGitHub{}
	g.set(prSeven, st)
	g.set(prNine, other)
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	f.noResumeAged(t, "Nelson", prSeven)
	f.moorAged(t, "Hood", "work", prNine)

	f.s.PollMoored(context.Background())

	if f.wakeState(t, "Nelson").PRs[prSeven].Seen["conflict"].IsZero() {
		t.Error("the conflict was not seen on the ship with no resume text")
	}
	got := proposals(t, f.home)
	if len(got) != 1 {
		t.Fatalf("proposals = %v, want only the one for the ship that has resume text", got)
	}
	for _, p := range got {
		if p.Proposal.Ship != "Hood" {
			t.Errorf("proposal is for %q, want Hood", p.Proposal.Ship)
		}
	}
}
