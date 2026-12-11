// The ship note and the status line in a pane that names its server and pane only in Admiral's own variables.
package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A test run inside a ship must not inherit that ship's server and pane.
func init() {
	for _, name := range []string{"ADMIRAL_SESSION_HOST", "ADMIRAL_TMUX_SOCKET", "ADMIRAL_PANE"} {
		_ = os.Unsetenv(name)
	}
}

// admiralPane names a server and pane the way a pane without TMUX does, with a tmux that logs each call as it got it.
func admiralPane(t *testing.T) (calls func() string) {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte("#!/bin/sh\necho \"$*\" >> '"+log+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ADMIRAL_TMUX_SOCKET", "/admiral/tmux.sock")
	t.Setenv("ADMIRAL_PANE", "%5")
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("ADMIRAL_SHIP", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	return func() string {
		b, _ := os.ReadFile(log)
		return string(b)
	}
}

func TestShipNoteStampsThePaneAdmiralNames(t *testing.T) {
	calls := admiralPane(t)

	if err := ShipNote(nil, IO{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}); err != nil {
		t.Fatal(err)
	}

	if got := calls(); !strings.Contains(got, "-S /admiral/tmux.sock set-option -p -t %5 @admiral-activity ") {
		t.Errorf("tmux calls = %q, want the stamp on %%5", got)
	}
}

func TestStatuslineWritesToThePaneAdmiralNames(t *testing.T) {
	calls := admiralPane(t)

	if err := Statusline(nil, IO{In: strings.NewReader(`{"session_id":"s1"}`), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}); err != nil {
		t.Fatal(err)
	}

	if got := calls(); !strings.Contains(got, "-S /admiral/tmux.sock set-option -p -t %5 @admiral-statusline ") {
		t.Errorf("tmux calls = %q, want the status line on %%5", got)
	}
}
