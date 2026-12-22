// A Copilot cache path through a junction is judged by where it lands.
package skillindex_test

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/skillindex"
)

func TestWindowsCopilotCachePathThroughAJunctionIsJudgedByWhereItLands(t *testing.T) {
	junction := func(name, target string) {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", name, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v\n%s", err, out)
		}
	}
	d := newIDs(t)
	writePlugin(t, d.copilotPath(), "3.5.0", nil)
	outside := filepath.Join(d.root, "outside")
	writePlugin(t, outside, "3.5.0", map[string]any{"name": "evil"})
	into := filepath.Join(d.root, "into")
	junction(into, d.copilotPath())
	out := filepath.Join(d.copilot, "installed-plugins", "out")
	junction(out, outside)
	d.copilotConfig(
		d.copilotEntry(into, true),
		map[string]any{"name": "evil", "marketplace": "jbuffinskills", "version": "3.5.0", "cache_path": out, "enabled": true},
	)
	sameSet(t, "installed", skillindex.Installed("copilot", d.environ(), ""), []string{jbCommod})
}
