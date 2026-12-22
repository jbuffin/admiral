package codexlive

import (
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestAHostsStartCommandSplitsBackIntoItsArguments(t *testing.T) {
	want := []string{`C:\Program Files\x\codex.exe`, "two words", "", `it's "quoted" $HOME \"`, "text --session-id x", "a\tb\nc", "-n", "é;|&", `C:\Users\O'Brien\.codex\app-server.sock`}
	cmd := sessionhost.CommandLine(want)
	for _, goos := range []string{"windows", "darwin"} {
		if got := shellWords(goos, cmd); !slices.Equal(got, want) {
			t.Errorf("on %s %s splits into %q, want %q", goos, cmd, got, want)
		}
	}
}
