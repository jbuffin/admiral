// Package pathid answers "same place" and "inside" for filesystem paths.
package pathid

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Resolve returns the path's real spelling, adding what does not exist yet below its deepest existing parent.
// A path that cannot be resolved is an error: a caller must never fall back to the raw spelling.
func Resolve(p string) (string, error) {
	if p == "" {
		return "", errors.New("pathid: empty path")
	}
	if !filepath.IsAbs(p) {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		p = wd + string(filepath.Separator) + p
	}
	// Strip by hand, not with filepath.Dir: cleaning would drop a ".." that follows a link before the link is followed.
	head, rest := trimTail(p), ""
	for {
		real, err := resolveExisting(head)
		if err == nil {
			if rest == "" {
				return real, nil
			}
			// What does not exist yet can't be climbed out of by a "..", so a "..", which would be answered by spelling, is refused.
			for _, c := range strings.Split(rest, string(filepath.Separator)) {
				if c == ".." {
					return "", errors.New("pathid: " + p + " has a .. below a part that does not exist")
				}
			}
			return filepath.Join(real, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		// A dangling link is a failed resolve, not a name to append.
		if _, lerr := os.Lstat(head); lerr == nil || !errors.Is(lerr, fs.ErrNotExist) {
			return "", err
		}
		// A root that does not exist (an unmapped drive) ends the walk with the error.
		i := lastSeparator(head)
		if filepath.Dir(head) == head || i < 0 || i < len(filepath.VolumeName(head)) {
			return "", err
		}
		leaf := head[i+1:]
		if rest != "" {
			leaf += string(filepath.Separator) + rest
		}
		rest = leaf
		head = trimTail(head[:i])
	}
}

// trimTail drops trailing separators but keeps a root as a root.
func trimTail(s string) string {
	for len(s) > 0 && os.IsPathSeparator(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	if s == "" || s == filepath.VolumeName(s) {
		s += string(filepath.Separator)
	}
	return s
}

func lastSeparator(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if os.IsPathSeparator(s[i]) {
			return i
		}
	}
	return -1
}

// Same reports whether a and b name the same place.
func Same(a, b string) (bool, error) {
	ra, err := Resolve(a)
	if err != nil {
		return false, err
	}
	rb, err := Resolve(b)
	if err != nil {
		return false, err
	}
	return samePlace(ra, rb), nil
}

// Inside reports whether p is root or below it.
func Inside(p, root string) (bool, error) {
	rp, err := Resolve(p)
	if err != nil {
		return false, err
	}
	rr, err := Resolve(root)
	if err != nil {
		return false, err
	}
	if rel, err := filepath.Rel(rr, rp); err == nil {
		if filepath.IsLocal(rel) {
			return true, nil
		}
		// Below the root but not local (a stream name such as f.txt::$DATA): refuse rather than call it outside.
		if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return false, errors.New("pathid: " + p + " is below " + root + " but not a local path")
		}
	}
	return identityInside(rp, rr), nil
}
