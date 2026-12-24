// The same folder under another spelling, here through a link, is one place to the repo finder.
package repofinder_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/repofinder"
)

func rootAndAlias(t *testing.T) (root, alias string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias = filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skip("no symlinks here:", err)
	}
	return root, alias
}

func TestListNamesEachPlaceOnceUnderTwoSpellingsOfARoot(t *testing.T) {
	root, alias := rootAndAlias(t)
	checkout(t, root, "a")
	if got := repofinder.List([]string{root, alias}); len(got) != 2 {
		t.Errorf("List = %v, want the checkout and the root once each", paths(got))
	}
}

func TestContainsFindsAFolderSpelledThroughALink(t *testing.T) {
	root, alias := rootAndAlias(t)
	a := checkout(t, root, "a")
	got, ok := repofinder.Contains(repofinder.List([]string{root}), filepath.Join(alias, "a"))
	if !ok {
		t.Fatal("Contains = false, want the listed checkout found")
	}
	want, _ := os.Stat(a)
	if fi, err := os.Stat(got); err != nil || !os.SameFile(fi, want) {
		t.Errorf("Contains answered %q, want the folder %q", got, a)
	}
}

func TestFleetRootsDoesNotRepeatASearchRootSpelledThroughALink(t *testing.T) {
	root, alias := rootAndAlias(t)
	if got := repofinder.FleetRoots([]string{root}, alias); len(got) != 1 {
		t.Errorf("FleetRoots = %v, want the one place once", got)
	}
}
