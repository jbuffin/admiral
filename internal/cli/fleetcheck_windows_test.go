package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFleetCheckDoesNotCallAFileWindowsRefusedMissing(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "claude.cmd")
	if err := os.WriteFile(exe, []byte("@echo off\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := fleetCheckIn(t, exe)
	if !strings.HasPrefix(out, "work claude unusable ") || !strings.Contains(out, "claude could not be started: ") ||
		strings.Contains(out, "missing") || err == nil || err.Error() != "1 executable(s) unusable" {
		t.Errorf("stdout %q, err %v, want the row and the count to say unusable and why", out, err)
	}
}
