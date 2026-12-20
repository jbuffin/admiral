package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestDoctorWarnsWithoutBwrapOnLinuxAndStillSucceeds(t *testing.T) {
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
		pg, pl := doctorGOOS, doctorLookPath
		doctorGOOS = c.goos
		doctorLookPath = func(name string) (string, error) {
			if slices.Contains(c.onPath, name) {
				return "/usr/bin/" + name, nil
			}
			return "", exec.ErrNotFound
		}
		var out bytes.Buffer
		err := Doctor(nil, IO{Out: &out, Err: &out})
		doctorGOOS, doctorLookPath = pg, pl
		if err != nil || !strings.Contains(out.String(), c.want) {
			t.Errorf("%s: err %v, output %q, want %q", c.name, err, out.String(), c.want)
		}
	}
}

func TestDoctorWarnsWhenCopilotIsASnap(t *testing.T) {
	snapRoot, bin := realDir(t), t.TempDir()
	target := filepath.Join(snapRoot, "snap")
	testexe.Write(t, target, "#!/bin/sh\n")
	link := filepath.Join(bin, "copilot")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	pg, pl, ps := doctorGOOS, doctorLookPath, doctorSnapRoot
	defer func() { doctorGOOS, doctorLookPath, doctorSnapRoot = pg, pl, ps }()
	doctorGOOS, doctorSnapRoot = "linux", snapRoot+"/"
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
