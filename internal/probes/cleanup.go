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
	// Root only proves the path stays in the folder: its own Remove refuses a running program too.
	if r, err := os.OpenRoot(root); err == nil {
		for _, dir := range linked {
			if rel, err := filepath.Rel(root, launcher.AdmiralBinary(runtime.GOOS, dir)); err == nil {
				if _, err := r.Lstat(rel); err == nil {
					_ = os.Remove(filepath.Join(root, rel))
				}
			}
		}
		_ = r.Close()
	}
	_ = os.RemoveAll(root)
}
