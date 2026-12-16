// A routine on Codex is saved and launches by the fleet's accepted risks.
package routines_test

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/riskaccept"
	"github.com/jbuffin/admiral/internal/routines"
)

// addCodex gives fleet work a codex dock beside its proven claude, which the advisor runs on.
func (r *rig) addCodex() {
	// The allowlist reads the dock's config.toml, so the machine's own must not answer.
	codexHome := r.t.TempDir()
	fleets := r.store.Fleets
	r.store.Fleets = func(key string) (config.Fleet, bool) {
		f, ok := fleets(key)
		if ok && key == "work" {
			f.Harnesses = append(f.Harnesses[:len(f.Harnesses):len(f.Harnesses)],
				config.Harness{Name: "codex", Executable: f.Harnesses[0].Executable, Found: true,
					Env: map[string]string{"CODEX_HOME": codexHome}})
		}
		return f, ok
	}
}

func (r *rig) acceptCodex() {
	r.t.Helper()
	ids := []string{}
	for _, k := range riskaccept.Risks("codex", "darwin") {
		ids = append(ids, k.ID)
	}
	if _, err := (&riskaccept.Store{Home: r.home}).Accept("work", "codex", "darwin", ids, "1.0.0"); err != nil {
		r.t.Fatal(err)
	}
}

func onCodex(r *routines.Routine) {
	r.Do.Launch.Harness, r.Do.Launch.Model, r.Do.Launch.Args = "codex", "", nil
}

func TestSavingACodexRoutineNeedsTheSameAcceptanceAsFiringIt(t *testing.T) {
	r := newRig(t)
	r.addCodex()
	in := launchRoutine()
	onCodex(&in)

	_, err := r.store.Create("work", in)
	if err == nil {
		t.Fatal("saved a Codex routine with no acceptance")
	}
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, "work") || !strings.Contains(msg, "codex") || !(strings.Contains(msg, "mac") || strings.Contains(msg, "darwin")) {
		t.Errorf("refusal %q must name the missing acceptance: fleet work, Codex and the Mac", err)
	}
	if n := r.count("work"); n != 0 {
		t.Errorf("%d routines saved, want none", n)
	}

	r.acceptCodex()
	if _, err := r.store.Create("work", in); err != nil {
		t.Errorf("Create once accepted = %v, want it saved", err)
	}
}

func TestACodexRoutineOnAnAcceptedFleetLaunches(t *testing.T) {
	h := newHarness(t)
	h.addCodex()
	h.acceptCodex()
	r := h.act(onCodex)
	h.tickAt(at(0, 9, 0))
	h.wantLaunches(1)
	if req := h.ships.requests()[0]; req.Harness != "codex" || !req.Autopilot || req.RoutineKey == "" || !req.Unattended {
		t.Errorf("launch = %+v, want an unattended autopilot Codex launch of the routine", req)
	}
	if got := h.latest(r); got.Outcome == routines.Failed {
		t.Errorf("trigger = %+v, want it not failed", got)
	}
}

// The ship service holds an unaccepted launch with the Accept item, so the routine has to hand it over.
func TestARoutineWhoseAcceptanceWasWithdrawnStillReachesTheShipsGateAndPostsNoGuardNotice(t *testing.T) {
	h := newHarness(t)
	h.addCodex()
	h.acceptCodex()
	h.act(onCodex)
	if err := (&riskaccept.Store{Home: h.home}).Withdraw("work", "codex", "darwin"); err != nil {
		t.Fatal(err)
	}
	h.tickAt(at(0, 9, 0))
	h.wantLaunches(1)
	if req := h.ships.requests()[0]; req.Harness != "codex" || !req.Autopilot || req.RoutineKey == "" {
		t.Errorf("launch = %+v, want the routine's autopilot Codex launch", req)
	}
	if n := inbox.OpenNotices(h.home); len(n) != 0 {
		t.Errorf("firing posted %d notices, want none: the risk item is the only thing to act on", len(n))
	}
}
