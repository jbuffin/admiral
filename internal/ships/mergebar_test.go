// No merge path merges a pull request while a check on its head is failing or still running.
package ships

import (
	"context"
	"net/http"
	"testing"

	"github.com/jbuffin/admiral/internal/moor"
)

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
