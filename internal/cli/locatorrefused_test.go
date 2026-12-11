package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
)

func TestInPaneCommandsSayWhyTheyRefuseALocatorTheyCannotRead(t *testing.T) {
	commands := map[string]func(IO) error{
		"hook":      func(std IO) error { return Hook([]string{"UserPromptSubmit"}, std) },
		"ship-note": func(std IO) error { return ShipNote(nil, std) },
		"statusline": func(std IO) error {
			dir := t.TempDir()
			return runStatusline(nil, std, statuslineEnv{
				Pane: "%3", Home: dir, ManagedPath: filepath.Join(dir, "managed.json"), Now: time.Now, Write: writeWithin,
			})
		},
	}
	for name, tc := range map[string]struct{ locator, stderr string }{
		"another host's": {"screen:/opt/stale/screen:/s", "admiral: ADMIRAL_SESSION_HOST refused: not a tmux locator\n"},
		"malformed":      {"tmux:/opt/stale/tmux", "admiral: ADMIRAL_SESSION_HOST refused: malformed tmux locator\n"},
		// No server is named either, which is refused too but is not the locator's doing.
		"unset": {"", ""},
	} {
		for command, run := range commands {
			t.Run(command+"/"+name, func(t *testing.T) {
				for _, k := range []string{"TMUX", "TMUX_PANE", "ADMIRAL_TMUX_SOCKET", "ADMIRAL_HOME", "ADMIRAL_SHIP", "ADMIRAL_REPORT",
					"ADMIRAL_CHAT_HARNESS", "ADMIRAL_CHAT_FLEET", launcher.ScoutEnv, statuslineMarker} {
					t.Setenv(k, "")
				}
				t.Setenv("ADMIRAL_PANE", "%3")
				t.Setenv("ADMIRAL_SESSION_HOST", tc.locator)
				var out, errOut bytes.Buffer

				if err := run(IO{In: strings.NewReader("{}"), Out: &out, Err: &errOut}); err != nil {
					t.Fatalf("%s = %v, want nil: a harness reads a hook's exit status", command, err)
				}

				if got := errOut.String(); got != tc.stderr {
					t.Errorf("stderr = %q, want %q", got, tc.stderr)
				}
				// Stdout is the harness's.
				if got := out.String(); got != "" {
					t.Errorf("stdout = %q, want none", got)
				}
			})
		}
	}
}
