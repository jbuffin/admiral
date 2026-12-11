package sessionhost

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Admiral may run with no UTF-8 locale, so a line typed through Ops must reach the pane byte for byte as it did with -u first.
func TestTypedTextReachesThePaneTheSameWithoutTheLeadingUTF8Flag(t *testing.T) {
	const line = "/resume café — ü 日本"
	tmux := needTmux(t)
	for _, locale := range []struct {
		name  string
		lcAll string // "" leaves LANG, LC_ALL and LC_CTYPE unset
	}{{"no locale set", ""}, {"the C locale", "C"}} {
		t.Run(locale.name, func(t *testing.T) {
			for _, name := range []string{"LANG", "LC_ALL", "LC_CTYPE"} {
				t.Setenv(name, "") // restores the variable after the test
				if err := os.Unsetenv(name); err != nil {
					t.Fatal(err)
				}
			}
			if locale.lcAll != "" {
				t.Setenv("LC_ALL", locale.lcAll)
			}
			_, sock := tmuxRig(t, tmux)
			ctx := context.Background()
			ops, plain := OpenAt(tmux, sock), NewServer(tmux, sock)

			// received is what the pane's program read for one line typed into it.
			received := func(name string, typeLine func(pane PaneID) error) string {
				file := filepath.Join(t.TempDir(), "received")
				script := `IFS= read -r line; printf %s "$line" > "$1"; "$2" -S "$3" wait-for -S "$4"; exec sleep 300`
				pane, err := ops.StartSession(ctx, SessionSpec{Name: name, Dir: t.TempDir(), Argv: []string{"sh", "-c", script, "sh", file, tmux, sock, name}})
				if err != nil {
					t.Fatalf("StartSession: %v", err)
				}
				if err := typeLine(pane); err != nil {
					t.Fatalf("typing into %s: %v", name, err)
				}
				if out, err := exec.Command(tmux, "-S", sock, "wait-for", name).CombinedOutput(); err != nil {
					t.Fatalf("wait-for: %v\n%s", err, out)
				}
				got, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				return string(got)
			}

			old := received("old", func(pane PaneID) error {
				if err := plain.SendLiteral(ctx, string(pane), line); err != nil {
					return err
				}
				return plain.SendEnter(ctx, string(pane))
			})
			now := received("now", func(pane PaneID) error {
				if err := ops.SendText(ctx, pane, line); err != nil {
					return err
				}
				return ops.SendKey(ctx, pane, KeyEnter)
			})
			t.Logf("with -u first the pane read %q; through Ops it read %q", old, now)
			if old != line || now != line {
				t.Errorf("with -u first the pane read %q and through Ops %q, want %q from both", old, now, line)
			}
		})
	}
}
