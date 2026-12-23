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

// A home given through a link still knows the ship's own report, however the report is spelled under it.
func TestTheShipsOwnReportIsItsOwnUnderAHomeGivenThroughALink(t *testing.T) {
	_, real, link := linkedHome(t)
	for name, path := range map[string]string{
		"spelled under the real home": real + "/reports/alpha.json",
		"spelled under the link":      link + "/reports/alpha.json",
	} {
		t.Run(name, func(t *testing.T) {
			p := allowed("alpha", "1", "copilot", permlog.Call{Tool: "write", Kind: "write", Paths: []string{path}})
			if got, refused := Candidates([]Prompt{p}, nil, link); len(got) != 1 {
				t.Errorf("candidates %v, refusals %+v, want the report write proposed", got, refused)
			}
		})
	}
}

// A link outside the home can be pointed elsewhere after its rule is saved, so it is never the ship's own.
func TestALinkIntoTheShipsOwnPathsIsNotItsOwn(t *testing.T) {
	dir, real, _ := linkedHome(t)
	in := filepath.Join(dir, "in")
	symlink(t, filepath.Join(real, "inbox", "alpha"), in)
	write := func(path string) Prompt {
		return allowed("alpha", "1", "copilot", permlog.Call{Tool: "write", Kind: "write", Paths: []string{path}})
	}
	for name, p := range map[string]Prompt{
		"report":          write(filepath.Join(dir, "link", "reports", "alpha.json")),
		"authorized_keys": write(in + "/authorized_keys"),
		".zshrc":          write(in + "/.zshrc"),
		"Edit":            claude("alpha", "1", "Edit", "/"+in+"/**"),
	} {
		t.Run(name, func(t *testing.T) { refusedIn(t, real, p) })
	}
}

func TestAPathInTheHomeThatALinkTakesOutIsRefused(t *testing.T) {
	dir, real, _ := linkedHome(t)
	mkdirAll(t, filepath.Join(dir, "elsewhere"))
	symlink(t, filepath.Join(dir, "elsewhere"), filepath.Join(real, "crew"))
	symlink(t, filepath.Join(dir, "elsewhere", "config.json"), filepath.Join(real, "config.json"))
	if err := os.WriteFile(filepath.Join(dir, "elsewhere", "config.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{real + "/config.json", real + "/crew/x.md"} {
		t.Run(filepath.Base(p), func(t *testing.T) { refusedIn(t, real, readBy(p)) })
	}
}
