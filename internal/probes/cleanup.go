package probes

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/jbuffin/admiral/internal/launcher"
)

// removeProbeDir removes a probe's folder. linked are the folders under it holding a link to the running admiral.
func removeProbeDir(root string, linked ...string) {
	// Windows refuses RemoveAll on a hard link to a running program, but not Remove of the link itself.
	// Removed within root, so a link planted in the folder can't point the Remove outside it.
	if r, err := os.OpenRoot(root); err == nil {
		for _, dir := range linked {
			if rel, err := filepath.Rel(root, launcher.AdmiralBinary(runtime.GOOS, dir)); err == nil {
				_ = r.Remove(rel)
			}
		}
		_ = r.Close()
	}
	_ = os.RemoveAll(root)
}
