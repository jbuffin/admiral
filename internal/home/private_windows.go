package home

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/fsguard"
	"github.com/jbuffin/admiral/internal/pathid"
)

const (
	systemSID = "S-1-5-18"
	adminsSID = "S-1-5-32-544"
	// allAccess is FILE_ALL_ACCESS.
	allAccess = 0x1F01FF
	inherit   = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
)

var system = guard{owned: owned, private: private, set: set}

// prepare makes dir if it is missing and closes it to other accounts.
func prepare(dir string) error {
	if err := create(dir); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	return keepPrivate(dir, system)
}

// create makes a missing dir with its access list already on it, so no other account can open it in between.
func create(dir string) error {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		// Cleaned first: the Dir of a path with a trailing separator is that path.
		clean := filepath.Clean(dir)
		if err := os.MkdirAll(filepath.Dir(clean), 0o700); err != nil {
			return err
		}
		sd, _, err := ownersOnly()
		if err != nil {
			return err
		}
		name, err := windows.UTF16PtrFromString(clean)
		if err != nil {
			return err
		}
		attrs := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
		if err := windows.CreateDirectory(name, &attrs); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return err
		}
	}
	// Refuses a file in the way.
	return os.MkdirAll(dir, 0o700)
}

// ownersOnly is the list a home gets, which takes nothing from above and hands down to what is inside, and who it names.
func ownersOnly() (*windows.SECURITY_DESCRIPTOR, []string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, nil, err
	}
	owners := []string{user.User.Sid.String(), systemSID, adminsSID}
	sddl := "D:P"
	for _, sid := range owners {
		sddl += "(A;OICI;FA;;;" + sid + ")"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	return sd, owners, err
}

// The three below follow a junction or symlink: a link's own list guards nothing inside the folder it leads to.

func owned(dir string) bool {
	target, err := pathid.Resolve(dir)
	return err == nil && fsguard.OwnedByCurrentUser(target)
}

func private(dir string) (bool, error) {
	target, err := pathid.Resolve(dir)
	if err != nil {
		return false, err
	}
	sd, err := windows.GetNamedSecurityInfo(target, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false, err
	}
	control, _, err := sd.Control()
	if err != nil {
		return false, err
	}
	dacl, _, err := sd.DACL()
	// No list, or a NULL one, lets everyone in.
	if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) || err == nil && dacl == nil {
		return false, nil
	}
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return false, err
	}
	_, owners, err := ownersOnly()
	if err != nil {
		return false, err
	}
	var named []string
	for i := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return false, err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return false, nil
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		flags := ace.Header.AceFlags & (inherit | windows.INHERIT_ONLY_ACE | windows.NO_PROPAGATE_INHERIT_ACE)
		if !slices.Contains(owners, sid) || uint32(ace.Mask)&allAccess != allAccess || flags != inherit {
			return false, nil
		}
		named = append(named, sid)
	}
	return !slices.ContainsFunc(owners, func(sid string) bool { return !slices.Contains(named, sid) }), nil
}

// set replaces dir's list; Windows carries it down to what is inside, leaving each file's own entries.
func set(dir string) error {
	target, err := pathid.Resolve(dir)
	if err != nil {
		return err
	}
	sd, _, err := ownersOnly()
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(target, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
