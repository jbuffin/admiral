package sessionhost_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestPaneReadsLeaveOutWhatTmuxSaysOnStderr(t *testing.T) {
	tmux := filepath.Join(t.TempDir(), "tmux")
	script := "#!/bin/sh\ncase \"$*\" in *capture-pane*) echo screen ;; *) echo '%1|value' ;; esac\necho warning >&2\n"
	if err := os.WriteFile(tmux, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ops := sessionhost.OpenAt(tmux, "unused")
	ctx := context.Background()

	if got, err := ops.Capture(ctx, "%1"); err != nil || got != "screen\n" {
		t.Errorf("Capture = %q, %v, want %q", got, err, "screen\n")
	}
	if got, err := ops.ReadOption(ctx, sessionhost.PaneTarget("%1"), "state"); err != nil || got != "value" {
		t.Errorf("ReadOption = %q, %v, want %q", got, err, "value")
	}
}
