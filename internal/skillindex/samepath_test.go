// A Copilot plugin is under installed-plugins however its cache path is spelled.
package skillindex_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jbuffin/admiral/internal/skillindex"
)

func TestCopilotCachePathSpelledAnotherWayIsStillRead(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the data volume is a Mac's")
	}
	d := newIDs(t)
	writePlugin(t, d.copilotPath(), "3.5.0", nil)
	real, err := filepath.EvalSymlinks(d.copilotPath())
	if err != nil {
		t.Fatal(err)
	}
	other := "/System/Volumes/Data" + real
	if _, err := os.Stat(other); err != nil {
		t.Skip("no data volume spelling:", err)
	}
	d.copilotConfig(d.copilotEntry(other, true))
	sameSet(t, "installed", skillindex.Installed("copilot", d.environ(), ""), []string{jbCommod})
}
