package home

import "fmt"

// guard is what keeping the home to its owner asks of the system.
type guard struct {
	owned   func(dir string) bool
	private func(dir string) (bool, error)
	set     func(dir string) error
}

const elsewhere = "set ADMIRAL_HOME to a folder of yours on an NTFS drive"

// keepPrivate refuses dir unless it is the user's and only its owners may open it, setting its access list only when that is wrong.
func keepPrivate(dir string, g guard) error {
	// Before any write: someone else's folder is left as it is.
	if !g.owned(dir) {
		return fmt.Errorf("%s is owned by another account, or its drive records no owner, so Admiral left it alone: %s", dir, elsewhere)
	}
	private, err := g.private(dir)
	if err == nil && !private {
		if err := g.set(dir); err != nil {
			return fmt.Errorf("cannot keep other accounts out of %s: %w: %s", dir, err, elsewhere)
		}
		// Read back: a drive can accept a list and drop it.
		private, err = g.private(dir)
		if err == nil && !private {
			return fmt.Errorf("cannot keep other accounts out of %s, because its drive does not keep access lists: %s", dir, elsewhere)
		}
	}
	if err != nil {
		return fmt.Errorf("cannot check who may open %s: %w: %s", dir, err, elsewhere)
	}
	return nil
}
