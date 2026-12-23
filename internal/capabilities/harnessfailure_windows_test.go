// Tests that a harness Windows won't start is not reported as missing.
package capabilities_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/config"
)

func TestDetectingTheVersionOfARefusedHarnessDoesNotSayNotFound(t *testing.T) {
	// A batch file is refused and never run, and needs no mount point to set up.
	exe := filepath.Join(t.TempDir(), "codex.cmd")
	if err := os.WriteFile(exe, []byte("@echo off\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fleet := config.Fleet{Key: "work", Harnesses: []config.Harness{{Name: "codex", Executable: exe}}}
	_, err := capabilities.DetectVersion(context.Background(), fleet, "codex", time.Minute)
	if err == nil || !strings.Contains(err.Error(), "codex.cmd") || strings.Contains(err.Error(), "not found") {
		t.Errorf("error = %v, want why codex.cmd was refused, and never \"not found\"", err)
	}
}
