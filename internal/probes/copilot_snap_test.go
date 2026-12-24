package probes_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/probes"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestTheSnapWarningFiresOnlyForACopilotThatResolvesIntoTheSnapRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("snaps exist only on Linux")
	}
	snapRoot := realDir(t)
	bin := t.TempDir()
	if err := os.MkdirAll(filepath.Join(snapRoot, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	snapTool := filepath.Join(snapRoot, "bin", "snap")
	plain := filepath.Join(bin, "plain-copilot")
	for _, p := range []string{snapTool, plain} {
		testexe.Write(t, p, "#!/bin/sh\n")
	}
	viaSnap := filepath.Join(bin, "via-snap-copilot")
	if err := os.Symlink(snapTool, viaSnap); err != nil {
		t.Fatal(err)
	}
	under := filepath.Join(snapRoot, "bin", "copilot")
	if err := os.Symlink(snapTool, under); err != nil {
		t.Fatal(err)
	}
	// The real layout: <root>/bin/copilot links to a program outside the root.
	outside := filepath.Join(bin, "outside-snap")
	testexe.Write(t, outside, "#!/bin/sh\n")
	realLayout := filepath.Join(snapRoot, "bin", "real-copilot")
	if err := os.Symlink(outside, realLayout); err != nil {
		t.Fatal(err)
	}
	found := func(p string) func(string) (string, error) {
		return func(string) (string, error) { return p, nil }
	}
	missing := func(string) (string, error) { return "", exec.ErrNotFound }

	for _, c := range []struct {
		name, goos string
		lookPath   func(string) (string, error)
		want       bool
	}{
		{"a symlink that resolves into the snap root", "linux", found(viaSnap), true},
		{"a path under the snap root", "linux", found(under), true},
		{"the real layout: under the root, linking outside it", "linux", found(realLayout), true},
		{"a plain install", "linux", found(plain), false},
		{"a snap on a Mac", "darwin", found(viaSnap), false},
		{"no copilot on PATH", "linux", missing, false},
	} {
		got := probes.CopilotSnapWarningFor(c.goos, c.lookPath, snapRoot+"/")
		if (got != "") != c.want {
			t.Errorf("%s: warning = %q, want a warning %v", c.name, got, c.want)
		}
		if c.want {
			for _, w := range []string{"snap", "npm install -g @github/copilot", "https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/install-copilot-cli"} {
				if !strings.Contains(got, w) {
					t.Errorf("%s: warning = %q, want %q", c.name, got, w)
				}
			}
		}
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
