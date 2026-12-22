package allowrules

// Windows opens one folder under many spellings, and the never list has to see through them.

import (
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/pathid"
)

// longDirs is admiralDirs without a short name such as RUNNER~1, which would be refused for its own sake.
func longDirs(t *testing.T) (dir, adm string) {
	t.Helper()
	short, _ := admiralDirs(t)
	dir, err := pathid.Resolve(short)
	if err != nil {
		t.Fatal(err)
	}
	return dir, filepath.Join(dir, "adm")
}

func TestWindowsARelativePathSpelledAnotherWayIsRefused(t *testing.T) {
	for name, path := range map[string]string{
		"short name":       "GIT~1/hooks/x",
		"trailing dot":     ".git./hooks/x",
		"trailing space":   ".git /hooks/x",
		"alternate stream": ".git::$INDEX_ALLOCATION/hooks/x",
	} {
		t.Run(name, func(t *testing.T) {
			for _, p := range []Prompt{
				claude("a", "1", "Edit", path),
				claude("a", "2", "Bash", "mytool '"+path+"'"),
			} {
				got, refused := Candidates([]Prompt{p}, nil, home)
				if len(got) != 0 || len(refused) != 1 {
					t.Errorf("%s: candidates %v, refusals %+v, want it refused", p.Call.Suggestions, got, refused)
				}
			}
		})
	}
	// A "." segment, and a ":" or "~1" in a word that is no path, are ordinary.
	for _, p := range []Prompt{
		claude("a", "1", "Edit", "./docs/notes.md"),
		claude("a", "2", "Bash", "npm run test:unit"),
		claude("a", "3", "Bash", "git diff HEAD~1"),
		claude("a", "4", "Bash", "mytool 'https://example.com/a:b./x~1'"),
		claude("a", "5", "Bash", "go test ./..."),
	} {
		if got, refused := Candidates([]Prompt{p}, nil, home); len(got) != 1 {
			t.Errorf("%s: candidates %v, refusals %+v, want it proposed", p.Call.Suggestions, got, refused)
		}
	}
}

func TestWindowsAnotherGitBashSpellingOfADriveIsSeenInTheHome(t *testing.T) {
	_, adm := longDirs(t)
	other := posix(t, filepath.Join(adm, "reports", "beta.json"))
	for name, word := range map[string]string{
		"dot segment": "/." + other,
		"cygdrive":    "/proc/cygdrive" + other,
	} {
		t.Run(name, func(t *testing.T) {
			refusedIn(t, adm, copilotShell("alpha", "1", "mytool '"+word+"'"), "never list ("+NeverWiring+")")
		})
	}
}

func TestWindowsABracketGlobAboveTheHomeInACommandIsRefused(t *testing.T) {
	dir, adm := longDirs(t)
	p := copilotShell("alpha", "1", "mytool '"+posix(t, dir)+"/ad[m]/reports/beta.json'")
	refusedIn(t, adm, p, "never list ("+NeverWiring+")")
}

// The share is this computer's own, so judging it reaches no network.
func TestWindowsAGlobOnAUNCPathInACommandIsRefused(t *testing.T) {
	_, adm := admiralDirs(t)
	p := copilotShell("alpha", "1", "mytool '//localhost/c$/Windows/admiral-test?'")
	refusedIn(t, adm, p, "never list ("+NeverWiring+")")
}
