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
	head, rest := strings.TrimRight(p, `/\`), ""
	if head == "" || filepath.VolumeName(head) == head {
		head = p
	}
	for {
		real, err := resolveExisting(head)
		if err == nil {
			if rest == "" {
				return real, nil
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
		i := strings.LastIndexAny(head, `/\`)
		if i < 0 || i < len(filepath.VolumeName(head)) {
			return "", err
		}
		leaf := head[i+1:]
		if rest != "" {
			leaf += string(filepath.Separator) + rest
		}
		rest = leaf
		head = head[:i]
		if head == "" || filepath.VolumeName(head) == head {
			head += string(filepath.Separator)
		}
	}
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
	if rel, err := filepath.Rel(rr, rp); err == nil && filepath.IsLocal(rel) {
		return true, nil
	}
	return identityInside(rp, rr), nil
}
