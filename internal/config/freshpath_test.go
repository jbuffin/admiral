package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
)

func TestAHarnessInstalledSinceTheServerStartedIsFound(t *testing.T) {
	fresh, own := childenvtest.SplitPath(t)
	childenvtest.Program(t, own, "claude")
	harness := Harness{Name: "claude", Executable: "claude"}
	if got, ok := harness.Resolve(); ok {
		t.Errorf("Resolve = %s, found on the server's own PATH", got)
	}
	want := childenvtest.Program(t, fresh, "claude")
	if got, ok := harness.Resolve(); !ok || !strings.EqualFold(got, want) {
		t.Errorf("Resolve = %q, %v; want %s", got, ok, want)
	}
}

func TestIdentityDirFindsTheFleetsHomeWhateverItsSpellingOnWindows(t *testing.T) {
	t.Cleanup(childenv.SetGOOS("windows"))
	home := t.TempDir()
	got := IdentityDir("claude", map[string]string{"home": home, "claude_config_dir": "~/claude-work"})
	if want := filepath.Join(home, "claude-work"); got != want {
		t.Errorf("IdentityDir = %s, want %s", got, want)
	}
}

func TestGitBashInstalledSinceTheServerStartedIsFound(t *testing.T) {
	t.Cleanup(childenv.SetGOOS("windows"))
	t.Setenv("ProgramFiles", "")
	t.Cleanup(childenv.Use(func() []string { return []string{`ProgramFiles=C:\Fresh`} }))
	want := `C:\Fresh\Git\bin\bash.exe`
	got, err := Harness{Name: "claude"}.GitBash("windows", func(p string) bool { return p == want })
	if err != nil || got != want {
		t.Errorf("GitBash = %q, %v; want %s", got, err, want)
	}
}
