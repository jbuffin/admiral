package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// recordingTmux writes a tmux into dir that records each call and then runs the real one.
func recordingTmux(t *testing.T, dir, real string) (string, func() string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bin, log := filepath.Join(dir, "tmux"), filepath.Join(dir, "calls")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$*\" >> '"+log+"'\nexec '"+real+"' \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, func() string {
		b, _ := os.ReadFile(log)
		return string(b)
	}
}

func TestCrewLaunchRunsTheTmuxOfThePanesLocatorNotTheFirstOnPath(t *testing.T) {
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	real, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home := tmuxtest.Dir(t, "cl")
	sock := filepath.Join(home, "tmux.sock")
	harness := filepath.Join(home, "claude")
	if err := os.WriteFile(harness, []byte("#!/bin/sh\nexec cat\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := `{"version":1,"fleets":{"work":{"name":"Work","claude":{"executable":"` + harness + `"}}}}`
	if err := os.WriteFile(filepath.Join(home, config.FileName), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := sessionhost.SessionSpec{Name: "alpha", Dir: home, Argv: []string{"cat"}, Anchor: true,
		Options: [][2]string{{"name", "alpha"}, {"fleet", "work"}, {"harness", "claude"}, {"dir", home}}}
	if err := sessionhost.NewServer(real, sock).StartSession(spec); err != nil {
		t.Fatal(err)
	}
	named, namedCalls := recordingTmux(t, filepath.Join(home, "host"), real)
	first, firstCalls := recordingTmux(t, filepath.Join(home, "first"), real)
	t.Setenv("PATH", filepath.Dir(first)+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ADMIRAL_HOME", home)
	t.Setenv("ADMIRAL_SHIP", "alpha")
	for _, name := range []string{"ADMIRAL_REPORT", "ADMIRAL_AUTOPILOT", launcher.ScoutEnv, "TMUX", "TMUX_PANE"} {
		t.Setenv(name, "")
	}
	t.Setenv("ADMIRAL_SESSION_HOST", "tmux:"+named+":"+sock)
	var out, errOut bytes.Buffer

	err = Crew([]string{"launch", "--name", "mate", "--dir", home, "--", "hello"}, IO{Out: &out, Err: &errOut})

	if err != nil {
		t.Fatalf("crew launch = %v\n%s", err, errOut.String())
	}
	if got := firstCalls(); got != "" {
		t.Errorf("the tmux first on PATH ran: %q", got)
	}
	// The boat's own locator is the binary its hooks will run.
	if got, want := namedCalls(), "ADMIRAL_SESSION_HOST=tmux:"+named+":"+sock; !strings.Contains(got, want) {
		t.Errorf("the locator's tmux was called with %q, want a call holding %q", got, want)
	}
}
