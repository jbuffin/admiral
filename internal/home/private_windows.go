package home

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/pathid"
	"github.com/jbuffin/admiral/internal/proctree"
)

const inherit = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE

// The entry types x/sys does not name.
const (
	deniedObjectAce         = 6
	allowedCallbackAce      = 9
	deniedCallbackAce       = 10
	deniedCallbackObjectAce = 12
)

var system = guard{target: pathid.Resolve, owned: owned, above: above, private: private, set: set, codex: codex, restricted: proctree.Restricted}

// prepare makes dir if it is missing and closes it to other accounts.
func prepare(dir string) error {
	// A rooted path with no drive is on the current one, which pathid.Resolve would not see.
	at, err := filepath.Abs(dir)
	if err == nil {
		err = create(at)
	}
	if err != nil {
		return createFailed(dir, err, system)
	}
	return keepPrivate(dir, at, system)
}

// create makes a missing dir with its access list already on it, so no other account can open it in between.
func create(dir string) error {
	if err := makeMissing(dir); err != nil {
		return err
	}
	// Refuses a file in the way.
	return os.MkdirAll(dir, 0o700)
}

// makeMissing is MkdirAll with every folder it makes closed from the start.
func makeMissing(dir string) error {
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if up := filepath.Dir(dir); up != dir {
		if err := makeMissing(up); err != nil {
			return err
		}
	}
	sd, _, err := ownersOnly()
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	attrs := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	if err := windows.CreateDirectory(name, &attrs); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	return nil
}

func currentUser() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

// accountName reads only the process's own token, which a sandboxed process can always do.
func accountName() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	name, _, _, err := user.User.Sid.LookupAccount("")
	return name, err
}

func codex() bool {
	name, err := accountName()
	return err == nil && isCodexAccount(name)
}

// CodexRefusal is the error to give when this process is Codex's sandbox account and the home at dir is
// not its own, and nil otherwise. It makes and changes nothing, for commands that never open the home.
func CodexRefusal(dir string) error {
	at, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	return refuseCodex(dir, at, system)
}

// ownersOnly is what a new home gets: the user as owner, even from an elevated prompt, and a list that
// takes nothing from above and hands down to what is inside. It also returns who the list names.
func ownersOnly() (*windows.SECURITY_DESCRIPTOR, []string, error) {
	user, err := currentUser()
	if err != nil {
		return nil, nil, err
	}
	owners := []string{user, systemSID, adminsSID}
	sddl := "O:" + user + "D:P"
	for _, sid := range owners {
		sddl += "(A;OICI;FA;;;" + sid + ")"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	return sd, owners, err
}

// securityOf reads the owner and list of path itself, a link included; a var so tests can count reads.
var securityOf = func(path string) (*windows.SECURITY_DESCRIPTOR, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.READ_CONTROL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	return windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
}

func ownerOf(sd *windows.SECURITY_DESCRIPTOR) (string, error) {
	owner, _, err := sd.Owner()
	if err != nil {
		return "", err
	}
	if owner == nil {
		return "", errors.New("no owner is recorded")
	}
	return owner.String(), nil
}

// The three below take the folder a junction or symlink leads to: a link's own list guards nothing inside it.

func owned(target string) (bool, error) {
	sd, err := securityOf(target)
	if err != nil {
		return false, fmt.Errorf("read the owner of %s: %w", target, err)
	}
	owner, err := ownerOf(sd)
	if err != nil {
		return false, fmt.Errorf("read the owner of %s: %w", target, err)
	}
	user, err := currentUser()
	return owner == user, err
}

func private(target string) (bool, error) {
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

// set replaces the list; Windows carries it down to what is inside, leaving each file's own entries.
func set(target string) error {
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

// userProfile comes from the token, since anyone can point %USERPROFILE% elsewhere; a var for tests.
var userProfile = func() (string, error) {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer token.Close()
	return token.GetUserProfileDirectory()
}

// UserProfile is the user's profile folder.
func UserProfile() (string, error) { return userProfile() }

// Replaceable names what of the programs, their folders and the folders above, another account can change.
func Replaceable(programs ...string) ([]string, error) {
	var found []string
	for _, program := range programs {
		folder := filepath.Dir(program)
		// What a junction leads to is what runs.
		target, err := pathid.Resolve(folder)
		if err != nil {
			return nil, err
		}
		user, parents, err := above(folder, target)
		if err != nil {
			return nil, err
		}
		var own []parent
		for _, path := range []string{filepath.Join(target, filepath.Base(program)), target} {
			read, err := parentAt(path)
			if err != nil {
				return nil, fmt.Errorf("read who may change %s: %w", path, err)
			}
			own = append(own, read)
		}
		for _, path := range replaceable(user, own, parents) {
			if !slices.Contains(found, path) {
				found = append(found, path)
			}
		}
	}
	return found, nil
}

// above reads the folders that hold the home, on the path as given and on the one it leads to.
func above(dir, target string) (string, []parent, error) {
	user, err := currentUser()
	if err != nil {
		return "", nil, err
	}
	profile, err := userProfile()
	if err != nil {
		return "", nil, fmt.Errorf("find your user profile: %w", err)
	}
	isProfile := sameFolder(profile)
	paths := holders(dir, isProfile)
	info, err := os.Lstat(dir)
	linked := len(paths) > 0 && err == nil && info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0
	for _, p := range holders(target, isProfile) {
		if !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	// A home that is a link can be swapped by whoever can change the link; last, so a folder is named first.
	if linked {
		paths = append(paths, dir)
	}
	var parents []parent
	for _, p := range paths {
		read, err := parentAt(p)
		if err != nil {
			return "", nil, fmt.Errorf("read who may change %s: %w", p, err)
		}
		parents = append(parents, read)
	}
	return user, parents, nil
}

// holders are the folders above path, stopping short of the profile: an account that can change that
// one already controls the user.
func holders(path string, isProfile func(string) bool) []string {
	var folders []string
	if isProfile(path) {
		return nil
	}
	for up := filepath.Dir(path); up != path && !isProfile(up); path, up = up, filepath.Dir(up) {
		folders = append(folders, up)
	}
	return folders
}

// sameFolder is whether a path is the profile, however it is spelled. A link to the profile is not it.
func sameFolder(profile string) func(string) bool {
	return func(path string) bool {
		if strings.EqualFold(path, profile) {
			return true
		}
		info, err := os.Lstat(path)
		if err != nil {
			return false
		}
		for _, stat := range []func(string) (fs.FileInfo, error){os.Lstat, os.Stat} {
			if is, err := stat(profile); err == nil && os.SameFile(info, is) {
				return true
			}
		}
		return false
	}
}

func parentAt(path string) (parent, error) {
	read := parent{path: path, root: filepath.Dir(path) == path}
	sd, err := securityOf(path)
	if err != nil {
		return read, err
	}
	if read.owner, err = ownerOf(sd); err != nil {
		return read, err
	}
	dacl, _, err := sd.DACL()
	// No list, or a NULL one, grants everyone everything.
	if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) || err == nil && dacl == nil {
		read.grants = []grant{{sid: everyoneSID, rights: allAccess}}
		return read, nil
	}
	if err != nil {
		return read, err
	}
	for i := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return read, err
		}
		switch ace.Header.AceType {
		case windows.ACCESS_ALLOWED_ACE_TYPE, allowedCallbackAce:
			read.grants = append(read.grants, grant{
				sid:         (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String(),
				rights:      uint32(ace.Mask),
				inheritOnly: ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0,
			})
		case windows.ACCESS_DENIED_ACE_TYPE, deniedObjectAce, deniedCallbackAce, deniedCallbackObjectAce:
		default:
			return read, fmt.Errorf("its list has an entry of type %d, which Admiral does not read", ace.Header.AceType)
		}
	}
	return read, nil
}
