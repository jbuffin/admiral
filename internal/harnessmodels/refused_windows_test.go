package harnessmodels_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/harnessmodels"
)

func TestListingTheModelsOfAHarnessWindowsRefusedDoesNotSayNotFound(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "codex.cmd")
	if err := os.WriteFile(exe, []byte("@echo off\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := harnessmodels.List(context.Background(), config.Harness{Name: "codex", Executable: exe}, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "codex could not be started: ") || strings.Contains(err.Error(), "not found") {
		t.Errorf("error = %v, want why codex.cmd was refused, and never \"not found\"", err)
	}
}
