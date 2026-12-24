// The pane option the hooks keep for a lead whose last crew boat went idle.
package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

// leadAndBoat is a real tmux session with a lead pane waiting on one crew boat.
type leadAndBoat struct {
	tmux, sock, lead, boat string
}

func newLeadAndBoat(t *testing.T) *leadAndBoat {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	dir := tmuxtest.Dir(t, "hs")
	r := &leadAndBoat{tmux: tmux, sock: filepath.Join(dir, "tmux.sock")}
	t.Cleanup(func() { _ = exec.Command(r.tmux, "-S", r.sock, "kill-server").Run() })
	r.lead = r.run(t, "-f", os.DevNull, "new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "alpha", "cat")
	r.boat = r.run(t, "new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "=alpha:", "cat")
	r.run(t, "set-option", "-w", "-t", r.boat, sessionhost.Prefix+"crew-name", "mate")
	for _, name := range []string{"ADMIRAL_PANE", "TMUX", "ADMIRAL_CHAT_HARNESS", "ADMIRAL_CHAT_FLEET"} {
		t.Setenv(name, "")
	}
	t.Setenv("ADMIRAL_HOME", t.TempDir())
	testexe.SetHome(t, t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv(sessionhost.SessionHostEnv, "tmux:"+tmux+":"+r.sock)
	return r
}

func (r *leadAndBoat) run(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command(r.tmux, append([]string{"-S", r.sock}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *leadAndBoat) option(t *testing.T, pane, name string) string {
	t.Helper()
	return r.run(t, "show-options", "-pqv", "-t", pane, name)
}

// hook runs one hook as the harness in pane does.
func (r *leadAndBoat) hook(t *testing.T, pane, event, payload string) {
	t.Helper()
	t.Setenv("TMUX_PANE", pane)
	var out, errOut bytes.Buffer
	if err := Hook([]string{event}, IO{In: strings.NewReader(payload), Out: &out, Err: &errOut}); err != nil {
		t.Fatalf("hook %s = %v\n%s", event, err, errOut.String())
	}
}

const crewlessStop = `{"hook_event_name":"Stop","background_tasks":[],"session_crons":[]}`

func TestTheLastCrewBoatGoingIdleMarksTheLeadPane(t *testing.T) {
	r := newLeadAndBoat(t)
	r.run(t, "set-option", "-p", "-t", r.lead, sessionhost.CrewHeldOption, "1")

	r.hook(t, r.boat, "Stop", crewlessStop)

	if got := r.option(t, r.lead, sessionhost.StateOption); got != "needs_you" {
		t.Fatalf("the lead's state = %q, want needs_you: the boat's Stop did not flag it", got)
	}
	if got := r.option(t, r.lead, sessionhost.CrewDoneOption); got == "" {
		t.Errorf("the lead pane has no %s, want it marked", sessionhost.CrewDoneOption)
	}
}

func TestTheLeadsNextStateWriteClearsItsCrewDoneMark(t *testing.T) {
	for _, c := range []struct{ event, payload, state string }{
		{"UserPromptSubmit", `{"prompt":"go"}`, "working"},
		{"Stop", crewlessStop, "needs_you"},
	} {
		t.Run(c.event, func(t *testing.T) {
			r := newLeadAndBoat(t)
			r.run(t, "set-option", "-p", "-t", r.lead, sessionhost.CrewDoneOption, "1")

			r.hook(t, r.lead, c.event, c.payload)

			if got := r.option(t, r.lead, sessionhost.StateOption); got != c.state {
				t.Fatalf("the lead's state = %q, want %q", got, c.state)
			}
			if got := r.option(t, r.lead, sessionhost.CrewDoneOption); got != "" {
				t.Errorf("%s = %q after %s, want it cleared", sessionhost.CrewDoneOption, got, c.event)
			}
		})
	}
}
