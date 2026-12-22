package allowrules

import (
	"path/filepath"
	"strings"
)

// drivePath opens /c/x, as Claude Code and Git Bash write a drive, as C:\x. The second slash keeps a switch such as /q.
func drivePath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
		return p
	}
	// path.Clean would drop a "..", which admiralPath has to see.
	d := p
	for strings.Contains(d, "//") || strings.Contains(d, "/./") {
		d = strings.ReplaceAll(strings.ReplaceAll(d, "/./", "/"), "//", "/")
	}
	if rest, ok := strings.CutPrefix(d, "/proc/cygdrive/"); ok {
		d = "/" + rest
	}
	if len(d) < 3 || d[2] != '/' || d[1]|0x20 < 'a' || d[1]|0x20 > 'z' {
		return p
	}
	return strings.ToUpper(d[1:2]) + ":" + filepath.FromSlash(d[2:])
}
