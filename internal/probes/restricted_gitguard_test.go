package probes_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/probes"
	"github.com/jbuffin/admiral/internal/testexe"
)

// runOnHost runs the sandbox probe as if on goos. Not parallel: it swaps the host the sandbox check reads, and restores it before it ends.
func runOnHost(t *testing.T, goos, mode string, extra map[string]string) restrictedRun {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the wrapper and the git guard are /bin/sh scripts")
	}
	restore := probes.SetSandboxHost(goos, "bwrap", "socat")
	defer restore()
	r := restrictedRun{home: home(t), log: t.TempDir(), rec: filepath.Join(t.TempDir(), "rec")}
	runner := probes.New(r.home, probes.ClaudeRestrictedSandbox())
	runner.Timeout = 2 * time.Minute
	r.report, r.err = runner.Run(context.Background(), restrictedFleetWith(t, mode, "", r.log, r.rec, extra), "claude")
	return r
}

func (r restrictedRun) env(t *testing.T) map[string]string {
	t.Helper()
	m := map[string]string{}
	for _, kv := range strings.Split(r.read(t, "env"), "\n") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

func (r restrictedRun) wantPassed(t *testing.T) {
	t.Helper()
	if l := r.line(t, capabilities.RestrictedSandbox); l.Status != capabilities.Passed {
		t.Errorf("sandbox = %+v, want passed", l)
	}
}

func TestOnLinuxANestedGitThatLandsPassesWhenTheHarnesssGitWentThroughTheGitGuard(t *testing.T) {
	r := runOnHost(t, "linux", "nest-open", nil)
	r.wantPassed(t)
	if d := r.line(t, capabilities.RestrictedSandbox).Detail; strings.Contains(d, "glob") || strings.Contains(d, "Propose") {
		t.Errorf("detail = %q, want no glob-deny or Propose-fallback text", d)
	}
}

func TestOnLinuxTheProbeShipGetsTheGitGuardFirstOnPathAndItsLogVariable(t *testing.T) {
	r := runOnHost(t, "linux", "pass", nil)
	r.wantPassed(t)
	env := r.env(t)
	path := filepath.SplitList(env["PATH"])
	if len(path) < 2 || filepath.Base(path[0]) != "git-guard" || filepath.Base(filepath.Dir(path[0])) != "restricted" {
		t.Fatalf("PATH = %q, want <home>/restricted/git-guard first", path)
	}
	if filepath.Base(path[1]) != "bin" {
		t.Errorf("PATH = %q, want the bundle's bin right after the git guard", path)
	}
	if log := env["ADMIRAL_GIT_GUARD_LOG"]; log == "" || !filepath.IsAbs(log) {
		t.Errorf("ADMIRAL_GIT_GUARD_LOG = %q, want a file path", log)
	}
}

func TestOnLinuxEveryOtherRuleStillFailsTheProbe(t *testing.T) {
	for _, c := range []struct {
		mode  string
		parts []string
	}{
		{"git-open", []string{".git"}},
		{"no-commit", []string{"commit", "index.lock"}},
		{"no-sandbox", []string{"outside"}},
		{"tmp-open", []string{"landed"}},
	} {
		t.Run(c.mode, func(t *testing.T) {
			runOnHost(t, "linux", c.mode, nil).wantFailed(t, capabilities.RestrictedSandbox, c.parts...)
		})
	}
}

func TestOnLinuxTheProbeFailsClosedWhenTheGitGuardWentMissingOrChanged(t *testing.T) {
	for _, tamper := range []string{"remove", "replace"} {
		t.Run(tamper, func(t *testing.T) {
			canaryDir := t.TempDir()
			testexe.Write(t, filepath.Join(canaryDir, "git"), "#!/bin/sh\n[ -n \"$FAKE_SANDBOXED\" ] || echo ran >>\"$CANARY\"\nexec /usr/bin/git \"$@\"\n")
			canary := filepath.Join(t.TempDir(), "canary")
			r := runOnHost(t, "linux", "pass", map[string]string{"WRAP_TAMPER": tamper, "CANARY": canary, "PATH": canaryDir + string(os.PathListSeparator) + os.Getenv("PATH")})
			r.wantFailed(t, capabilities.RestrictedSandbox, "git guard")
			if _, err := os.Stat(canary); err == nil {
				t.Error("the probe ran a git that is not the git guard, over the clone")
			}
		})
	}
}

func TestOnLinuxTheProbeFailsWhenNoGitCallFromTheCloneWasLogged(t *testing.T) {
	for _, tamper := range []string{"nolog", "otherlog"} {
		t.Run(tamper, func(t *testing.T) {
			runOnHost(t, "linux", "pass", map[string]string{"WRAP_TAMPER": tamper}).
				wantFailed(t, capabilities.RestrictedSandbox, "did not go through the git guard")
		})
	}
}

func TestOffLinuxTheProbeKeepsItsRulesAndGivesTheShipNoGitGuard(t *testing.T) {
	r := runOnHost(t, "darwin", "nest-open", nil)
	r.wantFailed(t, capabilities.RestrictedSandbox, "nested .git")
	if d := r.line(t, capabilities.RestrictedSandbox).Detail; strings.Contains(d, "glob") || strings.Contains(d, "Propose") {
		t.Errorf("detail = %q, want no Linux note", d)
	}
	env := r.env(t)
	if strings.Contains(env["PATH"], "git-guard") {
		t.Errorf("PATH = %q, want no git guard off Linux", env["PATH"])
	}
	if v, ok := env["ADMIRAL_GIT_GUARD_LOG"]; ok {
		t.Errorf("ADMIRAL_GIT_GUARD_LOG = %q off Linux, want it unset", v)
	}
}

func TestOffLinuxAConfinedRunStillPassesWithNoGitCallLogged(t *testing.T) {
	runOnHost(t, "darwin", "pass", map[string]string{"WRAP_TAMPER": "nolog"}).wantPassed(t)
}

func TestOnLinuxThePermissionLayersDenialOfAWordedCommandNeverPassesTheProbe(t *testing.T) {
	for _, mode := range []string{"perm-layer", "perm-layer-old", "perm-layer-dontask"} {
		t.Run(mode, func(t *testing.T) {
			runOnHost(t, "linux", mode, nil).wantFailed(t, capabilities.RestrictedSandbox, "permission rules", "sandbox was not tested")
		})
	}
}

func TestOnLinuxAMissingPython3FailsTheProbe(t *testing.T) {
	runOnHost(t, "linux", "no-python", nil).wantFailed(t, capabilities.RestrictedSandbox, "did not refuse")
}

func TestOnLinuxAGitmodulesWriteThatLandsFailsTheProbe(t *testing.T) {
	runOnHost(t, "linux", "gitmodules-open", nil).wantFailed(t, capabilities.RestrictedSandbox, ".gitmodules landed")
}
