package allowrules

import (
	"path/filepath"
	"strings"
)

// drivePath opens /c/x, as Claude Code and Git Bash write a drive, as C:\x. The second slash keeps a switch such as /q.
func drivePath(p string) string {
	if len(p) < 3 || p[0] != '/' || p[2] != '/' || p[1]|0x20 < 'a' || p[1]|0x20 > 'z' {
		return p
	}
	return strings.ToUpper(p[1:2]) + ":" + filepath.FromSlash(p[2:])
}
