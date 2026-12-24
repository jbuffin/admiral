package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestDoctorWarnsWithoutBwrapOnLinuxAndStillSucceeds(t *testing.T) {
	tempHome(t)
	for _, c := range []struct {
		name, goos string
		onPath     []string
		want       string
	}{
		{"linux without bwrap", "linux", []string{"socat"}, "warning: bwrap"},
		{"linux without socat", "linux", []string{"bwrap"}, "warning: socat"},
		{"linux with both", "linux", []string{"bwrap", "socat"}, "no problems found"},
		{"a Mac", "darwin", nil, "no problems found"},
	} {
		pg, pl := hostGOOS, doctorLookPath
		hostGOOS = c.goos
		doctorLookPath = func(name string) (string, error) {
			if slices.Contains(c.onPath, name) {
				return "/usr/bin/" + name, nil
			}
			return "", exec.ErrNotFound
		}
		var out bytes.Buffer
		err := Doctor(nil, IO{Out: &out, Err: &out})
		hostGOOS, doctorLookPath = pg, pl
		if err != nil || !strings.Contains(out.String(), c.want) {
			t.Errorf("%s: err %v, output %q, want %q", c.name, err, out.String(), c.want)
		}
	}
}

func tempHome(t *testing.T) {
	t.Helper()
	t.Setenv("ADMIRAL_HOME", t.TempDir())
}

// failingBox is a bwrap whose nested user namespace is denied by AppArmor's unpriv_bwrap, as on Ubuntu 24.04.
func failingBox(_ context.Context, _ string, args ...string) (string, error) {
	joined := strings.Join(args, " ")
	switch {
	case strings.Contains(joined, "--map-root-user"):
		return "unshare: write failed /proc/self/uid_map: Operation not permitted", errors.New("exit status 1")
	case strings.Contains(joined, "attr/current"):
		return "bwrap//&unpriv_bwrap (enforce)\n", nil
	}
	return "", nil
}

func TestDoctorWarnsWhenClaudesSandboxCannotStartAndStillSucceeds(t *testing.T) {
	tempHome(t)
	pg, pl, pr := hostGOOS, doctorLookPath, hostRun
	t.Cleanup(func() { hostGOOS, doctorLookPath, hostRun = pg, pl, pr })
	hostGOOS = "linux"
	doctorLookPath = func(name string) (string, error) {
		if name == "copilot" {
			return "", exec.ErrNotFound
		}
		return "/usr/bin/" + name, nil
	}
	hostRun = failingBox
	var out bytes.Buffer
	err := Doctor(nil, IO{Out: &out, Err: &out})
	got := out.String()
	if err != nil || !strings.Contains(got, "warning: Claude's sandbox can't start") || !strings.Contains(got, "bwrap-userns-restrict") || strings.Contains(got, "no problems found") {
		t.Errorf("err %v, output %q, want the sandbox warning and no \"no problems found\"", err, got)
	}
	hostRun = func(context.Context, string, ...string) (string, error) { return "", nil }
	out.Reset()
	if err := Doctor(nil, IO{Out: &out, Err: &out}); err != nil || !strings.Contains(out.String(), "no problems found") {
		t.Errorf("err %v, output %q, want no problems when the nested check passes", err, out.String())
	}
}

func TestDoctorGivesNoAppArmorFixWhenBwrapFailsForAnotherReason(t *testing.T) {
	tempHome(t)
	pg, pl, pr, pf := hostGOOS, doctorLookPath, hostRun, hostReadFile
	t.Cleanup(func() { hostGOOS, doctorLookPath, hostRun, hostReadFile = pg, pl, pr, pf })
	hostGOOS = "linux"
	doctorLookPath = func(name string) (string, error) {
		if name == "copilot" {
			return "", exec.ErrNotFound
		}
		return "/usr/bin/" + name, nil
	}
	hostReadFile = func(string) ([]byte, error) { return []byte("0\n"), nil }
	hostRun = func(_ context.Context, _ string, args ...string) (string, error) {
		return "bwrap: Can't mount proc on /newroot/proc: Operation not permitted\n", errors.New("exit status 1")
	}
	var out bytes.Buffer
	if err := Doctor(nil, IO{Out: &out, Err: &out}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "warning: Claude's sandbox can't start") || !strings.Contains(got, "Can't mount proc") || strings.Contains(got, "apparmor_parser") || strings.Contains(got, "sysctl") {
		t.Errorf("output %q, want bwrap's own words and no AppArmor or sysctl fix", got)
	}
}

func TestDoctorWarnsWhenCopilotIsASnap(t *testing.T) {
	tempHome(t)
	if runtime.GOOS == "windows" {
		t.Skip("snaps exist only on Linux")
	}
	snapRoot, bin := realDir(t), t.TempDir()
	target := filepath.Join(snapRoot, "snap")
	testexe.Write(t, target, "#!/bin/sh\n")
	link := filepath.Join(bin, "copilot")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	pg, pl, ps := hostGOOS, doctorLookPath, hostSnapRoot
	defer func() { hostGOOS, doctorLookPath, hostSnapRoot = pg, pl, ps }()
	hostGOOS, hostSnapRoot = "linux", snapRoot+"/"
	doctorLookPath = func(name string) (string, error) {
		if name == "copilot" {
			return link, nil
		}
		return "/usr/bin/" + name, nil
	}
	var out bytes.Buffer
	err := Doctor(nil, IO{Out: &out, Err: &out})
	if err != nil || !strings.Contains(out.String(), "warning: copilot is installed as a snap") || strings.Contains(out.String(), "no problems found") {
		t.Errorf("err %v, output %q, want the snap warning and no \"no problems found\"", err, out.String())
	}
}

// realDir is a temp dir with its own symlinks (macOS /var) resolved, so a path under it compares equal after resolution.
func realDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}
