// The access list Resolve leaves on a real Windows folder.
package home

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/pathid"
	"github.com/jbuffin/admiral/internal/testexe"
)

const fullAccess = 0x1F01FF

func userSID(t *testing.T) string {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	return user.User.Sid.String()
}

// Codex's sandbox account is known by the name on the process's token.
func TestTheAccountNameIsTheTokensUsers(t *testing.T) {
	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	name, err := accountName()
	if want := current.Username[strings.LastIndex(current.Username, `\`)+1:]; err != nil || !strings.EqualFold(name, want) {
		t.Errorf("accountName() = %q, %v, want %q", name, err, want)
	}
}

// setList replaces path's access list; an empty sddl leaves a NULL list, which lets everyone in.
func setList(t *testing.T, path, sddl string) {
	t.Helper()
	var dacl *windows.ACL
	if sddl != "" {
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatal(err)
		}
		if dacl, _, err = sd.DACL(); err != nil {
			t.Fatal(err)
		}
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}

// openToEveryone gives dir a list that everything made inside it inherits, with Everyone on it.
func openToEveryone(t *testing.T, dir string) {
	t.Helper()
	setList(t, dir, "D:(A;OICI;FA;;;"+userSID(t)+")(A;OICI;FA;;;WD)")
}

// looseDir is a folder of this user's that Everyone can read, as can whatever is made in it. Everyone
// may not change it, or no home below it would be accepted.
func looseDir(t *testing.T) string {
	t.Helper()
	if err := testexe.OwnNewFiles(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	setList(t, dir, "D:(A;OICI;FA;;;"+userSID(t)+")(A;OICI;0x1200a9;;;WD)")
	return dir
}

// access is who path's list names, what each may do to path itself, and whether it takes nothing from above.
func access(t *testing.T, path string) (who []string, may map[string]uint32, protected bool) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if dacl == nil {
		t.Fatalf("%s has no access list, so everyone may do anything to it", path)
	}
	may = map[string]uint32{}
	for i := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			t.Fatal(err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			t.Fatalf("%s has an entry of type %d, want only grants", path, ace.Header.AceType)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE == 0 {
			may[sid] |= uint32(ace.Mask)
		} else {
			may[sid] |= 0
		}
	}
	return slices.Sorted(maps.Keys(may)), may, control&windows.SE_DACL_PROTECTED != 0
}

// wantOnlyOwners fails unless the user, SYSTEM and Administrators each have full access to path and nobody else is named.
func wantOnlyOwners(t *testing.T, path string) (protected bool) {
	t.Helper()
	want := []string{userSID(t), "S-1-5-18", "S-1-5-32-544"}
	slices.Sort(want)
	who, may, protected := access(t, path)
	if !slices.Equal(who, want) {
		t.Errorf("%s names %v, want only %v", path, who, want)
	}
	for _, sid := range want {
		if may[sid]&fullAccess != fullAccess {
			t.Errorf("%s gives %s access %#x, want full", path, sid, may[sid])
		}
	}
	return protected
}

func wantPrivateHome(t *testing.T, dir string) {
	t.Helper()
	if !wantOnlyOwners(t, dir) {
		t.Errorf("%s still takes entries from the folder above", dir)
	}
}

func resolve(t *testing.T) string {
	t.Helper()
	dir, err := Resolve()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestWindowsANewDefaultHomeIsReadableOnlyByItsOwners(t *testing.T) {
	profile := looseDir(t)
	testexe.SetHome(t, profile)
	t.Setenv("ADMIRAL_HOME", "")
	dir := resolve(t)
	if want := filepath.Join(profile, ".admiral"); dir != want {
		t.Fatalf("home %s, want %s", dir, want)
	}
	wantPrivateHome(t, dir)
	file, sub := filepath.Join(dir, "devices.json"), filepath.Join(dir, "logs")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	wantOnlyOwners(t, file)
	wantOnlyOwners(t, sub)
}

func TestWindowsAnExistingHomeAndItsFilesAreMadePrivate(t *testing.T) {
	dir := filepath.Join(looseDir(t), "home")
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(logs, "admiral.log")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIRAL_HOME", dir)
	resolve(t)
	wantPrivateHome(t, dir)
	wantOnlyOwners(t, file)
}

func TestWindowsAHomeIsSetOnlyWhenItIsWrong(t *testing.T) {
	dir := filepath.Join(looseDir(t), "home")
	t.Setenv("ADMIRAL_HOME", dir)
	resolve(t)
	wantPrivateHome(t, dir)

	was := system
	t.Cleanup(func() { system = was })
	sets := 0
	system.set = func(d string) error { sets++; return was.set(d) }
	resolve(t)
	if sets != 0 {
		t.Errorf("a home that was already private was set %d times", sets)
	}

	openToEveryone(t, dir)
	resolve(t)
	if sets != 1 {
		t.Errorf("a home opened to Everyone was set %d times, want 1", sets)
	}
	wantPrivateHome(t, dir)
}

func TestWindowsAHomeWithNoAccessListIsMadePrivate(t *testing.T) {
	dir := filepath.Join(looseDir(t), "home")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	setList(t, dir, "")
	t.Setenv("ADMIRAL_HOME", dir)
	resolve(t)
	wantPrivateHome(t, dir)
}

func TestWindowsAHomeThatCannotBeSetIsRefused(t *testing.T) {
	dir := filepath.Join(looseDir(t), "home")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIRAL_HOME", dir)
	was := system
	t.Cleanup(func() { system = was })
	system.set = func(string) error { return errors.New("access is denied") }
	_, err := Resolve()
	if err == nil {
		t.Fatal("a home that could not be made private is accepted")
	}
	if !strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), "access is denied") {
		t.Errorf("the refusal %q does not name the folder and the reason", err)
	}
}

func TestWindowsAHomeThatIsAJunctionHasItsFolderMadePrivate(t *testing.T) {
	base := looseDir(t)
	target, link := filepath.Join(base, "target"), filepath.Join(base, "home")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
	t.Setenv("ADMIRAL_HOME", link)
	resolve(t)
	wantPrivateHome(t, target)
}

// A home can name only its owners and still not be private.
func TestWindowsAHomeThatOnlyLooksPrivateIsMadePrivate(t *testing.T) {
	owners := []string{userSID(t), "SY", "BA"}
	grant := func(flags string) string {
		list := "D:"
		for _, sid := range owners {
			list += "(A;" + flags + ";FA;;;" + sid + ")"
		}
		return list
	}
	for name, arrange := range map[string]func(parent, dir string){
		"it takes its entries from above": func(parent, dir string) {
			setList(t, parent, grant("OICI"))
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"its contents inherit nothing": func(_, dir string) {
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			setList(t, dir, grant(""))
		},
	} {
		t.Run(name, func(t *testing.T) {
			parent := looseDir(t)
			dir := filepath.Join(parent, "home")
			arrange(parent, dir)
			t.Setenv("ADMIRAL_HOME", dir)
			resolve(t)
			wantPrivateHome(t, dir)
			file := filepath.Join(dir, "devices.json")
			if err := os.WriteFile(file, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			wantOnlyOwners(t, file)
		})
	}
}

// The Windows folder belongs to the system's installer, not to the user the tests run as.
func TestWindowsAHomeOwnedBySomeoneElseIsRefused(t *testing.T) {
	dir := os.Getenv("SystemRoot")
	t.Setenv("ADMIRAL_HOME", dir)
	was := system
	t.Cleanup(func() { system = was })
	sets := 0
	system.set = func(string) error { sets++; return nil }
	_, err := Resolve()
	if err == nil {
		t.Fatal("someone else's folder is accepted as the home")
	}
	if !strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), "owned") {
		t.Errorf("the refusal %q does not name the folder and its owner", err)
	}
	if sets != 0 {
		t.Errorf("someone else's folder was set %d times", sets)
	}
}

func TestWindowsARootedHomeWithNoDriveIsTheOneOnTheCurrentDrive(t *testing.T) {
	dir := filepath.Join(looseDir(t), "home")
	// The working folder's drive is the one a rooted path means.
	t.Chdir(t.TempDir())
	rooted := dir[len(filepath.VolumeName(dir)):]
	t.Setenv("ADMIRAL_HOME", rooted)
	if got := resolve(t); got != rooted {
		t.Errorf("home %s, want the configured %s", got, rooted)
	}
	wantPrivateHome(t, dir)
}

// From an elevated prompt the default owner is Administrators, which Admiral would then refuse.
func TestWindowsANewFolderNamesTheUserAsOwner(t *testing.T) {
	sd, _, err := ownersOnly()
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		t.Fatalf("the descriptor names no owner: %v", err)
	}
	if owner.String() != userSID(t) {
		t.Errorf("owner %s, want the user", owner)
	}
}

func TestWindowsMissingFoldersAboveAHomeAreMadePrivate(t *testing.T) {
	base := looseDir(t)
	dir := filepath.Join(base, "a", "b", "home")
	t.Setenv("ADMIRAL_HOME", dir)
	resolve(t)
	for _, made := range []string{filepath.Join(base, "a"), filepath.Join(base, "a", "b"), dir} {
		wantPrivateHome(t, made)
	}
}

func mkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func junction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
}

// refusedFor resolves the home at dir and fails unless it is refused for another account's hold on open.
func refusedFor(t *testing.T, dir, open string) {
	t.Helper()
	t.Setenv("ADMIRAL_HOME", dir)
	_, err := Resolve()
	if err == nil {
		t.Fatalf("a home that another account can swap through %s is accepted", open)
	}
	if !strings.Contains(err.Error(), "another account can change") || !strings.Contains(err.Error(), `\`+filepath.Base(open)+", and so put") {
		t.Errorf("the refusal %q does not name %s", err, open)
	}
}

func TestWindowsAHomeUnderAFolderAnotherAccountCanChangeIsRefused(t *testing.T) {
	open := mkdir(t, filepath.Join(looseDir(t), "open"))
	dir := mkdir(t, filepath.Join(open, "home"))
	openToEveryone(t, open)
	before, _, _ := access(t, dir)
	refusedFor(t, dir, open)
	if after, _, protected := access(t, dir); protected || !slices.Equal(after, before) {
		t.Errorf("a refused home's list changed from %v to %v", before, after)
	}
}

func TestWindowsAnEntryOnlyForWhatIsInsideAFolderAboveIsIgnored(t *testing.T) {
	above := mkdir(t, filepath.Join(looseDir(t), "above"))
	setList(t, above, "D:(A;OICI;FA;;;"+userSID(t)+")(A;OICIIO;FA;;;WD)")
	dir := filepath.Join(above, "home")
	t.Setenv("ADMIRAL_HOME", dir)
	resolve(t)
	wantPrivateHome(t, dir)
}

func TestWindowsAJunctionKeptOrLeadingWhereAnotherAccountCanChangeIsRefused(t *testing.T) {
	for _, name := range []string{"the link is in an open folder", "the target is in an open folder"} {
		t.Run(name, func(t *testing.T) {
			base := looseDir(t)
			open, closed := mkdir(t, filepath.Join(base, "open")), mkdir(t, filepath.Join(base, "closed"))
			linkIn, targetIn := open, closed
			if name == "the target is in an open folder" {
				linkIn, targetIn = closed, open
			}
			target, link := mkdir(t, filepath.Join(targetIn, "target")), filepath.Join(linkIn, "home")
			openToEveryone(t, open)
			junction(t, link, target)
			refusedFor(t, link, open)
		})
	}
}

func TestWindowsTheFolderAboveTheDefaultHomeIsNotRead(t *testing.T) {
	profile := looseDir(t)
	testexe.SetHome(t, profile)
	t.Setenv("ADMIRAL_HOME", "")
	wasProfile, wasRead := userProfile, securityOf
	t.Cleanup(func() { userProfile, securityOf = wasProfile, wasRead })
	userProfile = func() (string, error) { return profile, nil }
	var read []string
	securityOf = func(path string) (*windows.SECURITY_DESCRIPTOR, error) {
		read = append(read, path)
		return wasRead(path)
	}
	resolve(t)
	if len(read) != 1 {
		t.Errorf("read %v, want only the home", read)
	}
}

func TestWindowsTheTokenNamesTheUsersProfile(t *testing.T) {
	profile, err := userProfile()
	if err != nil {
		t.Fatal(err)
	}
	if !sameFolder(profile)(os.Getenv("USERPROFILE")) {
		t.Errorf("profile %s, want %s", profile, os.Getenv("USERPROFILE"))
	}
}

// The installer owns Windows' folders, so a home under one must not be refused for that owner.
func TestWindowsTheSystemFolderBelongsToTheInstaller(t *testing.T) {
	read, err := parentAt(os.Getenv("SystemRoot"))
	if err != nil {
		t.Fatal(err)
	}
	if read.owner != installerSID {
		t.Errorf("owner %s, want %s", read.owner, installerSID)
	}
}

func TestAProgramEveryoneCanWriteIsNamedAsReplaceable(t *testing.T) {
	program := filepath.Join(looseDir(t), "admiral.exe")
	if err := os.WriteFile(program, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if open, err := Replaceable(program); err != nil || len(open) != 0 {
		t.Fatalf("open = %v, %v", open, err)
	}
	setList(t, program, "D:(A;;FA;;;"+userSID(t)+")(A;;0x2;;;WD)")
	if open, err := Replaceable(program); err != nil || !slices.Equal(open, []string{program}) {
		t.Errorf("open = %v, %v", open, err)
	}
}

func TestAProgramBehindAJunctionIsJudgedWhereItIs(t *testing.T) {
	dir := looseDir(t)
	real, link := filepath.Join(dir, "real"), filepath.Join(dir, "current")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "admiral.exe"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, real).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
	openToEveryone(t, real)
	open, err := Replaceable(filepath.Join(link, "admiral.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(open, func(p string) bool {
		same, _ := pathid.Same(p, real)
		return same
	}) {
		t.Errorf("open = %v, want %s", open, real)
	}
}

func TestTheUserProfileIsNotTakenFromTheEnvironment(t *testing.T) {
	elsewhere := t.TempDir()
	t.Setenv("USERPROFILE", elsewhere)
	got, err := UserProfile()
	if err != nil || got == "" || strings.EqualFold(got, elsewhere) {
		t.Errorf("UserProfile() = %q, %v; want the token's profile", got, err)
	}
}
