// Windows spellings of one folder: another case, forward slashes, a junction.
package repofinder_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/repofinder"
)

func junction(t *testing.T, target, name string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", name, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v\n%s", err, out)
	}
}

func TestWindowsContainsFindsARepoTypedInAnotherCaseWithForwardSlashes(t *testing.T) {
	root := t.TempDir()
	a := checkout(t, root, "repo")
	typed := strings.ToUpper(filepath.ToSlash(a))
	if _, ok := repofinder.Contains(repofinder.List([]string{root}), typed); !ok {
		t.Errorf("Contains(%q) = false, want the checkout %q found", typed, a)
	}
}

func TestWindowsContainsFindsARepoReachedThroughAJunction(t *testing.T) {
	root := t.TempDir()
	a := checkout(t, root, "repo")
	through := filepath.Join(t.TempDir(), "j")
	junction(t, root, through)
	if _, ok := repofinder.Contains(repofinder.List([]string{root}), filepath.Join(through, "repo")); !ok {
		t.Errorf("Contains through a junction = false, want the checkout %q found", a)
	}
}
