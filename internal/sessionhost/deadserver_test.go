package sessionhost_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// A pane nobody can ask about may still be there, so only a tmux that answers can say it is gone.
func TestAPaneCallOnADeadServerIsErrHostUnavailable(t *testing.T) {
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	dir, err := os.MkdirTemp("/tmp", "adm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	killed := filepath.Join(dir, "killed.sock")
	t.Cleanup(func() { _ = exec.Command(tmux, "-S", killed, "kill-server").Run() })
	for _, args := range [][]string{{"new-session", "-d", "sleep 300"}, {"kill-server"}} {
		if out, err := exec.Command(tmux, append([]string{"-f", "/dev/null", "-S", killed}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
	}
	ctx := context.Background()
	for server, sock := range map[string]string{"never started": filepath.Join(dir, "none.sock"), "killed": killed} {
		ops := sessionhost.OpenAt(tmux, sock)
		pane := sessionhost.PaneID("%0")
		_, readErr := ops.ReadOption(ctx, sessionhost.PaneTarget(pane), "state")
		_, captureErr := ops.Capture(ctx, pane)
		_, _, growErr := ops.Grow(ctx, pane, 10, 10)
		for call, err := range map[string]error{
			"ReadOption": readErr,
			"Capture":    captureErr,
			"Grow":       growErr,
			"SendText":   ops.SendText(ctx, pane, "y"),
			"KillPane":   ops.KillPane(ctx, pane),
		} {
			if !errors.Is(err, sessionhost.ErrHostUnavailable) || errors.Is(err, sessionhost.ErrPaneGone) {
				t.Errorf("%s server: %s = %v, want ErrHostUnavailable and not ErrPaneGone", server, call, err)
			}
		}
		if live, err := ops.HasSession(ctx, "kelpie"); live || err != nil {
			t.Errorf("%s server: HasSession = %v, %v; want false and no error", server, live, err)
		}
	}
}
