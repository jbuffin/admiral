package allowrules

// Windows opens one folder under many spellings, and the never list has to see through them.

import (
	"path/filepath"
	"testing"
)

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
	_, adm := admiralDirs(t)
	other := posix(t, filepath.Join(adm, "reports", "beta.json"))
	for name, word := range map[string]string{
		"dot segment": "/." + other,
		"cygdrive":    "/proc/cygdrive" + other,
		"doubled":     "/proc//cygdrive" + other,
	} {
		t.Run(name, func(t *testing.T) {
			refusedIn(t, adm, copilotShell("alpha", "1", "mytool '"+word+"'"), "never list ("+NeverWiring+")")
		})
	}
}

func TestWindowsABracketGlobAboveTheHomeInACommandIsRefused(t *testing.T) {
	dir, adm := admiralDirs(t)
	p := copilotShell("alpha", "1", "mytool '"+posix(t, dir)+"/ad[m]/reports/beta.json'")
	refusedIn(t, adm, p, "never list ("+NeverWiring+")")
}

// The share is this computer's own, so judging it reaches no network.
func TestWindowsAGlobOnAUNCPathInACommandIsRefused(t *testing.T) {
	_, adm := admiralDirs(t)
	p := copilotShell("alpha", "1", "mytool '//localhost/c$/Windows/admiral-test?'")
	refusedIn(t, adm, p, "never list ("+NeverWiring+")")
}

func TestWindowsAnOrdinaryCommandWordIsStillProposed(t *testing.T) {
	// A home on a drive, as these words are.
	_, adm := admiralDirs(t)
	for _, cmd := range []string{
		"pytest tests/x.py::test_a",
		"git show HEAD:src/x",
		"git diff origin/main~1",
		"mytool /p:Configuration=Release",
		"mytool ./data:/data",
		"mytool --url=https://example.com/a",
		"mytool C:/PROGRA~1/Git/x",
		// No real account: one whose profile this user can't open is refused.
		"mytool C:/Users/NOBODY~1/x",
	} {
		if got, refused := Candidates([]Prompt{claude("a", "1", "Bash", cmd)}, nil, adm); len(got) != 1 {
			t.Errorf("%s: candidates %v, refusals %+v, want it proposed", cmd, got, refused)
		}
	}
}

func TestWindowsAHiddenSpellingInACommandWordIsRefused(t *testing.T) {
	_, adm := admiralDirs(t)
	for word, group := range map[string]string{
		"C:/repo/GIT~1/hooks/x":                   NeverWiring,
		"C:/repo/.git./hooks/x":                   NeverWiring,
		"/c/repo/.git./hooks/x":                   NeverWiring,
		"C:/repo/.git::$index_allocation/hooks/x": NeverWiring,
		".git:$I30:$INDEX_ALLOCATION/hooks/x":     NeverWiring,
		"--file=GIT~1/hooks/x":                    NeverWiring,
		"C:/Users/me/CLAUDE~1/x":                  NeverWiring,
		"~/SSH~1/config":                          NeverSecret,
	} {
		t.Run(word, func(t *testing.T) {
			refusedIn(t, adm, claude("a", "1", "Bash", "mytool '"+word+"'"), "never list ("+group+")")
		})
	}
}

// A [ is a legal name, so a junction can hide behind what reads as a glob.
func TestWindowsAJunctionNamedWithABracketIsSeenThrough(t *testing.T) {
	dir, adm := admiralDirs(t)
	inbox, hooks := filepath.Join(adm, "inbox", "alpha"), filepath.Join(dir, "widgets", ".git", "hooks")
	work := filepath.Join(dir, "work")
	mkdir(t, inbox, hooks, work)
	link(t, filepath.Join(inbox, "[l"), hooks)
	link(t, filepath.Join(work, "[l"), adm)
	for name, p := range map[string]Prompt{
		"a write":     copilotWrite("", filepath.Join(inbox, "[l", "pre-commit")),
		"a glob rule": claude("alpha", "1", "Edit", "/"+posix(t, inbox)+"/[l/**"),
		"a command":   copilotShell("alpha", "1", "mytool '"+posix(t, work)+"/[l/reports/beta.json'"),
	} {
		t.Run(name, func(t *testing.T) { refusedIn(t, adm, p, "never list ("+NeverWiring+")") })
	}
	own := filepath.Join(inbox, "[draft].md")
	if got, refused := Candidates([]Prompt{copilotWrite("", own)}, nil, adm); len(got) != 1 {
		t.Errorf("%s: candidates %v, refusals %+v, want it proposed", own, got, refused)
	}
}
