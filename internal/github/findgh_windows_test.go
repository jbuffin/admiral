package github

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
)

func TestFindGhNeverReturnsABatchFile(t *testing.T) {
	shims, real := t.TempDir(), t.TempDir()
	// The runner has a gh of its own under the real Program Files.
	t.Setenv("ProgramFiles", t.TempDir())
	for _, file := range []string{filepath.Join(shims, "gh.cmd"), filepath.Join(shims, "gh.bat"), filepath.Join(real, "gh.exe")} {
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := FindGh([]string{"PATH=" + shims + ";" + real})
	if want := filepath.Join(real, "gh.exe"); err != nil || !strings.EqualFold(got, want) {
		t.Errorf("FindGh = %q, %v; want %s", got, err, want)
	}
	t.Setenv("PATH", shims)
	if got, err := FindGh([]string{"PATH=" + shims}); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("only shims: FindGh = %q, %v; want not found", got, err)
	}
}

func TestFindGhLooksInTheGitHubCLIFolderWhenPathHasNone(t *testing.T) {
	childenvtest.SplitPath(t) // the runner's own PATH has a gh, which would come first
	programs := t.TempDir()
	want := childenvtest.Program(t, filepath.Join(programs, "GitHub CLI"), "gh")
	got, err := FindGh([]string{"Path=" + t.TempDir(), "ProgramFiles=" + programs})
	if err != nil || !strings.EqualFold(got, want) {
		t.Errorf("FindGh = %q, %v; want %s", got, err, want)
	}
}
