package sessionhost

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A warning tmux prints on stderr must not become part of a chat's nonce.
func TestReadSessionOptionLeavesWhatTmuxPrintsOnStderrOut(t *testing.T) {
	t.Parallel()
	wrapper := filepath.Join(t.TempDir(), "tmux")
	script := "#!/bin/sh\necho 'a warning' >&2\ncase \"$*\" in *show-options*) echo n0nce;; esac\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	got, err := OpenAt(wrapper, filepath.Join(t.TempDir(), "sock")).ReadSessionOption(context.Background(), "chat", "nonce")

	if err != nil || got != "n0nce" {
		t.Errorf("ReadSessionOption = %q, %v; want n0nce", got, err)
	}
}
