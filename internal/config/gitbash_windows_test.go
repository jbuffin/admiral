// Git Bash is found on a real Windows file system from the variable and from a Git install.
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsFindsGitBashFromTheVariableAndTheInstall(t *testing.T) {
	root := t.TempDir()
	write := func(path string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		// The lookup never runs a file, so any contents do.
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	isFile := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	}
	installed := write(filepath.Join(root, "Program Files", "Git", "bin", "bash.exe"))
	portable := write(filepath.Join(root, "portable", "bin", "bash.exe"))
	t.Setenv("ProgramFiles", filepath.Join(root, "Program Files"))
	t.Setenv("ProgramFiles(x86)", "")
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "local"))
	t.Setenv("PATH", "")

	for set, want := range map[string]string{"": installed, portable: portable} {
		t.Setenv("CLAUDE_CODE_GIT_BASH_PATH", set)
		got, ok := FindGitBash("windows", os.Getenv, isFile)
		if !ok || !strings.EqualFold(filepath.Clean(got), want) {
			t.Errorf("CLAUDE_CODE_GIT_BASH_PATH=%q: FindGitBash = %q, %v; want %q", set, got, ok, want)
		}
	}
}
