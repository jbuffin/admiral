// The status line and config edit through the real Git Bash.
package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

// onlyGitBash empties PATH, so a shell is reached only by looking Git Bash up.
func onlyGitBash(t *testing.T) {
	t.Helper()
	if _, ok := config.FindGitBash("windows", os.Getenv, hostIsFile); !ok {
		t.Fatal("no Git Bash on this machine")
	}
	t.Setenv("PATH", "")
}

func TestStatuslineRunsThroughTheRealGitBash(t *testing.T) {
	r := newSLRig(t)
	onlyGitBash(t)
	r.userStatusLine(`printf '%s|%s|%s' 'a  b' 'C:\new\temp' "$ADMIRAL_STATUSLINE"`)
	out, errOut := runStatuslineSplit(r, sample(t))
	if want := `a  b|C:\new\temp|1`; out != want {
		t.Errorf("stdout = %q (stderr %q), want %q", out, errOut, want)
	}
}

// A native quoting of these reaches bash with a backslash, a quote or a glob changed.
func TestTheRealGitBashGetsTheStatusLineWhole(t *testing.T) {
	for line, want := range map[string]string{
		`printf '%s' 'a\\b"c'`:        `a\\b"c`,
		`printf${IFS}%s${IFS}'a\\b*'`: `a\\b*`,
	} {
		t.Run(want, func(t *testing.T) {
			r := newSLRig(t)
			onlyGitBash(t)
			r.userStatusLine(line)
			if out, errOut := runStatuslineSplit(r, sample(t)); out != want {
				t.Errorf("%s printed %q (stderr %q), want %q", line, out, errOut, want)
			}
		})
	}
}

func TestConfigEditRunsTheEditorThroughTheRealGitBash(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ADMIRAL_HOME", dir)
	path := filepath.Join(dir, config.FileName)
	writeFile(t, path, configBefore)
	onlyGitBash(t)
	t.Setenv("ADMIRAL_TEST_CONFIG", configAfter)
	// A shell function, so the edit needs no program outside Git Bash and only a shell can run it.
	t.Setenv("EDITOR", `f() { printf '%s' "$ADMIRAL_TEST_CONFIG" > "$1"; }; f`)
	if out, err := edit(t); err != nil {
		t.Fatalf("config edit: %v\n%s", err, out)
	}
	wantConfig(t, path, configAfter)
}
