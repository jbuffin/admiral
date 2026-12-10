package sessionhost_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// The Ops of one server must not write on it what a Target says is on another.
func TestOpsOfOneServerRefusesATargetOnAnother(t *testing.T) {
	t.Parallel()
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("no tmux")
	}
	// A short directory: macOS limits a socket path to 104 bytes.
	dir, err := os.MkdirTemp("/tmp", "sho")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "one.sock")
	run := func(args ...string) string {
		out, err := exec.Command(tmux, append([]string{"-f", "/dev/null", "-S", sock}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("new-session", "-d", "-s", "x", "/bin/cat")
	t.Cleanup(func() { _ = exec.Command(tmux, "-S", sock, "kill-server").Run() })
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
