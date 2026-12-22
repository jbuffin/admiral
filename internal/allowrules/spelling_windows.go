package allowrules

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	urlWord   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]+://`)
	shortName = regexp.MustCompile(`~[0-9]`)
)

// respelled is whether a relative path has a part Windows opens under another name, which no mark would match:
// a short name, a stream, or a trailing dot or space.
func respelled(p string) bool {
	if urlWord.MatchString(p) || filepath.IsAbs(drivePath(p)) {
		return false
	}
	for _, seg := range strings.Split(strings.ReplaceAll(p, `\`, "/"), "/") {
		// ".", ".." and Go's "..." hide no name.
		if strings.Trim(seg, ".") == "" {
			continue
		}
		if strings.Contains(seg, ":") || shortName.MatchString(seg) || strings.TrimRight(seg, ". ") != seg {
			return true
		}
	}
	return false
}
