package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The whole refusal texts, so no test passes on the wrong one.
func elsewhereAdvice() string { return "Use a checkout elsewhere in your profile folder" }

func argAdvice(name string) string {
	return "Remove or change " + name + " in the dock's or the launch's arguments"
}

func holdsText(subject, advice string) string {
	return "Codex was not launched: " + subject + " is your profile folder or holds it, and Codex's sandbox can be given lasting write access to AppData from there. " + advice
}

func appDataText(subject, advice string) string {
	return "Codex was not launched: " + subject + " is a part of AppData that Codex's sandbox must not be given write access to. " + advice
}

func argHolds(path, name string) string {
	return holdsText(path+" (from "+name+")", argAdvice(name))
}

func argNotWhole(path, name string) string {
	return "Codex was not launched: " + path + " (from " + name + ") is not a whole path, so Admiral can't tell which folder it is. " + argAdvice(name)
}

const (
	unreadableRoots    = "Codex was not launched: Admiral can't read sandbox_workspace_write.writable_roots to check it. Remove it from the dock's or the launch's arguments, or write it as a list of folders"
	permissionsRefused = "Codex was not launched: Admiral can't check Codex permission profiles. Remove default_permissions and permissions from the dock's or the launch's arguments"
)

// wantRefusal checks err against the whole text, and nil for an empty one.
func wantRefusal(t *testing.T, err error, want string) {
	t.Helper()
	got := ""
	if err != nil {
		got = err.Error()
	}
	if got != want {
		t.Errorf("refusal = %q, want %q", got, want)
	}
}

// profileTree is a folder holding a profile with a checkout inside it.
func profileTree(t *testing.T) (top, profile, inside string) {
	t.Helper()
	top = t.TempDir()
	profile = filepath.Join(top, "Profile")
	inside = filepath.Join(profile, "src", "checkout")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	return top, profile, inside
}

func TestWindowsRefusesCodexInTheProfileOrAFolderThatHoldsIt(t *testing.T) {
	top, profile, inside := profileTree(t)
	sep := string(filepath.Separator)
	dirs := map[string]struct {
		dir     string
		refused bool
	}{
		"the profile":                 {profile, true},
		"its parent":                  {top, true},
		"the volume root":             {filepath.VolumeName(top) + sep, true},
		"a trailing separator":        {profile + sep, true},
		"a checkout inside":           {inside, false},
		"a folder beside the profile": {filepath.Join(top, "Other"), false},
		"the profile in another case": {filepath.Join(top, "pROFILE"), true},
		"a symlink to the profile":    {filepath.Join(top, "link"), true},
	}
	if _, err := os.Stat(dirs["the profile in another case"].dir); err != nil {
		delete(dirs, "the profile in another case")
	}
	// Windows lets a standard user make no symlink; the junction test covers links there.
	if err := os.Symlink(profile, dirs["a symlink to the profile"].dir); err != nil {
		delete(dirs, "a symlink to the profile")
	}
	for name, c := range dirs {
		for _, goos := range []string{"windows", "darwin", "linux"} {
			t.Run(name+" on "+goos, func(t *testing.T) {
				want := ""
				if c.refused && goos == "windows" {
					want = holdsText(c.dir, elsewhereAdvice())
				}
				wantRefusal(t, codexProfileRefusal(goos, profile, c.dir, nil), want)
			})
		}
	}
}

func TestWindowsRefusesCodexInAFolderItCannotCheck(t *testing.T) {
	top, profile, _ := profileTree(t)
	dangling := filepath.Join(top, "dangling")
	if err := os.Symlink(filepath.Join(top, "gone"), dangling); err != nil {
		t.Skipf("cannot make a symlink: %v", err)
	}
	err := codexProfileRefusal("windows", profile, dangling, nil)
	head := "Codex was not launched: Admiral can't check " + dangling + " against your profile folder ("
	if err == nil || !strings.HasPrefix(err.Error(), head) || !strings.HasSuffix(err.Error(), "). "+elsewhereAdvice()) {
		t.Errorf("refusal = %v, want %q...", err, head)
	}
}

func TestWindowsRefusesCodexWhenTheProfileIsUnknown(t *testing.T) {
	_, _, inside := profileTree(t)
	wantRefusal(t, codexProfileRefusal("windows", "", inside, nil),
		"Codex was not launched: Admiral can't find your profile folder, so it can't tell whether the launch stays inside it")
}

func TestWindowsRefusesCodexArgumentsThatGiveItTheProfile(t *testing.T) {
	top, profile, inside := profileTree(t)
	roots := func(dirs ...string) string {
		return "sandbox_workspace_write.writable_roots=['" + strings.Join(dirs, "','") + "']"
	}
	up := filepath.Join("..", "..")
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"--add-dir":                 {[]string{"--add-dir", profile}, argHolds(profile, "--add-dir")},
		"--add-dir=":                {[]string{"--add-dir=" + top}, argHolds(top, "--add-dir")},
		"-C":                        {[]string{"-C", profile}, argHolds(profile, "-C")},
		"-C joined":                 {[]string{"-C" + profile}, argHolds(profile, "-C")},
		"-C=":                       {[]string{"-C=" + profile}, argHolds(profile, "-C")},
		"--cd":                      {[]string{"--cd", profile}, argHolds(profile, "--cd")},
		"--cd=":                     {[]string{"--cd=" + profile}, argHolds(profile, "--cd")},
		"writable_roots":            {[]string{"-c", roots(inside, profile)}, argHolds(profile, "writable_roots")},
		"writable_roots joined":     {[]string{"-c" + roots(profile)}, argHolds(profile, "writable_roots")},
		"writable_roots --config":   {[]string{"--config", roots(profile)}, argHolds(profile, "writable_roots")},
		"writable_roots --config=":  {[]string{"--config=" + roots(profile)}, argHolds(profile, "writable_roots")},
		"writable_roots in a table": {[]string{"-c", "sandbox_workspace_write={writable_roots=['" + profile + "']}"}, argHolds(profile, "writable_roots")},
		"the home sign":             {[]string{"--add-dir", "~"}, argHolds("~", "--add-dir")},
		"an earlier value": {[]string{"-c", roots(profile), "-c", `sandbox_workspace_write."writable_roots"=[]`},
			argHolds(profile, "writable_roots")},
		"an earlier table": {[]string{"-c", "sandbox_workspace_write={writable_roots=['" + profile + "']}", "-c", "sandbox_workspace_write={}"},
			argHolds(profile, "writable_roots")},

		"--add-dir relative":          {[]string{"--add-dir", up}, argNotWhole(up, "--add-dir")},
		"--add-dir relative below":    {[]string{"--add-dir", "sub"}, argNotWhole("sub", "--add-dir")},
		"-C relative":                 {[]string{"-C", ".."}, argNotWhole("..", "-C")},
		"--cd relative":               {[]string{"--cd=sub"}, argNotWhole("sub", "--cd")},
		"writable_roots relative":     {[]string{"-c", roots(up)}, argNotWhole(up, "writable_roots")},
		"--add-dir with no value":     {[]string{"--add-dir"}, "Codex was not launched: --add-dir names no folder. " + argAdvice("--add-dir")},
		"--add-dir with an empty one": {[]string{"--add-dir="}, "Codex was not launched: --add-dir names no folder. " + argAdvice("--add-dir")},
		"writable_roots unreadable":   {[]string{"-c", "sandbox_workspace_write.writable_roots=" + profile}, unreadableRoots},
		"a table that cannot be read": {[]string{"-c", "sandbox_workspace_write={writable_roots="}, unreadableRoots},

		"default_permissions":  {[]string{"-c", `default_permissions="t"`}, permissionsRefused},
		"a permission profile": {[]string{"-cpermissions.t={extends=':workspace'}"}, permissionsRefused},
		"the permission table": {[]string{"--config=permissions={}"}, permissionsRefused},
		"a quoted permission":  {[]string{"--config", `"permissions".t.extends=':workspace'`}, permissionsRefused},

		"--add-dir inside":      {[]string{"--add-dir", inside}, ""},
		"-C inside":             {[]string{"-C", inside}, ""},
		"writable_roots inside": {[]string{"-c", roots(inside)}, ""},
		"writable_roots empty":  {[]string{"-c", "sandbox_workspace_write.writable_roots=[]"}, ""},
		"another table setting": {[]string{"-c", "sandbox_workspace_write={network_access=true}"}, ""},
		"another config key":    {[]string{"-c", `approval_policy="never"`}, ""},
		"after --":              {[]string{"--", "--add-dir", profile, "-c", "default_permissions=1"}, ""},
	} {
		// Judged the same with a checkout and, before a clone, without one.
		for when, dir := range map[string]string{"": inside, " before a clone": ""} {
			t.Run(name+when, func(t *testing.T) {
				wantRefusal(t, codexProfileRefusal("windows", profile, dir, c.args), c.want)
				wantRefusal(t, codexProfileRefusal("darwin", profile, dir, c.args), "")
			})
		}
	}
}

func TestWindowsRefusesCodexThePartsOfAppDataThatHoldPrograms(t *testing.T) {
	_, profile, _ := profileTree(t)
	in := func(parts ...string) string {
		dir := filepath.Join(append([]string{profile}, parts...)...)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	dirs := map[string]struct {
		dir     string
		refused bool
	}{
		"AppData":                     {in("AppData"), true},
		"Local":                       {in("AppData", "Local"), true},
		"Roaming":                     {in("AppData", "Roaming"), true},
		"Programs":                    {in("AppData", "Local", "Programs"), true},
		"below Programs":              {in("AppData", "Local", "Programs", "Admiral", "bin"), true},
		"a folder in Temp":            {in("AppData", "Local", "Temp", "x"), false},
		"a name that starts the same": {in("AppData", "Local", "Programs2"), false},
		"a worktree of a home there":  {in("AppData", "Local", ".admiral", "worktrees", "s"), false},
		"a folder in Roaming":         {in("AppData", "Roaming", "work"), false},
		"LocalLow":                    {in("AppData", "LocalLow"), false},
	}
	for name, c := range dirs {
		t.Run(name, func(t *testing.T) {
			asDir, asArg := "", ""
			if c.refused {
				asDir = appDataText(c.dir, elsewhereAdvice())
				asArg = appDataText(c.dir+" (from --add-dir)", argAdvice("--add-dir"))
			}
			wantRefusal(t, codexProfileRefusal("windows", profile, c.dir, nil), asDir)
			wantRefusal(t, codexProfileRefusal("windows", profile, "", []string{"--add-dir", c.dir}), asArg)
			wantRefusal(t, codexProfileRefusal("darwin", profile, c.dir, nil), "")
		})
	}
}
