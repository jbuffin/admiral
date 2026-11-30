package launcher

import (
	"testing"
)

// admiralOwned is every name Launch owns: a launch sets the ones it needs and unsets the rest, whatever the fleet says.
var admiralOwned = []string{
	"ADMIRAL_AUTOPILOT", "ADMIRAL_LOW_STAKES", "ADMIRAL_AUTO_MERGE", "ADMIRAL_PORT", "ADMIRAL_CHAT_FLEET",
	"ADMIRAL_CHAT_HARNESS", "ADMIRAL_PROBE_NONCE", "ADMIRAL_PROBE_DIR", "ADMIRAL_RUN_CREW", "ADMIRAL_CONTEXT", ScoutEnv,
}

func TestAdmiralOwnedEnvIsAlwaysUnset(t *testing.T) {
	t.Parallel()
	poisoned := map[string]string{}
	for _, k := range admiralOwned {
		poisoned[k] = "fleet-says-otherwise"
	}
	p := newPinRig(t, poisoned)
	member(t, p.builtIn(), "scout", "scribe", "", "Built-in scout.")

	if _, err := p.l.Launch(p.justRequest()); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	for k, v := range p.recorded(t, "claude") {
		if v == "fleet-says-otherwise" {
			t.Errorf("a plain launch has %s=%q from the fleet, want it unset", k, v)
		}
	}

	req := p.scoutRequest(p.work)
	req.Skill, req.Crew, req.Context = Skill{Kind: "commodore"}, []string{"scout"}, "what the ship was told before"
	if _, err := p.l.Launch(req); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	env := p.recorded(t, "claude")
	for _, k := range []string{"ADMIRAL_AUTOPILOT", "ADMIRAL_LOW_STAKES", "ADMIRAL_RUN_CREW", "ADMIRAL_CONTEXT", ScoutEnv} {
		if v, ok := env[k]; !ok || v == "fleet-says-otherwise" {
			t.Errorf("a full launch has %s=%q (set: %v), want the launch's own value", k, v, ok)
		}
	}
	for _, k := range admiralOwned {
		if env[k] == "fleet-says-otherwise" {
			t.Errorf("a full launch has %s from the fleet, want it unset or Admiral's own", k)
		}
	}
}
