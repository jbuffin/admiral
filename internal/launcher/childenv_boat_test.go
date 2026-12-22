package launcher_test

import (
	"maps"
	"slices"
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

// env -u is exact, so a name cleared in another spelling would take the boat's own variable on Windows.
func TestACrewBoatClearsTheShipDocksVariablesMatchedInAnyCaseOnWindows(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			r, ops := newPaneRig(t)
			r.ops.options["harness"] = "codex"
			docks := r.l.Config().Fleets[0].Harnesses
			for i := range docks {
				docks[i].Env = maps.Clone(docks[i].Env)
				switch docks[i].Name {
				case "codex":
					docks[i].Env["Set_By_Both"] = "ship"
					docks[i].Env["Admiral_Crew_Dir"] = "ship"
					docks[i].Env["Admiral_Ship"] = "ship"
				case "claude":
					docks[i].Env["SET_BY_BOTH"] = "boat"
				}
			}
			t.Cleanup(childenv.SetGOOS(goos))
			req := r.boat("claude")
			req.Autopilot = false
			if err := r.l.LaunchCrew(req); err != nil {
				t.Fatalf("LaunchCrew: %v", err)
			}
			for _, name := range []string{"Set_By_Both", "Admiral_Crew_Dir", "Admiral_Ship"} {
				if cleared := slices.Contains(ops.spec.Command, name); cleared != (goos != "windows") {
					t.Errorf("%s cleared = %v on %s", name, cleared, goos)
				}
			}
		})
	}
}
