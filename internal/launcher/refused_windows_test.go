package launcher_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
)

func TestALaunchOnAHarnessWindowsRefusedDoesNotSayNotFound(t *testing.T) {
	r := newGateRig(t, "claude")
	script := filepath.Join(t.TempDir(), "claude.cmd")
	if err := os.WriteFile(script, []byte("@echo off\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.l.Config().Fleets[0].Chat = config.ChatSettings{Harness: "claude", Model: "opus"}
	harnesses := r.l.Config().Fleets[0].Harnesses
	for i := range harnesses {
		harnesses[i].Executable = script
	}
	for name, launch := range map[string]func() error{
		"ship": func() error {
			_, err := r.l.Launch(launcher.Request{Fleet: "harbor", Harness: "claude", Dir: r.work, Skill: launcher.Skill{Kind: "none"}})
			return err
		},
		"crew boat": func() error {
			req := r.boat("claude")
			req.Autopilot = false
			return r.l.LaunchCrew(req)
		},
		"chat": func() error { return r.l.StartChat("harbor") },
	} {
		t.Run(name, func(t *testing.T) {
			err := launch()
			if err == nil || !strings.Contains(err.Error(), "could not be started: ") {
				t.Fatalf("error = %v, want it to say the harness could not be started", err)
			}
			if strings.Contains(err.Error(), "not found") {
				t.Errorf("error = %q, want no \"not found\" for a file that is there", err)
			}
		})
	}
}
