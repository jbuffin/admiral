package sessionhost_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// tmux takes an empty target to mean the current pane, so a ship with no pane must never reach it.
func TestACallWithNoPaneIDNeverRunsTmux(t *testing.T) {
	dir := t.TempDir()
	tmux, ran := filepath.Join(dir, "tmux"), filepath.Join(dir, "ran")
	if err := os.WriteFile(tmux, []byte("#!/bin/sh\ncat >/dev/null\necho \"$*\" >> "+ran+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ops := sessionhost.OpenAt(tmux, "unused")
	ctx := context.Background()
	_, captureErr := ops.Capture(ctx, "")
	_, _, growErr := ops.Grow(ctx, "", 10, 10)
	_, restoreErr := ops.RestoreSize(ctx, "", sessionhost.SizeMemo{Grown: true})
	_, unchangedErr := ops.RestoreSize(ctx, "", sessionhost.SizeMemo{})
	for call, err := range map[string]error{
		"PasteMessage":                     ops.PasteMessage(ctx, "", "hello"),
		"Paste":                            ops.Paste(ctx, "", "hello", true),
		"SendText":                         ops.SendText(ctx, "", "y"),
		"SendKey":                          ops.SendKey(ctx, "", sessionhost.KeyEnter),
		"Capture":                          captureErr,
		"Grow":                             growErr,
		"RestoreSize":                      restoreErr,
		"RestoreSize with nothing to undo": unchangedErr,
	} {
		if !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("%s = %v, want ErrPaneGone", call, err)
		}
	}
	if got, err := os.ReadFile(ran); err == nil {
		t.Errorf("tmux was run:\n%s", got)
	}
}
