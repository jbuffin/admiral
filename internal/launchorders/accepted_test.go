// The station view shows a Codex dock ready for autopilot where the fleet's acceptance counts.
package launchorders_test

import (
	"os"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/riskaccept"
)

// TestMain pins the platform: Linux has no risk lists, so nothing could be accepted on a CI runner.
func TestMain(m *testing.M) {
	autopilotgate.SetPlatform("darwin")
	os.Exit(m.Run())
}

func TestStationViewAutopilotOnCodexFollowsTheFleetsAcceptance(t *testing.T) {
	t.Parallel()
	f := newStationFixture(t)
	f.prove("work", "claude", capabilities.JudgeNoTools, capabilities.JudgeNoNetwork)
	codex := func() stationDock {
		v, _ := f.station()
		return v.fleet(t, "work").dock(t, "codex")
	}

	d := codex()
	msg := strings.ToLower(d.AutopilotReason)
	if d.AutopilotReady == nil || *d.AutopilotReady || !strings.Contains(msg, "work") || !strings.Contains(msg, "codex") ||
		!(strings.Contains(msg, "mac") || strings.Contains(msg, "darwin")) {
		t.Errorf("unaccepted: autopilot_ready %v, reason %q, want false naming fleet work, Codex and the Mac", d.AutopilotReady, d.AutopilotReason)
	}
	if d.NeedsAcceptance == nil || !*d.NeedsAcceptance {
		t.Errorf("unaccepted with an advisor: autopilot_needs_acceptance %v, want true", d.NeedsAcceptance)
	}
	// Claude has no risk list, so its unproven guard is not something to accept.
	v, _ := f.station()
	if c := v.fleet(t, "work").dock(t, "claude"); c.NeedsAcceptance != nil {
		t.Errorf("unproven guard with no risk list: autopilot_needs_acceptance %v, want absent", *c.NeedsAcceptance)
	}

	ids := []string{}
	for _, r := range riskaccept.Risks("codex", "darwin") {
		ids = append(ids, r.ID)
	}
	if _, err := (&riskaccept.Store{Home: f.home}).Accept("work", "codex", "darwin", ids, "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if d := codex(); d.AutopilotReady == nil || !*d.AutopilotReady || d.AutopilotReason != "" {
		t.Errorf("accepted: autopilot_ready %v, reason %q, want true with no reason", d.AutopilotReady, d.AutopilotReason)
	} else if d.NeedsAcceptance != nil {
		t.Errorf("accepted: autopilot_needs_acceptance %v, want absent", *d.NeedsAcceptance)
	}
}

// Accepting would not be enough there, so the sheet must not offer it.
func TestStationViewAutopilotNeedsAcceptanceNotWhereTheAdvisorIsMissingToo(t *testing.T) {
	t.Parallel()
	v, _ := newStationFixture(t).station()
	d := v.fleet(t, "work").dock(t, "codex")
	if d.AutopilotReady == nil || *d.AutopilotReady || d.NeedsAcceptance != nil {
		t.Errorf("unaccepted with no advisor: autopilot_ready %v, autopilot_needs_acceptance %v, want false and absent", d.AutopilotReady, d.NeedsAcceptance)
	}
}
