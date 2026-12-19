package sessionhost

import (
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

// The strings are what tmux 3.4 prints for the value on the left: its output path puts a backslash before a $ that
// starts a name, and leaves a backslash of the value as it is.
func TestUnescapeDollarsUndoesWhatTmux34PrintsBeforeANameStartingDollar(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ value, printed string }{
		{"$review it", `\$review it`},
		{"a $_x and ${y}", `a \$_x and \${y}`},
		{`\$review`, `\\$review`},
		{"costs $5", "costs $5"},
		{"ends with $", "ends with $"},
		{`a backslash \ alone`, `a backslash \ alone`},
		{`\$ then a space`, `\$ then a space`},
		{"plain", "plain"},
	} {
		if got := unescapeDollars(c.printed); got != c.value {
			t.Errorf("unescapeDollars(%q) = %q, want %q", c.printed, got, c.value)
		}
	}
}

func TestOnlyTmuxBefore35EscapesADollarInItsOutput(t *testing.T) {
	t.Parallel()
	for v, want := range map[string]bool{"tmux 3.4": true, "tmux 3.3a": true, "tmux 2.9": true, "tmux 3.5": false, "tmux 3.5a": false, "tmux 3.8": false, "tmux next-3.7": false, "tmux master": false, "": false} {
		if got := dollarEscapedBy(v); got != want {
			t.Errorf("dollarEscapedBy(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestAnOptionReadBackIsTheValueWhichevertmuxPrintedIt(t *testing.T) {
	t.Parallel()
	for version, printed := range map[string]string{"3.4": `\$review it`, "3.8": "$review it"} {
		dir := t.TempDir()
		tmux := filepath.Join(dir, "tmux")
		testexe.Write(t, tmux, "#!/bin/sh\ncase \"$*\" in *-V*) echo 'tmux "+version+"';; *) echo '"+printed+"';; esac\n")
		got, err := NewServer(tmux, filepath.Join(dir, "sock")).ShipOption("ship", "title")
		if err != nil || got != "$review it" {
			t.Errorf("tmux %s: ShipOption = %q, %v; want %q", version, got, err, "$review it")
		}
	}
}
