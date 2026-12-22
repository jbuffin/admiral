package cli

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestCodexPaneNeedsTheCommandAfterDashDash(t *testing.T) {
	io0 := IO{In: strings.NewReader(""), Out: io.Discard, Err: io.Discard}
	for _, args := range [][]string{
		{},
		{"--socket", "/tmp/admiral-1/a.sock"},
		{"--socket", "/tmp/admiral-1/a.sock", "--"},
		{"--", "/bin/codex"},
	} {
		err := CodexPane(args, io0)
		var u *UsageError
		if !errors.As(err, &u) {
			t.Errorf("CodexPane(%q) = %v, want a usage error", args, err)
		}
	}
}

func TestCodexPaneTakesAnEmptySocket(t *testing.T) {
	io0 := IO{In: strings.NewReader(""), Out: io.Discard, Err: io.Discard}
	// The test binary with no test to run stands in for codex.
	if err := CodexPane([]string{"--socket", "", "--", os.Args[0], "-test.run=^$"}, io0); err != nil {
		t.Errorf("CodexPane with an empty socket = %v, want the plain run", err)
	}
}
