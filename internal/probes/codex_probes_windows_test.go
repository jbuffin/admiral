// Tests that a Codex probe names a refused executable instead of calling it missing.
package probes_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/probes"
)

func TestACodexProbeOfARefusedCodexDoesNotSayNotFound(t *testing.T) {
	// A batch file is refused and never run, and needs no mount point to set up.
	exe := filepath.Join(t.TempDir(), "codex.cmd")
	if err := os.WriteFile(exe, []byte("@echo off\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fleet := config.Fleet{Key: "work", Harnesses: []config.Harness{{Name: "codex", Executable: exe}}}
	out := probes.CodexConfigHome().Run(context.Background(), probes.Target{Home: t.TempDir(), Fleet: fleet, Harness: "codex"})
	if out.Passed || !strings.Contains(out.Detail, "codex.cmd") || strings.Contains(out.Detail, "not found") {
		t.Errorf("outcome = %+v, want a failure saying why codex.cmd was refused, and never \"not found\"", out)
	}
}

func TestACodexProbeOfACodexWindowsCannotStartGivesItsReason(t *testing.T) {
	// Named as a program, so the lookup takes it, and no program inside, so starting it fails.
	exe, login := filepath.Join(t.TempDir(), "codex.exe"), t.TempDir()
	for _, f := range []string{exe, filepath.Join(login, "auth.json")} {
		if err := os.WriteFile(f, []byte("not a program"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fleet := config.Fleet{Key: "work", Harnesses: []config.Harness{{Name: "codex", Executable: exe, Env: map[string]string{"CODEX_HOME": login}}}}
	out := probes.CodexConfigHome().Run(context.Background(), probes.Target{Home: t.TempDir(), Fleet: fleet, Harness: "codex"})
	if out.Passed || !strings.Contains(out.Detail, "codex could not be started") {
		t.Errorf("outcome = %+v, want codex could not be started and why", out)
	}
}
