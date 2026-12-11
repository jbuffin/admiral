package launcher

import (
	"errors"
	"os/exec"
	"testing"
)

func TestLaunchCrewRefusesANameTwoWindowsClaim(t *testing.T) {
	t.Parallel()
	r := newCrewDirRig(t, nil)
	ship := r.launch(t)
	r.recorded(t, "claude")
	boat := CrewRequest{Session: ship.Session, Name: "scribe", Harness: "codex", Dir: r.work, Prompt: "go"}
	if err := r.l.LaunchCrew(boat); err != nil {
		t.Fatalf("LaunchCrew: %v", err)
	}
	tmux := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(r.l.Tmux, append([]string{"-S", r.l.Socket}, args...)...).Output()
		if err != nil {
			t.Fatalf("tmux %v: %v", args, err)
		}
		return string(out)
	}
	// A boat can rewrite its own name, which leaves neither window listed in the ship's crew.
	win := tmux("new-window", "-d", "-P", "-F", "#{window_id}", "-t", "="+ship.Session+":", "sleep 300")
	tmux("set-option", "-w", "-t", win[:len(win)-1], "@admiral-crew-name", "scribe")

	if err := r.l.LaunchCrew(boat); !errors.Is(err, ErrCrewNameTaken) {
		t.Errorf("LaunchCrew with a clashed name = %v, want ErrCrewNameTaken", err)
	}
}
