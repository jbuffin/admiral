package sessionhost_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// The Ops of one server must not write on it what a Target says is on another.
func TestOpsOfOneServerRefusesATargetOnAnother(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	dir := tmuxtest.Dir(t, "sho")
	sock := filepath.Join(dir, "one.sock")
	run := func(args ...string) string {
		out, err := exec.Command(tmux, append([]string{"-f", "/dev/null", "-S", sock}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("new-session", "-d", "-s", "x", "/bin/cat")
	ops := sessionhost.OpenAt(tmux, sock)
	ctx := context.Background()
	other := sessionhost.Target{Session: "x", Socket: filepath.Join(dir, "two.sock")}

	_, readErr := ops.ReadOption(ctx, other, "title")
	for call, err := range map[string]error{
		"SetOptions": ops.SetOptions(ctx, other, []sessionhost.Option{{Name: "title", Value: "x"}}),
		"ReadOption": readErr,
		"KillTarget": ops.KillTarget(ctx, other),
	} {
		if !errors.Is(err, sessionhost.ErrHostUnavailable) {
			t.Errorf("%s naming another server = %v, want ErrHostUnavailable", call, err)
		}
	}
	if got := run("show-options", "-qv", "-t", "=x:", "@admiral-title"); got != "" {
		t.Errorf("title = %q, want it unwritten", got)
	}
}
