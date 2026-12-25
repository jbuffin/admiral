package probes

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
)

func TestAProbeFolderHoldingALinkToTheRunningProgramIsRemoved(t *testing.T) {
	root := filepath.Join(t.TempDir(), "admiral-probe")
	bundle := filepath.Join(root, "bundle")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := launcher.LinkBinary(bundle, self); err != nil {
		t.Fatal(err)
	}
	// A copy would be removable either way, and would prove nothing.
	linked, err := os.Stat(launcher.AdmiralBinary("windows", bundle))
	if err != nil {
		t.Fatal(err)
	}
	if running, err := os.Stat(self); err != nil || !os.SameFile(running, linked) {
		t.Fatalf("the temp folder holds no hard link to the running test program (stat error %v)", err)
	}
	removeProbeDir(root, bundle)
	if _, err := os.Stat(root); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the probe folder = %v, want it gone", err)
	}
}
