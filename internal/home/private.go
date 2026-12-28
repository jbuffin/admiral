package home

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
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
	// codex says the process runs as an account of Codex's Windows sandbox.
	codex func() bool
	// restricted is whether a sandbox has cut down the rights this process runs with.
	restricted func() bool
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
func (p parent) openToOthers(user string) bool { return p.allowsOthers(user, 0) }

// replaceable names what lets another account swap a program: own are the program and its folder, which
// writing to is enough for, and above are the folders that hold that one.
func replaceable(user string, own, above []parent) []string {
	const writeData, appendData, genericWrite = 0x2, 0x4, 0x40000000
	var open []string
	for _, p := range own {
		if p.allowsOthers(user, writeData|appendData|genericWrite) {
			open = append(open, p.path)
		}
	}
	for _, p := range above {
		if p.openToOthers(user) {
			open = append(open, p.path)
		}
	}
	return open
}

// allowsOthers is openToOthers with more rights counted as replacing.
func (p parent) allowsOthers(user string, more uint32) bool {
	trusted := []string{user, systemSID, adminsSID, installerSID}
	if !slices.Contains(trusted, p.owner) {
		return true
	}
	// Neither of these is another account: one only hands down, the other is the owner judged above.
	trusted = append(trusted, creatorOwnerSID, ownerRightsSID)
	// Generic write maps to none of these, so only generic all needs mapping.
	replaces := more | deleteChild | writeDAC | writeOwner | genericAll
	if !p.root {
		replaces |= deleteSelf
	}
	return slices.ContainsFunc(p.grants, func(g grant) bool {
		return !g.inheritOnly && g.rights&replaces != 0 && !slices.Contains(trusted, g.sid)
	})
}

// isCodexAccount is whether name is one of the accounts Codex's elevated Windows sandbox runs commands as.
func isCodexAccount(name string) bool {
	return strings.EqualFold(name, "CodexSandboxOffline") || strings.EqualFold(name, "CodexSandboxOnline")
}

// blamesSandbox is whether cause is one a restricted token gives: a refused permission.
func blamesSandbox(cause error, g guard) bool {
	return errors.Is(cause, fs.ErrPermission) && g.restricted()
}

// sandboxed is for a sandbox running commands as the user, which moving the home would not help.
func sandboxed(named string, cause error) error {
	return fmt.Errorf("a sandbox may be keeping this command from %s: approve the command to run outside the sandbox (%w)", named, cause)
}

func unchecked(named string, err error, g guard) error {
	if blamesSandbox(err, g) {
		return sandboxed(named, err)
	}
	return fmt.Errorf("cannot check who may open %s: %w: %s", named, err, elsewhere)
}

// codexRefused is for Codex's sandbox account, which moving the home would not help; cause is what failed,
// nil when the owner was read.
func codexRefused(named string, cause error) error {
	said := "Codex is running this command as another Windows account, so Admiral refused to open " + named
	const approve = "approve the command to run outside Codex's sandbox"
	if cause != nil {
		return fmt.Errorf("%s: %w: %s", said, cause, approve)
	}
	return fmt.Errorf("%s: %s", said, approve)
}

// usersOwn is the folder dir leads to, refused unless it is the user's.
func usersOwn(named, dir string, g guard) (string, error) {
	target, err := g.target(dir)
	mine := false
	if err == nil {
		mine, err = g.owned(target)
	}
	switch {
	case err == nil && mine:
		return target, nil
	case g.codex():
		return "", codexRefused(named, err)
	case err != nil:
		return "", unchecked(named, err, g)
	}
	return "", fmt.Errorf("%s is owned by another account, so Admiral left it alone: %s", named, elsewhere)
}

// createFailed is the error for a home that could not be made or looked at, before keepPrivate ran.
func createFailed(dir string, err error, g guard) error {
	if g.codex() {
		return codexRefused(dir, err)
	}
	return fmt.Errorf("create %s: %w", dir, err)
}

// refuseCodex is usersOwn asked only of Codex's sandbox account.
func refuseCodex(named, dir string, g guard) error {
	if !g.codex() {
		return nil
	}
	_, err := usersOwn(named, dir, g)
	return err
}

// keepPrivate refuses the home at dir unless it is the user's, nobody else can swap it and only its
// owners may open it, setting its access list only when that is wrong. Messages name it named.
func keepPrivate(named, dir string, g guard) error {
	// Before any write: someone else's folder is left as it is.
	target, err := usersOwn(named, dir, g)
	if err != nil {
		return err
	}
	user, parents, err := g.above(dir, target)
	if err != nil {
		return unchecked(named, err, g)
	}
	for _, p := range parents {
		if p.openToOthers(user) {
			return fmt.Errorf("another account can change %s, and so put another folder in the place of %s: remove that account's access to %s, or %s", p.path, named, p.path, elsewhere)
		}
	}
	private, err := g.private(target)
	if err == nil && !private {
		if err := g.set(target); err != nil {
			if blamesSandbox(err, g) {
				return sandboxed(named, err)
			}
			return fmt.Errorf("cannot keep other accounts out of %s: %w: %s", named, err, elsewhere)
		}
		// Read back: a drive can accept a list and drop it.
		private, err = g.private(target)
		if err == nil && !private {
			return fmt.Errorf("cannot keep other accounts out of %s, because its drive does not keep access lists: %s", named, elsewhere)
		}
	}
	if err != nil {
		return unchecked(named, err, g)
	}
	return nil
}
