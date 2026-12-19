package probes_test

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/probes"
)

func TestTheBubblewrapWarningNamesTheInstallOnlyOnLinuxWithoutBwrap(t *testing.T) {
	for _, c := range []struct {
		name, goos string
		onPath     bool
		warns      bool
	}{
		{"linux without bwrap", "linux", false, true},
		{"linux with bwrap", "linux", true, false},
		{"a Mac without bwrap", "darwin", false, false},
	} {
		restore := probes.SetSandboxHost(c.goos, c.onPath)
		got := probes.BubblewrapWarning()
		restore()
		if (got != "") != c.warns {
			t.Errorf("%s: warning = %q, want warning %v", c.name, got, c.warns)
		}
		if c.warns && !strings.Contains(got, "apt install bubblewrap") {
			t.Errorf("%s: warning = %q, want an install command", c.name, got)
		}
	}
}
