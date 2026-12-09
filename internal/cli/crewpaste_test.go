// The bytes a crew boat's pane receives when text is submitted to it.
package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestSubmitSendsACrewBoatTheTextThenEnter(t *testing.T) {
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	for name, tc := range map[string]struct{ text, want string }{
		"one line":   {"run the tests", "run the tests\r"},
		"many lines": {"first\nsecond\n\nfourth", "first\rsecond\r\rfourth\r"},
		"non-ASCII":  {"café — ü 日本", "café — ü 日本\r"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, err := os.MkdirTemp("/tmp", "cp")
			if err != nil {
				t.Fatal(err)
			}
			sock, out := filepath.Join(dir, "s"), filepath.Join(dir, "got")
			t.Cleanup(func() {
				_ = exec.Command(tmux, "-S", sock, "kill-server").Run()
				_ = os.RemoveAll(dir)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			run := func(args ...string) string {
				t.Helper()
				b, err := exec.CommandContext(ctx, tmux, append([]string{"-f", "/dev/null", "-S", sock}, args...)...).CombinedOutput()
				if err != nil {
					t.Fatalf("tmux %v: %v\n%s", args, err, b)
				}
				return strings.TrimSpace(string(b))
			}
			// The pane reads up to an end mark the test types after submit, so a byte too many shows as well as one too few.
			script := "stty raw -echo; '" + tmux + "' -S '" + sock + "' wait-for -S ready; perl -e '$/ = \"\\x1f\"; $_ = <STDIN>; chomp; print'" +
				" > '" + out + "'; '" + tmux + "' -S '" + sock + "' wait-for -S done; cat >/dev/null"
			pane := run("new-session", "-d", "-s", "ship", "-P", "-F", "#{pane_id}", "sh", "-c", script)
			run("wait-for", "ready")

			err = (&crewShip{tmux: tmux, sock: sock}).submit(sessionhost.Crew{Name: "scout", PaneID: pane, Harness: "claude"}, tc.text)

			if err != nil {
				t.Fatalf("submit: %v", err)
			}
			run("send-keys", "-t", pane, "-H", "1f")
			run("wait-for", "done")
			if got, err := os.ReadFile(out); err != nil || string(got) != tc.want {
				t.Errorf("the pane received %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
