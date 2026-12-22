package allowrules

import (
	"os"
	"path/filepath"
	"strings"
)

// splitGlob cuts p before the first segment holding one of globs, so only the head resolves.
func splitGlob(p, globs string) (head, tail string) {
	vol := len(filepath.VolumeName(p)) // \\?\C: holds a ? that is no glob.
	i := strings.IndexAny(p[vol:], globs)
	if i < 0 {
		return p, ""
	}
	cut := vol + i
	for cut > 0 && !os.IsPathSeparator(p[cut-1]) {
		cut--
	}
	return p[:cut], p[cut:]
}
