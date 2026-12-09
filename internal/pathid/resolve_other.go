//go:build !windows

package pathid

import (
	"os"
	"path/filepath"
)

func resolveExisting(p string) (string, error) { return filepath.EvalSymlinks(p) }

func samePlace(a, b string) bool {
	if a == b {
		return true
	}
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

// identityInside also compares by file identity: on a Mac other letter case or /System/Volumes/Data names the same checkout.
func identityInside(p, root string) bool {
	rootInfo, err := os.Stat(root)
	if err != nil {
		return false
	}
	for q := p; ; q = filepath.Dir(q) {
		if fi, err := os.Stat(q); err == nil && os.SameFile(fi, rootInfo) {
			return true
		}
		if filepath.Dir(q) == q {
			return false
		}
	}
}
