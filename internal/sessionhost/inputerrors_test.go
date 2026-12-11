package sessionhost_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// HTTP replies quote these errors, so they say what tmux said and nothing more.
func TestInputOnAGonePaneSaysWhatTmuxSaid(t *testing.T) {
	tmux := filepath.Join(t.TempDir(), "tmux")
	script := "#!/bin/sh\necho \"can't find pane: %1\" >&2\nexit 1\n"
	if err := os.WriteFile(tmux, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ops := sessionhost.OpenAt(tmux, "unused")
	ctx := context.Background()
	said := func(command string) string { return "tmux " + command + ": exit status 1: can't find pane: %1" }

	_, captureErr := ops.Capture(ctx, "%1")
	for _, c := range []struct {
		call string
		err  error
		want string
	}{
		{"SendText", ops.SendText(ctx, "%1", "y"), said("send-keys")},
		{"SendKey", ops.SendKey(ctx, "%1", sessionhost.KeyEnter), said("send-keys")},
		{"PasteMessage", ops.PasteMessage(ctx, "%1", "hello"), said("load-buffer")},
		{"Paste", ops.Paste(ctx, "%1", "hello", true), said("load-buffer")},
		{"Capture", captureErr, said("capture-pane")},
	} {
		if !errors.Is(c.err, sessionhost.ErrPaneGone) || c.err.Error() != c.want {
			t.Errorf("%s = %v, want ErrPaneGone saying %q", c.call, c.err, c.want)
		}
	}
}
