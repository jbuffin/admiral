// Tests that the tracker a Windows station makes unwraps Codex's PowerShell commands.
package permlog_test

import (
	"testing"

	"github.com/jbuffin/admiral/internal/permlog"
)

func TestTheTrackerOnAWindowsStationLogsTheRealCommand(t *testing.T) {
	c := asked(t, permlog.NewCodexTracker(), approval(wrapped, ""))
	if c.Command != "git status" {
		t.Errorf("command = %q, want %q", c.Command, "git status")
	}
}
