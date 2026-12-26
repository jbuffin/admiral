package main

import (
	"os"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// noSessionHost is a pane's locator for a pipe nobody serves.
var noSessionHost = sessionhost.PipeLocator(`\\.\pipe\admiral-00000000000000ee`)

// linkTestAdmiral puts this test binary at home's bin\admiral.exe; with plainMain=1 it runs as admiral.
func linkTestAdmiral(t *testing.T, dir, home string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A copy: a link to this running binary may not be removable, which would fail t.TempDir's cleanup.
	binary, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	exe := dir + `\built.exe`
	if err := os.WriteFile(exe, binary, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := launcher.LinkBinary(home, exe); err != nil {
		t.Fatal(err)
	}
}

// noHostLines counts the lines by which a hook says it did not reach the session host.
func noHostLines(stderr string) int {
	n := 0
	for line := range strings.Lines(stderr) {
		if strings.HasPrefix(line, "admiral: session host: ") {
			n++
		}
	}
	return n
}
