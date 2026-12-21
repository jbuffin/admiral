// A ship whose own turn ended while a crew boat needs the engineer stays needs_you, not standing_by.
package ships

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/state"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

func TestAStoppedShipWithACrewBoatThatNeedsYouStaysNeedsYou(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	sock := filepath.Join(tmuxtest.Dir(t, "cn"), "tmux.sock")
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(tmux, append([]string{"-S", sock}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %v\n%s", args, err, out)
		}
	}
	run("new-session", "-d", "-s", "lead", "sleep", "300")
	run("set-option", "-t", "=lead:", "@admiral-name", "Lead")
	run("set-option", "-p", "-t", "=lead:", "@admiral-state", "needs_you")
	run("set-option", "-p", "-t", "=lead:", "@admiral-reason", "stop")
	run("new-window", "-t", "=lead:", "-n", "mate", "sleep", "300")
	run("set-option", "-w", "-t", "=lead:mate", "@admiral-crew-name", "mate")
	run("set-option", "-w", "-t", "=lead:mate", "@admiral-harness", "claude")
	run("set-option", "-p", "-t", "=lead:mate", "@admiral-state", "needs_you")

	h := newTestHost(tmux, sock)
	ctx := tmuxtest.Go(t, h.Run)
	select {
	case <-h.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the host never read the sessions")
	}
	if err := h.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{Host: h, State: st, Hub: server.NewHub()}
	sessions := s.sessions()
	if len(sessions) != 1 || len(sessions[0].Crew) != 1 {
		t.Fatalf("sessions = %+v, want the lead with one crew boat", sessions)
	}
	if got := s.ship(sessions[0]); got.Status != StatusNeedsYou {
		t.Errorf("lead status = %q (reason %q), want needs_you while its crew boat needs the engineer", got.Status, got.Reason)
	}
}
