package sessionhost_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestTmuxRefusesAPaneItCannotStartWithoutAVariable(t *testing.T) {
	dir := t.TempDir()
	ops := sessionhost.OpenAt(filepath.Join(dir, "no-tmux"), filepath.Join(dir, "sock"))

	_, err := ops.StartPane(context.Background(), "ship", sessionhost.PaneSpec{Name: "boat",
		Env: map[string]string{"PATH": "/bin"}, Unset: []string{"SECRET"}, Command: []string{"x"}})

	if err == nil || !strings.Contains(err.Error(), "unset") {
		t.Errorf("StartPane = %v, want the unset list refused", err)
	}
}
