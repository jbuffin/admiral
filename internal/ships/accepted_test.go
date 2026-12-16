// A launch in autopilot, and a scout, on Codex are admitted on the fleet's accepted risks.
package ships

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/riskaccept"
)

func acceptInHome(t *testing.T, home, fleet, harness string) {
	t.Helper()
	ids := []string{}
	for _, r := range riskaccept.Risks(harness, "darwin") {
		ids = append(ids, r.ID)
	}
	if _, err := (&riskaccept.Store{Home: home}).Accept(fleet, harness, "darwin", ids, "1.0.0"); err != nil {
		t.Fatal(err)
	}
}

func TestAnAcceptedAutopilotLaunchAndScoutOnCodexAreAdmitted(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		scout bool
	}{
		{"autopilot ship", false},
		{"scout", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := guardedHome(t)
			s := scoutService(t, home, 5)
			body := scoutBody(t, "codex", "")
			if !c.scout {
				body = strings.Replace(body, `,"scout":true`, "", 1)
			}

			acceptInHome(t, home, "work", "codex")
			if rec := launchPost(t, s, body); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("accepted = %d %s, want it admitted up to the host that is not ready (503)", rec.Code, rec.Body)
			}
		})
	}
}
