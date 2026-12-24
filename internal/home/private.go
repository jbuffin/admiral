package home

import (
	"fmt"
	"slices"
)

// guard is what keeping the home to its owner asks of the system.
type guard struct {
	// target is the folder dir leads to, which owned, private and set work on.
	target func(dir string) (string, error)
	owned  func(target string) (bool, error)
	// above reads the folders that hold the home, and says who the user is.
	above   func(dir, target string) (user string, parents []parent, err error)
	private func(target string) (bool, error)
	set     func(target string) error
}

const elsewhere = "set ADMIRAL_HOME to a folder inside your user profile, on an NTFS drive"

const (
	systemSID = "S-1-5-18"
	adminsSID = "S-1-5-32-544"
	// installerSID is TrustedInstaller, which owns Windows' own folders.
	installerSID    = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
	creatorOwnerSID = "S-1-3-0"
	ownerRightsSID  = "S-1-3-4"
	everyoneSID     = "S-1-1-0"

	// Windows access rights, as numbers so the rule runs on every platform.
	deleteChild = 0x40
	deleteSelf  = 0x10000
	writeDAC    = 0x40000
	writeOwner  = 0x80000
	genericAll  = 0x10000000
	allAccess   = 0x1F01FF
)

// grant is one entry that allows an account something.
type grant struct {
	sid    string
	rights uint32
	// inheritOnly entries are for what is made inside, not for the folder itself.
	inheritOnly bool
}

// parent is a folder above the home, as read.
type parent struct {
	path, owner string
	grants      []grant
	// root is a volume root, which nothing can delete or rename.
	root bool
}

// openToOthers is whether an account that could not otherwise act as the user can replace p or what is in it.
func (p parent) openToOthers(user string) bool {
	trusted := []string{user, systemSID, adminsSID, installerSID}
	if !slices.Contains(trusted, p.owner) {
		return true
	}
	// Neither of these is another account: one only hands down, the other is the owner judged above.
	trusted = append(trusted, creatorOwnerSID, ownerRightsSID)
	// Generic write maps to none of these, so only generic all needs mapping.
	replaces := uint32(deleteChild | writeDAC | writeOwner | genericAll)
	if !p.root {
		replaces |= deleteSelf
	}
	return slices.ContainsFunc(p.grants, func(g grant) bool {
		return !g.inheritOnly && g.rights&replaces != 0 && !slices.Contains(trusted, g.sid)
	})
}

// keepPrivate refuses the home at dir unless it is the user's, nobody else can swap it and only its
// owners may open it, setting its access list only when that is wrong. Messages name it named.
func keepPrivate(named, dir string, g guard) error {
	unchecked := func(err error) error {
		return fmt.Errorf("cannot check who may open %s: %w: %s", named, err, elsewhere)
	}
	target, err := g.target(dir)
	if err != nil {
		return unchecked(err)
	}
	// Before any write: someone else's folder is left as it is.
	mine, err := g.owned(target)
	if err != nil {
		return unchecked(err)
	}
	if !mine {
		return fmt.Errorf("%s is owned by another account, so Admiral left it alone: %s", named, elsewhere)
	}
	user, parents, err := g.above(dir, target)
	if err != nil {
		return unchecked(err)
	}
	for _, p := range parents {
		if p.openToOthers(user) {
			return fmt.Errorf("another account can change %s, and so put another folder in the place of %s: remove that account's access to %s, or %s", p.path, named, p.path, elsewhere)
		}
	}
	private, err := g.private(target)
	if err == nil && !private {
		if err := g.set(target); err != nil {
			return fmt.Errorf("cannot keep other accounts out of %s: %w: %s", named, err, elsewhere)
		}
		// Read back: a drive can accept a list and drop it.
		private, err = g.private(target)
		if err == nil && !private {
			return fmt.Errorf("cannot keep other accounts out of %s, because its drive does not keep access lists: %s", named, elsewhere)
		}
	}
	if err != nil {
		return unchecked(err)
	}
	return nil
}
