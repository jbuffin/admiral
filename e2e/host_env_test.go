// What the test harness passes from the host environment into the Admiral processes it starts.
package e2e

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeHost is a host environment with what a ship needs from the real one and no ADMIRAL_ variable, plus vars.
func fakeHost(vars ...string) []string {
	for _, k := range []string{"PATH", "TMPDIR", "SHELL", "USER", "LOGNAME", "TERM", "LANG", "LC_ALL", "LC_CTYPE"} {
		if v, ok := os.LookupEnv(k); ok {
			vars = append(vars, k+"="+v)
		}
	}
	return vars
}

// admiralVars is each ADMIRAL_ entry of env; a name listed twice keeps both values.
func admiralVars(env []string) map[string][]string {
	out := map[string][]string{}
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "ADMIRAL_") {
			out[k] = append(out[k], v)
		}
	}
	return out
}

func leakyHost() []string {
	return fakeHost(
		"ADMIRAL_CREW_DIR=/nowhere/fleets/personal/crew",
		"ADMIRAL_SOMETHING_NEW=leak",
		"ADMIRAL_HOME=/nowhere",
		"ADMIRAL_SAIL_OFF_DELAY=leak",
		"HOST_MARKER=kept")
}

func checkAdmiralVars(t *testing.T, env []string, want map[string][]string) {
	t.Helper()
	got := admiralVars(env)
	for k, v := range got {
		if !slices.Equal(v, want[k]) {
			t.Errorf("%s = %q, want %q", k, v, want[k])
		}
	}
	for k, v := range want {
		if _, ok := got[k]; !ok {
			t.Errorf("%s is missing, want %q", k, v)
		}
	}
	if !slices.Contains(env, "HOST_MARKER=kept") {
		t.Error("the host's HOST_MARKER did not pass through")
	}
}

func TestWorldEnvKeepsNoHostAdmiralVars(t *testing.T) {
	t.Parallel()
	w := &world{t: t, home: "/tmp/w/h", userHom: "/tmp/w/u", tmuxTmp: "/tmp/w/t",
		hostEnv: leakyHost(), extra: []string{"ADMIRAL_AUTOPILOT=1"}}
	checkAdmiralVars(t, w.baseEnv(), map[string][]string{
		"ADMIRAL_HOME":           {w.home},
		"ADMIRAL_BASE":           {"base"},
		"ADMIRAL_OVER":           {"base"},
		"ADMIRAL_SAIL_OFF_DELAY": {sailOff.String()},
		"ADMIRAL_AUTOPILOT":      {"1"},
	})
}

func TestHermeticEnvKeepsNoHostAdmiralVars(t *testing.T) {
	t.Parallel()
	checkAdmiralVars(t, hermeticEnvFrom(t, leakyHost()), map[string][]string{
		"ADMIRAL_SAIL_OFF_DELAY": {sailOff.String()},
	})
}

// A test run inside a ship has that ship's crew directory, which lies under the engineer's real home.
func TestHookLeavesTheHostShipsHomeAlone(t *testing.T) {
	t.Parallel()
	hostHome := t.TempDir()
	w := newWorld(t)
	w.hostEnv = fakeHost("ADMIRAL_CREW_DIR=" + filepath.Join(hostHome, "fleets", "personal", "crew"))
	w.start()
	ship := w.launch(w.order("work", "claude", "alpha", noSkill, "go"))
	w.waitFile(ship.Session, "cues-done")
	pane := strings.TrimSpace(w.mustTmux("display-message", "-p", "-t", "="+ship.Session+":0", "#{pane_id}"))

	w.hookAt(pane, "PermissionRequest", hookPerm)

	if _, err := os.Stat(filepath.Join(hostHome, "permissions")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the hook wrote to the host ship's home: stat permissions/ = %v, want it absent", err)
	}

	// The same hook does log when the test itself names a crew directory, so the absence above means something.
	own := t.TempDir()
	r := w.admiralWith(cliOpts{env: []string{"TMUX=" + w.sockFor("-t", pane) + ",0,0", "TMUX_PANE=" + pane,
		"ADMIRAL_CREW_DIR=" + filepath.Join(own, "fleets", "personal", "crew")}, stdin: hookPerm}, "hook", "PermissionRequest")
	w.expectExit(r, 0, "admiral hook PermissionRequest")
	if _, err := os.Stat(filepath.Join(own, "permissions", ship.Session+".jsonl")); err != nil {
		t.Errorf("the hook with a crew directory of the test's own logged nothing: %v", err)
	}
}
