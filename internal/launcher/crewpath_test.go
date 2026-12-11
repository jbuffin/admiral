package launcher

import "testing"

// A crew boat's hooks find binaries in the order the ship's dock gives: the home's bin first, tmux's directory last.
func TestCrewBoatGetsTheShipsClientPath(t *testing.T) {
	t.Parallel()
	r := newCrewDirRig(t, nil)
	ship := r.launch(t)
	r.recorded(t, "claude")
	if err := r.l.LaunchCrew(CrewRequest{Session: ship.Session, Name: "boat", Harness: "codex", Dir: r.work, Prompt: "go"}); err != nil {
		t.Fatalf("LaunchCrew: %v", err)
	}
	want := r.l.shipEnv(r.l.Config().Fleets[0].Harnesses[1])["PATH"]
	if got := r.recorded(t, "codex")["PATH"]; got != want {
		t.Errorf("the boat's PATH = %q, want %q", got, want)
	}
}
