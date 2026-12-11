// No merge path merges a pull request while a check on its head is failing or still running, nor a head it did not check.
package ships

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/moor"
)

func TestMergePinsTheHeadItCheckedAndMergesNothingOnceAPushMovesIt(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{method: "squash", pushAfterRead: map[string]string{prSeven: "pushed"}}
	g.set(prSeven, ownAt("checked"))
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	session := f.moor(t, "Nelson", "work", prSeven)

	rec := serveWithToken(guardedMux(f.s), "POST", "/api/ships/"+session+"/merge", `{}`, "fake-token-merge")

	if rec.Code != http.StatusBadGateway {
		t.Errorf("merge = %d %s, want 502 with GitHub's refusal", rec.Code, rec.Body)
	}
	if !slices.Equal(g.pinned, []string{"checked"}) {
		t.Errorf("heads merges were pinned to = %q, want the one the read checked", g.pinned)
	}
	wantMerges(t, g)
}

func TestMergeRefusesAStackWhoseLayerGotANewHeadSinceItWasChecked(t *testing.T) {
	t.Parallel()
	seven, nine := layerURL(7), layerURL(9)
	g := &pollGitHub{method: "squash", detail: stackedDetails(2), pushAfterRead: map[string]string{seven: "pushed"}}
	g.set(seven, ownAt("checked-seven"))
	g.set(nine, ownAt("checked-nine"))
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	session := f.moor(t, "Nelson", "work", seven, nine)

	rec := serveWithToken(guardedMux(f.s), "POST", "/api/ships/"+session+"/merge", `{}`, "fake-token-merge")

	if rec.Code != http.StatusConflict {
		t.Errorf("merge = %d %s, want 409", rec.Code, rec.Body)
	}
	wantMerges(t, g)
}

func withChecks(checks, mergeState string) moor.Status {
	st := ownStatus()
	st.Checks, st.MergeState = checks, mergeState
	return st
}

func TestAutoMergeHoldsAPRWhoseChecksAreNotPassedAndLandsItOnceTheyAre(t *testing.T) {
	t.Parallel()
	for name, held := range map[string]moor.Status{
		"an optional check failing":       withChecks("FAILURE", "UNSTABLE"),
		"an optional check still running": withChecks("PENDING", "UNSTABLE"),
		"a check running on a clean PR":   withChecks("PENDING", "CLEAN"),
	} {
		t.Run(name, func(t *testing.T) {
			f, g, control := autoRig(t, nil)
			g.set(prSeven, held)
			f.moorAuto(t, "Nelson", "work", prSeven)

			pollAndAwaitControl(t, f, control)
			if got := g.mergeLog(); len(got) != 0 {
				t.Fatalf("merges while the checks have not passed = %q, want none", got)
			}

			g.set(prSeven, ownStatus())
			f.s.PollMoored(context.Background())
			f.s.landings.Wait()

			wantMerges(t, g, "pr "+prSeven+" squash")
		})
	}
}

func TestMergeRefusesAPRWhoseChecksAreNotPassed(t *testing.T) {
	t.Parallel()
	for name, st := range map[string]moor.Status{
		"an optional check failing":       withChecks("FAILURE", "UNSTABLE"),
		"an optional check still running": withChecks("PENDING", "UNSTABLE"),
		"a check running on a clean PR":   withChecks("PENDING", "CLEAN"),
	} {
		t.Run(name, func(t *testing.T) {
			g := &pollGitHub{method: "squash"}
			g.set(prSeven, st)
			f := mooredService(t, map[string]*pollGitHub{"work": g})
			session := f.moor(t, "Nelson", "work", prSeven)

			rec := serveWithToken(guardedMux(f.s), "POST", "/api/ships/"+session+"/merge", `{}`, "fake-token-merge")

			if rec.Code != http.StatusConflict {
				t.Errorf("merge = %d %s, want 409", rec.Code, rec.Body)
			}
			wantMerges(t, g)
		})
	}
}
