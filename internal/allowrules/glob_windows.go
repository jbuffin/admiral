package allowrules

import (
	"os"
	"path/filepath"
	"strings"
)

// splitGlob cuts p before its first glob segment: Windows opens no name holding * or ?, so only the head resolves.
func splitGlob(p string) (head, tail string) {
	vol := len(filepath.VolumeName(p)) // \\?\C: holds a ? that is no glob.
	i := strings.IndexAny(p[vol:], "*?")
	if i < 0 {
		return p, ""
	}
	cut := vol + i
	for cut > 0 && !os.IsPathSeparator(p[cut-1]) {
		cut--
	}
	return p[:cut], p[cut:]
}
