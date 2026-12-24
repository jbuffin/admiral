// Attaching from a terminal is not offered on a Windows station; the platform is injected.
package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
)

func TestAttachOnAWindowsStationIsRefusedSayingWhy(t *testing.T) {
	t.Cleanup(computer.SetGOOS("windows"))
	t.Setenv("ADMIRAL_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir()) // no tmux to find, so nothing here can attach the test process to a ship

	var out bytes.Buffer
	err := Attach([]string{"no-such-ship"}, IO{Out: &out, Err: &out})
	if err == nil || !strings.Contains(err.Error(), "Windows") {
		t.Errorf("attach on Windows = %v, want a refusal that says Windows has no attach", err)
	}
}
