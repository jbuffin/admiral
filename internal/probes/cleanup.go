package probes

import (
	"os"
	"runtime"

	"github.com/jbuffin/admiral/internal/launcher"
)

// removeProbeDir removes a probe's folder. linked are the folders under it holding a link to the running admiral.
func removeProbeDir(root string, linked ...string) {
	// Windows refuses RemoveAll on a hard link to a running program, but not Remove of the link itself.
	for _, dir := range linked {
		_ = os.Remove(launcher.AdmiralBinary(runtime.GOOS, dir))
	}
	_ = os.RemoveAll(root)
}
