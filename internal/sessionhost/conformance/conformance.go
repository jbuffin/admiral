// Package conformance is the suite every SessionHost implementation must pass; this file holds Run and its Model tier's rig.
package conformance

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Subject is one fresh host on its own home, not yet running: the suite connects it with Run.
type Subject struct {
	Host sessionhost.SessionHost
	// Crash ends the process behind the host (tmux: kill-server), so the host loses its connection.
	Crash func()

	// The rest is for a host with more than one server: a case skips when what it needs is nil.

	// Fleets are the fleets the host starts sessions in, at least two, none running yet.
	Fleets []string
	// Ops is the host's Ops on its own, with no Run.
	Ops func() sessionhost.Ops
	// Plant starts a session on the fleet's running server behind the host's back.
	Plant func(fleet, name string)
	// CrashFleet ends the fleet's server.
	CrashFleet func(fleet string)
	// Stranger runs a server that is not one of the host's, holding a session of that name; option reads the session's @admiral- option off it.
	Stranger func(t *testing.T, name string) (socket string, option func(string) string)
	// Hold, called before Run, keeps the host from reconnecting to a lost station.
	Hold func()
	// CutRows, called before Run, stops the host's timed reads; cut then cuts the next n rows of a session that
	// the fleet's server answers with, and left counts those still to cut.
	CutRows func() (cut func(fleet, session string, n int) (left func() int))
	// OwnWindowSize reads the window-size set on the pane's window itself, "" for none, and SetOwnWindowSize sets it;
	// only the backend can, and RestoreSize must leave it as it found it.
	OwnWindowSize    func(t *testing.T, pane sessionhost.PaneID) string
	SetOwnWindowSize func(t *testing.T, pane sessionhost.PaneID, value string)
	// SelectWindow makes the pane's window current, as the engineer's own terminal does.
	SelectWindow func(t *testing.T, pane sessionhost.PaneID)
	// DropViewers cuts the connection the host's Views of the pane's session share, with no goodbye and the server up.
	DropViewers func(t *testing.T, pane sessionhost.PaneID)
	// NoFocusReports says why the backend cannot tell which panes want focus reports, "" if it can.
	NoFocusReports string
}

// Factory makes a Subject for one test and cleans it up with t.Cleanup.
type Factory func(t *testing.T) Subject

// deadline is the one clock of a test: every wait ends by it.
const deadline = 30 * time.Second

// needTmux skips under -short and without tmux, like the copy in the sessionhost tests; PR CI runs -short and has no tmux.
func needTmux(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Fatal("tmux is required:", err)
	}
}

// Run is every tier: the Model's, then the Terminal's.
func Run(t *testing.T, factory Factory) {
	needTmux(t)
	bot := buildPaneBot(t)
	for _, tier := range []struct {
		name string
		run  func(*testing.T, Factory, string)
	}{{"options", options}, {"events", events}, {"lifecycle", lifecycle}, {"errors", errorCases}, {"routing", routing}, {"ops", ops}, {"panes", panes}, {"terminal", terminal}} {
		t.Run(tier.name, func(t *testing.T) { tier.run(t, factory, bot) })
	}
}

// buildPaneBot builds the pane program once for the run.
func buildPaneBot(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	out := filepath.Join(t.TempDir(), "panebot")
	if runtime.GOOS == "windows" {
		out += ".exe"
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		goBin = filepath.Join(runtime.GOROOT(), "bin", "go")
	}
	cmd := exec.Command(goBin, "build", "-o", out, "./internal/panebot")
	cmd.Dir = filepath.Dir(file)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the pane program: %v\n%s", err, b)
	}
	return out
}

// sub runs one case in parallel with its own rig.
func sub(t *testing.T, name string, factory Factory, bot string, body func(*testing.T, *rig)) {
	t.Run(name, func(t *testing.T) {
		t.Parallel()
		body(t, newRig(t, factory, bot))
	})
}
