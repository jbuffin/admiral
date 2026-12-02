package launcher

import (
	"os/exec"
	"slices"
	"testing"
)

const (
	fleetSays  = "fleet-says-otherwise"
	serverSays = "tmux-server-says-otherwise"
)

func TestAdmiralOwnedEnvIsAlwaysUnset(t *testing.T) {
	t.Parallel()
	poisoned := map[string]string{}
	for _, k := range ownedEnv {
		poisoned[k] = fleetSays
	}
	p := newPinRig(t, poisoned)
	member(t, p.builtIn(), "scout", "scribe", "", "Built-in scout.")

	if _, err := p.l.Launch(p.justRequest()); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	p.recorded(t, "claude")

	// The tmux server now runs, and its global environment is what a new session inherits.
	for _, k := range ownedEnv {
		if out, err := exec.Command(p.l.Tmux, "-S", p.l.Socket, "set-environment", "-g", k, serverSays).CombinedOutput(); err != nil {
			t.Fatalf("set-environment -g %s: %v\n%s", k, err, out)
		}
	}
	if _, err := p.l.Launch(p.justRequest()); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	plain := p.recorded(t, "claude")
	for _, k := range ownedEnv {
		v, ok := plain[k]
		switch {
		case k == SearchRootsEnv || k == CloneRootEnv:
			if v == fleetSays || v == serverSays {
				t.Errorf("a plain launch has %s=%q from outside, want its fleet's own", k, v)
			}
		case ok:
			t.Errorf("a plain launch has %s=%q, want it unset", k, v)
		}
	}

	req := p.scoutRequest(p.work)
	req.Skill, req.Crew, req.Context = Skill{Kind: "commodore"}, []string{"scout"}, "what the ship was told before"
	if _, err := p.l.Launch(req); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	env := p.recorded(t, "claude")
	for _, k := range []string{"ADMIRAL_AUTOPILOT", "ADMIRAL_LOW_STAKES", "ADMIRAL_RUN_CREW", "ADMIRAL_CONTEXT", ScoutEnv} {
		if v, ok := env[k]; !ok || v == fleetSays || v == serverSays {
			t.Errorf("a full launch has %s=%q (set: %v), want the launch's own value", k, v, ok)
		}
	}
	for _, k := range ownedEnv {
		if v := env[k]; v == fleetSays || v == serverSays {
			t.Errorf("a full launch has %s=%q from outside, want it unset or the launch's own", k, v)
		}
	}
}

func TestEveryNameALaunchSetsIsOwned(t *testing.T) {
	t.Parallel()
	req := Request{Autopilot: true, Scout: true, Dir: t.TempDir(), Context: "told before"}
	ours, err := ownedEnvFor(req, "/run/crew", map[string]string{"ADMIRAL_CONTEXT": "/ctx.md"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ours) == 0 {
		t.Fatal("a full request sets no owned name")
	}
	for k := range ours {
		if !slices.Contains(ownedEnv, k) {
			t.Errorf("a launch sets %s, which is not in ownedEnv, so a fleet's or the server's value would survive an unset", k)
		}
	}
}
