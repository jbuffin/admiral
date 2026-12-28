// What the home's privacy check does with each answer the system can give, on every platform.
package home

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

const (
	theHome = "/srv/admiral/home"
	me      = "S-1-5-21-1-2-3-1001"
	other   = "S-1-5-21-1-2-3-1002"
)

// folder is a home as the system would report it; keeps is whether what set writes is still there afterwards.
type folder struct {
	foreign, private, keeps, codex, restricted     bool
	targetErr, ownerErr, aboveErr, readErr, setErr error
	above                                          []parent
	sets                                           []string
}

func (f *folder) guard() guard {
	return guard{
		target: func(dir string) (string, error) { return dir, f.targetErr },
		owned:  func(string) (bool, error) { return !f.foreign, f.ownerErr },
		codex:  func() bool { return f.codex },
		// A sandbox that runs commands as the user, with fewer rights.
		restricted: func() bool { return f.restricted },
		above:      func(string, string) (string, []parent, error) { return me, f.above, f.aboveErr },
		private:    func(string) (bool, error) { return f.private, f.readErr },
		set: func(dir string) error {
			f.sets = append(f.sets, dir)
			if f.setErr == nil && f.keeps {
				f.private = true
			}
			return f.setErr
		},
	}
}

func refusal(t *testing.T, f *folder, says ...string) {
	t.Helper()
	err := keepPrivate(theHome, theHome, f.guard())
	if err == nil {
		t.Fatal("the home is accepted")
	}
	for _, s := range append([]string{theHome}, says...) {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("the refusal %q does not say %q", err, s)
		}
	}
}

func TestAHomeThatIsAlreadyPrivateIsNotSetAgain(t *testing.T) {
	f := &folder{private: true, keeps: true}
	if err := keepPrivate(theHome, theHome, f.guard()); err != nil {
		t.Fatal(err)
	}
	if len(f.sets) != 0 {
		t.Errorf("set %v on a home that was already private", f.sets)
	}
}

func TestAHomeThatIsNotPrivateIsMadeSo(t *testing.T) {
	f := &folder{keeps: true}
	if err := keepPrivate(theHome, theHome, f.guard()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.sets, []string{theHome}) {
		t.Errorf("set %v, want the home once", f.sets)
	}
}

func TestAHomeThatCannotBeSetIsRefusedWithTheReason(t *testing.T) {
	refusal(t, &folder{setErr: errors.New("access is denied")}, "access is denied")
}

func TestAHomeOnADriveThatDoesNotKeepTheListIsRefused(t *testing.T) {
	refusal(t, &folder{}, "drive", "keep")
}

func TestAHomeWhoseListCannotBeReadIsRefusedWithTheReason(t *testing.T) {
	refusal(t, &folder{readErr: errors.New("incorrect function")}, "incorrect function")
}

func TestAHomeOwnedBySomeoneElseIsRefusedAndLeftAlone(t *testing.T) {
	f := &folder{foreign: true, keeps: true}
	refusal(t, f, "owned")
	if len(f.sets) != 0 {
		t.Errorf("set %v on someone else's folder", f.sets)
	}
}

func TestAHomeWhoseOwnerCannotBeCheckedSaysWhy(t *testing.T) {
	for name, f := range map[string]*folder{
		"the path does not resolve": {targetErr: errors.New("the network path was not found")},
		"the owner cannot be read":  {ownerErr: errors.New("the network path was not found"), foreign: true},
	} {
		t.Run(name, func(t *testing.T) {
			err := keepPrivate(theHome, theHome, f.guard())
			if err == nil {
				t.Fatal("the home is accepted")
			}
			for _, s := range []string{"cannot check who may open " + theHome, "the network path was not found"} {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("the refusal %q does not say %q", err, s)
				}
			}
			if strings.Contains(err.Error(), "owned") {
				t.Errorf("the refusal %q blames an owner nobody read", err)
			}
		})
	}
}

func TestARefusalNamesTheHomeAsConfigured(t *testing.T) {
	f := &folder{foreign: true}
	err := keepPrivate(`\admiral`, theHome, f.guard())
	if err == nil || !strings.Contains(err.Error(), `\admiral is owned`) || strings.Contains(err.Error(), theHome) {
		t.Errorf("the refusal %q does not name the configured path", err)
	}
}

func TestCodexsSandboxAccountIsToldToRunTheCommandOutsideTheSandbox(t *testing.T) {
	unread := errors.New("access is denied")
	for name, f := range map[string]*folder{
		"the home is another account's": {foreign: true},
		"the owner cannot be read":      {ownerErr: unread},
		"the path does not resolve":     {targetErr: unread},
	} {
		t.Run(name, func(t *testing.T) {
			f.codex, f.keeps = true, true
			says := []string{"Codex is running this command as another Windows account", "Admiral refused", "outside Codex's sandbox"}
			if f.ownerErr != nil || f.targetErr != nil {
				says = append(says, unread.Error())
			}
			refusal(t, f, says...)
			err := keepPrivate(theHome, theHome, f.guard())
			if strings.Contains(err.Error(), "ADMIRAL_HOME") || strings.Contains(err.Error(), "\n") {
				t.Errorf("the refusal %q advises moving the home, or is more than one line", err)
			}
			if len(f.sets) != 0 {
				t.Errorf("set %v on a home that is refused", f.sets)
			}
		})
	}
}

// failures are each thing that can fail while the home is checked, with cause as the failure.
func failures(cause error) map[string]*folder {
	return map[string]*folder{
		"the home cannot be set":    {restricted: true, setErr: cause},
		"the list cannot be read":   {restricted: true, readErr: cause},
		"the owner cannot be read":  {restricted: true, ownerErr: cause},
		"the path does not resolve": {restricted: true, targetErr: cause},
		"a folder above is unread":  {restricted: true, aboveErr: cause},
	}
}

func TestASandboxedCommandIsToldToRunOutsideTheSandbox(t *testing.T) {
	denied := fmt.Errorf("access is denied: %w", fs.ErrPermission)
	want := "a sandbox may be keeping this command from " + theHome + ": approve the command to run outside the sandbox (" + denied.Error() + ")"
	for name, f := range failures(denied) {
		t.Run(name, func(t *testing.T) {
			if err := keepPrivate(theHome, theHome, f.guard()); err == nil || err.Error() != want {
				t.Errorf("the refusal = %v, want %q", err, want)
			}
		})
	}
}

func TestASandboxedCommandIsNotBlamedOnTheSandboxForAnotherCause(t *testing.T) {
	for name, f := range failures(errors.New("the drive is not there")) {
		t.Run(name, func(t *testing.T) {
			refusal(t, f, "the drive is not there", elsewhere)
		})
	}
}

func TestASandboxAsAnotherAccountIsStillToldItIsCodex(t *testing.T) {
	refusal(t, &folder{codex: true, restricted: true, ownerErr: errors.New("access is denied")}, "Codex is running this command as another Windows account")
}

func TestAnotherAccountOutsideCodexIsToldOfTheOwnerAsBefore(t *testing.T) {
	f := &folder{foreign: true, keeps: true}
	err := keepPrivate(theHome, theHome, f.guard())
	want := theHome + " is owned by another account, so Admiral left it alone: " + elsewhere
	if err == nil || err.Error() != want {
		t.Errorf("the refusal = %v, want %q", err, want)
	}
}

func TestACommandThatNeverOpensTheHomeIsRefusedOnlyAsCodexsAccountOnAnothersHome(t *testing.T) {
	for name, c := range map[string]struct {
		f       folder
		refused bool
	}{
		"Codex on another account's home": {folder{codex: true, foreign: true}, true},
		"Codex on a home it owns":         {folder{codex: true}, false},
		"another account outside Codex":   {folder{foreign: true}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if err := refuseCodex(theHome, theHome, c.f.guard()); (err != nil) != c.refused {
				t.Errorf("refuseCodex = %v, want refused %v", err, c.refused)
			}
			if len(c.f.sets) != 0 {
				t.Errorf("set %v", c.f.sets)
			}
		})
	}
}

// The sandbox account may be unable even to look at the home, which fails before the owner is read.
func TestAHomeCodexsAccountCannotMakeOrLookAtGetsTheCodexRefusal(t *testing.T) {
	denied := errors.New("mkdir " + theHome + ": access is denied")
	err := createFailed(theHome, denied, (&folder{codex: true}).guard())
	for _, s := range []string{"Codex is running this command as another Windows account", "Admiral refused to open " + theHome, "outside Codex's sandbox"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("the error %q does not say %q", err, s)
		}
	}
	if !errors.Is(err, denied) {
		t.Errorf("the error %q does not carry its cause", err)
	}
}

func TestAHomeAnotherAccountCannotMakeSaysWhyAsBefore(t *testing.T) {
	denied := errors.New("access is denied")
	err := createFailed(theHome, denied, (&folder{}).guard())
	if want := "create " + theHome + ": access is denied"; err.Error() != want || !errors.Is(err, denied) {
		t.Errorf("the error = %q, want %q", err, want)
	}
}

func TestOnlyCodexsSandboxAccountsAreTakenForCodex(t *testing.T) {
	for name, want := range map[string]bool{
		"CodexSandboxOffline": true, "codexsandboxoffline": true, "CodexSandboxOnline": true, "CODEXSANDBOXONLINE": true,
		"codex": false, "CodexSandboxUsers": false, "alex": false, "": false,
	} {
		if got := isCodexAccount(name); got != want {
			t.Errorf("isCodexAccount(%q) = %v, want %v", name, got, want)
		}
	}
}

const (
	changes  = 0x1301BF // Modify: everything but delete child, write DAC and write owner.
	reads    = 0x1200A9
	aboveDir = "/srv/admiral"
	delChild = 0x40
)

func TestWhoMayChangeAFolderAboveTheHome(t *testing.T) {
	granting := func(rights uint32) parent {
		return parent{path: aboveDir, owner: me, grants: []grant{{sid: other, rights: rights}}}
	}
	atRoot := func(p parent) parent { p.root = true; return p }
	for name, c := range map[string]struct {
		folder  parent
		refused bool
	}{
		"another account may delete it":          {granting(0x10000), true},
		"another account may delete inside it":   {granting(delChild), true},
		"another account may rewrite its list":   {granting(0x40000), true},
		"another account may take it":            {granting(0x80000), true},
		"another account has generic all":        {granting(0x10000000), true},
		"another account may modify it":          {granting(changes), true},
		"another account has generic write":      {granting(0x40000000), false},
		"another account may read and add to it": {granting(reads | 0x6), false},
		"another account owns it":                {parent{path: aboveDir, owner: other}, true},
		"delete on a volume root":                {atRoot(granting(changes)), false},
		"delete inside a volume root":            {atRoot(granting(delChild)), true},
		"an entry only for what is made inside":  {parent{path: aboveDir, owner: me, grants: []grant{{sid: other, rights: 0x1F01FF, inheritOnly: true}}}, false},
		"the user, the system and its installer": {parent{path: aboveDir, owner: installerSID, grants: []grant{
			{sid: me, rights: 0x1F01FF}, {sid: systemSID, rights: 0x1F01FF}, {sid: adminsSID, rights: 0x1F01FF},
			{sid: installerSID, rights: 0x1F01FF}, {sid: ownerRightsSID, rights: 0x1F01FF},
		}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := &folder{keeps: true, above: []parent{c.folder}}
			err := keepPrivate(theHome, theHome, f.guard())
			if !c.refused {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("the home is accepted")
			}
			for _, s := range []string{theHome, "another account can change " + aboveDir, "remove that account's access", "ADMIRAL_HOME"} {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("the refusal %q does not say %q", err, s)
				}
			}
			if len(f.sets) != 0 {
				t.Errorf("set %v on a home that is refused", f.sets)
			}
		})
	}
}

func TestAFolderAboveThatCannotBeReadIsRefusedWithTheReason(t *testing.T) {
	f := &folder{keeps: true, aboveErr: errors.New("read who may change /srv: access is denied")}
	refusal(t, f, "/srv: access is denied")
	if len(f.sets) != 0 {
		t.Errorf("set %v on a home that is refused", f.sets)
	}
}

// A program the user will run is replaced by writing to it, which the folders above the home may allow.
func TestAProgramAnotherAccountCanWriteIsReplaceable(t *testing.T) {
	mine := func(path string, grants ...grant) parent { return parent{path: path, owner: me, grants: grants} }
	const write, add, readExecute, genericWrite = 0x2, 0x4, 0x1200a9, 0x40000000
	for name, rights := range map[string]uint32{"write": write, "append": add, "generic write": genericWrite, "full": allAccess} {
		t.Run(name, func(t *testing.T) {
			own := []parent{mine("admiral.exe", grant{sid: other, rights: rights}), mine("bin")}
			if got := replaceable(me, own, nil); !slices.Equal(got, []string{"admiral.exe"}) {
				t.Errorf("replaceable = %v", got)
			}
		})
	}
	own := []parent{mine("admiral.exe", grant{sid: other, rights: readExecute}, grant{sid: me, rights: allAccess})}
	above := []parent{mine("tools", grant{sid: other, rights: add})}
	if got := replaceable(me, own, above); got != nil {
		t.Errorf("replaceable = %v, want nothing: reading it and adding beside its folder replace nothing", got)
	}
	above = []parent{mine("tools", grant{sid: other, rights: deleteChild}), {path: "apps", owner: other}}
	if got := replaceable(me, own, above); !slices.Equal(got, []string{"tools", "apps"}) {
		t.Errorf("replaceable = %v", got)
	}
}
