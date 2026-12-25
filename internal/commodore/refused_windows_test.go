package commodore_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/config"
)

func TestInstallingCommodoreOnARefusedClaudeDoesNotSayItIsMissing(t *testing.T) {
	script := filepath.Join(t.TempDir(), "claude.cmd")
	if err := os.WriteFile(script, []byte("@echo off\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := config.Harness{Name: "claude", Executable: script}
	r := &commodore.Runner{Home: t.TempDir()}

	_, err := r.Run(context.Background(), d, commodore.Update)

	if re := runError(t, err); re.Code != commodore.FailNoExecutable || !strings.Contains(re.Error(), "claude could not be started: ") || strings.Contains(re.Error(), "not installed") {
		t.Errorf("error = %s %v, want why claude.cmd was refused, and never \"not installed\"", re.Code, re)
	}
}
