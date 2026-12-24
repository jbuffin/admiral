package cli

import (
	"path/filepath"
	"runtime"
	"strings"
)

// shellPath is a path from a shell command as this file system reads it; false when there is no telling which folder it names.
func shellPath(p string) (string, bool) {
	if runtime.GOOS != "windows" {
		return p, true
	}
	return gitBashPath(p)
}

// shellJoin is p as a command running in dir names it.
func shellJoin(dir, p string) (string, bool) {
	p, ok := shellPath(p)
	if !ok || filepath.IsAbs(p) {
		return p, ok
	}
	dir, ok = shellPath(dir)
	if !ok || runtime.GOOS == "windows" && climbsPastDrive(dir+"/"+p) {
		return "", false
	}
	return filepath.Join(dir, p), true
}

// gitBashPath reads a path the way Git Bash does, where /c/x is C:\x. Its other rooted paths are mounts
// this can't place, and so is anything relative to another drive.
func gitBashPath(p string) (string, bool) {
	s := strings.ReplaceAll(p, `\`, "/")
	switch {
	case strings.HasPrefix(s, "//"):
		return p, true
	case strings.HasPrefix(s, "/"):
		if p[0] != '/' || len(p) < 2 || !driveLetter(p[1]) || len(p) > 2 && p[2] != '/' {
			return "", false
		}
		p = strings.ToUpper(p[1:2]) + ":/" + strings.TrimPrefix(p[2:], "/")
	case len(s) >= 2 && s[1] == ':' && driveLetter(s[0]) && (len(s) == 2 || s[2] != '/'):
		return "", false
	}
	if climbsPastDrive(p) {
		return "", false
	}
	return p, true
}

// climbsPastDrive finds a ".." above a drive's root: Git Bash goes on to another folder there, Windows stays.
func climbsPastDrive(p string) bool {
	if len(p) < 2 || p[1] != ':' || !driveLetter(p[0]) {
		return false
	}
	depth := 0
	for _, part := range strings.Split(strings.ReplaceAll(p[2:], `\`, "/"), "/") {
		switch part {
		case "", ".":
		case "..":
			if depth == 0 {
				return true
			}
			depth--
		default:
			depth++
		}
	}
	return false
}

func driveLetter(c byte) bool { return 'a' <= c|0x20 && c|0x20 <= 'z' }
