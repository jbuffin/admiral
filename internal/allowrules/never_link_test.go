//go:build !windows

package allowrules

// Admiral's home is judged by where a path leads, not by how it is spelled.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/permlog"
)

// linkedHome is a home folder, and a link to it, neither carrying a mark of the never list in its name.
func linkedHome(t *testing.T) (dir, real, link string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, link = filepath.Join(dir, "adm"), filepath.Join(dir, "link")
	mkdirAll(t, filepath.Join(real, "inbox", "alpha"))
	mkdirAll(t, filepath.Join(real, "reports"))
	symlink(t, real, link)
	return dir, real, link
}

func mkdirAll(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o700); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func readBy(path string) Prompt { return claude("alpha", "1", "Bash", "mytool '"+path+"'") }

func refusedIn(t *testing.T, home string, p Prompt) {
	t.Helper()
	if got, refused := Candidates([]Prompt{p}, nil, home); len(got) != 0 || len(refused) != 1 {
		t.Errorf("%s: candidates %v, refusals %+v, want it refused", p.Call.Suggestions, got, refused)
	}
}

func TestAPathThroughALinkIntoTheHomeIsRefused(t *testing.T) {
	_, real, link := linkedHome(t)
	for name, c := range map[string]struct{ home, path string }{
		"through a link":               {real, link + "/inbox/_admiral/p.json"},
		"real path, home given linked": {link, real + "/inbox/_admiral/p.json"},
		"another ship's report":        {real, link + "/reports/beta.json"},
	} {
		t.Run(name, func(t *testing.T) { refusedIn(t, c.home, readBy(c.path)) })
	}
}

func TestALinkInTheShipsInboxDoesNotOpenTheRestOfTheHome(t *testing.T) {
	_, real, _ := linkedHome(t)
	symlink(t, real, filepath.Join(real, "inbox", "alpha", "up"))
	refusedIn(t, real, readBy(real+"/inbox/alpha/up/reports/beta.json"))
}

func TestAPathThatCannotBeResolvedIsRefused(t *testing.T) {
	dir, real, _ := linkedHome(t)
	symlink(t, filepath.Join(dir, "gone"), filepath.Join(dir, "dangling"))
	refusedIn(t, real, readBy(dir+"/dangling/x.json"))
}

// The home is canonical, so the ship's own files are its own however either is spelled.
func TestTheShipsOwnReportIsItsOwnThroughALink(t *testing.T) {
	_, real, link := linkedHome(t)
	for name, c := range map[string]struct{ home, path string }{
		"home given linked": {link, real + "/reports/alpha.json"},
		"path given linked": {real, link + "/reports/alpha.json"},
	} {
		t.Run(name, func(t *testing.T) {
			p := allowed("alpha", "1", "copilot", permlog.Call{Tool: "write", Kind: "write", Paths: []string{c.path}})
			if got, refused := Candidates([]Prompt{p}, nil, c.home); len(got) != 1 {
				t.Errorf("candidates %v, refusals %+v, want the report write proposed", got, refused)
			}
		})
	}
}
