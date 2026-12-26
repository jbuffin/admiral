//go:build !windows

package probes

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCleaningUpAProbeFolderDeletesNothingThroughALinkInIt(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	admiral := filepath.Join(outside, "bin", "admiral")
	if err := os.MkdirAll(filepath.Dir(admiral), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(admiral, []byte("real"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(root, "bundle")
	if err := os.Symlink(outside, bundle); err != nil {
		t.Fatal(err)
	}

	removeProbeDir(root, bundle)

	if _, err := os.Stat(admiral); err != nil {
		t.Errorf("the file outside the probe's folder: %v, want it kept", err)
	}
}
