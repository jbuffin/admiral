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

func TestAProbeOfARefusedHarnessDoesNotSayNotFound(t *testing.T) {
	for name, c := range map[string]struct {
		harness string
		probe   probes.Probe
	}{
		"claude guard":       {"claude", probes.ClaudeGuard()},
		"claude scout guard": {"claude", probes.ClaudeScoutGuard()},
		"claude mcp fence":   {"claude", probes.ClaudeMCPFence()},
		"restricted":         {"claude", probes.ClaudeRestrictedSandbox()},
		"copilot":            {"copilot", probes.CopilotConfigHome()},
	} {
		t.Run(name, func(t *testing.T) {
			exe := filepath.Join(t.TempDir(), c.harness+".cmd")
			if err := os.WriteFile(exe, []byte("@echo off\r\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			fleet := config.Fleet{Key: "work", Harnesses: []config.Harness{{Name: c.harness, Executable: exe}}}
			out := c.probe.Run(context.Background(), probes.Target{Home: t.TempDir(), Fleet: fleet, Harness: c.harness})
			if out.Passed || !strings.Contains(out.Detail, c.harness+" could not be started: ") || strings.Contains(out.Detail, "not found") {
				t.Errorf("outcome = %+v, want why %s.cmd was refused, and never \"not found\"", out, c.harness)
			}
		})
	}
}
