package launcher_test

import (
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
)

// The boat's Env is laid over the ship's session, so a name left in it reaches the boat.
func TestACrewBoatIsNotGivenAdmiralsVariablesWhateverTheirCaseOnWindows(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			r, ops := newPaneRig(t)
			for _, dock := range r.l.Config().Fleets[0].Harnesses {
				dock.Env["admiral_autopilot"] = "dock"
				dock.Env["ADMIRAL_LOW_STAKES"] = "dock"
				dock.Env["Admiral_Crew_Dir"] = "dock"
			}
			t.Cleanup(childenv.SetGOOS(goos))
			req := r.boat("claude")
			req.Autopilot = false
			if err := r.l.LaunchCrew(req); err != nil {
				t.Fatalf("LaunchCrew: %v", err)
			}
			if v, ok := ops.spec.Env["ADMIRAL_LOW_STAKES"]; ok {
				t.Errorf("ADMIRAL_LOW_STAKES = %q survives", v)
			}
			for _, name := range []string{"admiral_autopilot", "Admiral_Crew_Dir"} {
				if _, kept := ops.spec.Env[name]; kept != (goos != "windows") {
					t.Errorf("%s kept = %v on %s", name, kept, goos)
				}
			}
		})
	}
}
