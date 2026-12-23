package allowrules

// Claude's //c/ rules and Git Bash /c/ paths are judged against the real folder on Windows.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// posix spells C:\x as /c/x, the form Claude Code and Git Bash use.
func posix(t *testing.T, p string) string {
	t.Helper()
	vol := filepath.VolumeName(p)
	if len(vol) != 2 {
		t.Fatalf("%s is not on a drive", p)
	}
	return "/" + strings.ToLower(vol[:1]) + filepath.ToSlash(p[2:])
}

func mkdir(t *testing.T, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func link(t *testing.T, junction, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, target).CombinedOutput(); err != nil {
		t.Fatalf("cannot create a junction: %v: %s", err, out)
	}
}

// admiralDirs is a folder holding Admiral's home, named so that no never-list mark matches it.
func admiralDirs(t *testing.T) (dir, adm string) {
	t.Helper()
	dir = t.TempDir()
	adm = filepath.Join(dir, "adm")
	mkdir(t, filepath.Join(adm, "reports"), filepath.Join(adm, "inbox"))
	return dir, adm
}

func proposedVerbatim(t *testing.T, adm, content string) {
	t.Helper()
	got, refused := Candidates([]Prompt{claude("alpha", "1", "Edit", content)}, nil, adm)
	if len(got) != 1 || got[0].Rule.Rule != "Edit("+content+")" {
		t.Errorf("%s: candidates %v, refusals %+v, want it proposed as it is spelled", content, got, refused)
	}
}

// refusedIn wants p refused, for a reason holding want when want is set.
func refusedIn(t *testing.T, adm string, p Prompt, want string) {
	t.Helper()
	got, refused := Candidates([]Prompt{p}, nil, adm)
	if len(got) != 0 || len(refused) != 1 || !strings.Contains(refused[0].Reason, want) {
		t.Errorf("%s: candidates %v, refusals %+v, want it refused with %q", p.Call.Suggestions, got, refused, want)
	}
}

func TestWindowsADriveRuleForTheShipsOwnFileIsProposedVerbatim(t *testing.T) {
	_, adm := admiralDirs(t)
	own := posix(t, filepath.Join(adm, "reports", "alpha.json"))
	for name, content := range map[string]string{
		"lower drive": "/" + own,
		"upper drive": "//" + strings.ToUpper(own[1:2]) + own[2:],
		"other case":  "//" + own[1:2] + strings.ToUpper(own[2:]),
	} {
		t.Run(name, func(t *testing.T) { proposedVerbatim(t, adm, content) })
	}
}

func TestWindowsADriveRuleIsJudgedAgainstTheRealFolder(t *testing.T) {
	dir, adm := admiralDirs(t)
	junction := filepath.Join(dir, "junction")
	link(t, junction, adm)
	for name, p := range map[string]string{
		"another ship":           filepath.Join(adm, "reports", "beta.json"),
		"through a junction":     filepath.Join(junction, "reports", "alpha.json"),
		"admiral session":        filepath.Join(adm, "inbox", "_admiral", "p.json"),
		"glob past the junction": filepath.Join(junction, "inbox", "alpha") + `\**`,
	} {
		t.Run(name, func(t *testing.T) {
			refusedIn(t, adm, claude("alpha", "1", "Edit", "/"+posix(t, p)), "never list ("+NeverWiring+")")
		})
	}
}

func TestWindowsAGlobInTheShipsInboxIsProposed(t *testing.T) {
	for name, made := range map[string]bool{"inbox exists": true, "inbox not made yet": false} {
		t.Run(name, func(t *testing.T) {
			_, adm := admiralDirs(t)
			inbox := filepath.Join(adm, "inbox", "alpha")
			if made {
				mkdir(t, inbox)
			}
			for _, glob := range []string{"**", "*.md", `sub\**`} {
				p := inbox + `\` + glob
				for _, content := range []string{"/" + posix(t, p), p, filepath.ToSlash(p)} {
					proposedVerbatim(t, adm, content)
				}
			}
		})
	}
}

func TestWindowsAGlobThatCanLeaveTheShipsFilesIsRefused(t *testing.T) {
	dir, adm := admiralDirs(t)
	inbox, away, gone := filepath.Join(adm, "inbox", "alpha"), filepath.Join(dir, "away"), filepath.Join(dir, "gone")
	mkdir(t, inbox, away, gone)
	link(t, filepath.Join(inbox, "out"), away)
	link(t, filepath.Join(inbox, "dangling"), gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	own := posix(t, filepath.Join(adm, "reports", "alpha.json"))
	for name, content := range map[string]string{
		"drive":              "//*" + own[2:],
		"part of the home":   "/" + posix(t, dir) + "/ad*/reports/alpha.json",
		"ship segment":       "/" + posix(t, adm) + "/inbox/*/x.md",
		"junction leads out": "/" + posix(t, inbox) + "/out/**",
		"junction dangles":   "/" + posix(t, inbox) + "/dangling/**",
		"dot dot after":      "/" + posix(t, inbox) + "/**/../../beta/x.md",
		"no such drive":      "//" + unusedDrive(t) + "/adm/reports/**",
	} {
		t.Run(name, func(t *testing.T) {
			refusedIn(t, adm, claude("alpha", "1", "Edit", content), "")
		})
	}
}

func unusedDrive(t *testing.T) string {
	t.Helper()
	for c := 'q'; c <= 'z'; c++ {
		if _, err := os.Stat(string(c) + `:\`); os.IsNotExist(err) {
			return string(c)
		}
	}
	t.Fatal("every drive letter from q to z is mapped")
	return ""
}

func TestWindowsANativePathRuleIsJudgedAsAnAbsolutePath(t *testing.T) {
	dir, adm := admiralDirs(t)
	outside := filepath.Join(dir, "elsewhere", "note.md")
	for _, content := range []string{outside, filepath.ToSlash(outside)} {
		t.Run(content, func(t *testing.T) {
			refusedIn(t, adm, claude("alpha", "1", "Edit", content), "never list ("+NeverOutside+")")
		})
	}
	own := filepath.Join(adm, "reports", "alpha.json")
	for _, content := range []string{own, filepath.ToSlash(own)} {
		t.Run(content, func(t *testing.T) { proposedVerbatim(t, adm, content) })
	}
}

func TestWindowsAGlobAboveTheHomeInACommandIsRefused(t *testing.T) {
	dir, adm := admiralDirs(t)
	p := copilotShell("alpha", "1", "mytool "+posix(t, dir)+"/ad?/reports/beta.json")
	refusedIn(t, adm, p, "never list ("+NeverWiring+")")
}

func TestWindowsAGitBashPathInACommandIsSeenInTheHome(t *testing.T) {
	_, adm := admiralDirs(t)
	for _, p := range []string{
		filepath.Join(adm, "reports", "beta.json"),
		filepath.Join(adm, "inbox", "_admiral", "p.json"),
	} {
		low := posix(t, p)
		for _, word := range []string{low, "/" + strings.ToUpper(low[1:2]) + low[2:]} {
			t.Run(word, func(t *testing.T) {
				refusedIn(t, adm, claude("alpha", "1", "Bash", "mytool '"+word+"'"), "never list ("+NeverWiring+")")
			})
		}
	}
	own := claude("alpha", "1", "Bash", "mytool '"+posix(t, filepath.Join(adm, "reports", "alpha.json"))+"'")
	if got, refused := Candidates([]Prompt{own}, nil, adm); len(got) != 1 {
		t.Errorf("own report: candidates %v, refusals %+v, want it proposed", got, refused)
	}
}
