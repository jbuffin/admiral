package judge_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/judge"
)

func TestAJudgeHarnessWindowsRefusedIsNotCalledNotFound(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "claude.cmd")
	if err := os.WriteFile(exe, []byte("@echo off\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fleet := config.Fleet{Key: "work", Harnesses: []config.Harness{{Name: "claude", Executable: exe}}}
	_, forErr := judge.For(fleet, "claude")
	_, chooseErr := judge.Choose(fleet, capabilities.Open(t.TempDir()))
	for _, err := range []error{forErr, chooseErr} {
		if err == nil || !strings.Contains(err.Error(), "claude could not be started: ") || strings.Contains(err.Error(), "not found") {
			t.Errorf("error = %v, want why claude.cmd was refused, and never \"not found\"", err)
		}
	}
}
