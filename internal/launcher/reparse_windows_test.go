// A junction is refused where the launcher refuses a symlink.
package launcher

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func junctionAt(t *testing.T, name, target string) {
	t.Helper()
	for _, dir := range []string{target, filepath.Dir(name)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", name, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v %s", err, out)
	}
}

func TestWindowsCopilotChatHomeWithAJunctionIsRefused(t *testing.T) {
	for _, name := range []string{"installed-plugins", "logs"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			outside := t.TempDir()
			if err := os.MkdirAll(filepath.Join(outside, "a-plugin"), 0o700); err != nil {
				t.Fatal(err)
			}
			junctionAt(t, filepath.Join(dir, "copilot-home", name), outside)
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if got := copilotHomeRefusal(root, "copilot-home"); !strings.HasPrefix(got, name) {
				t.Errorf("refusal = %q, want %s refused", got, name)
			}
		})
	}
}

func TestWindowsKeptCloneWithAJunctionedObjectsFolderIsRefused(t *testing.T) {
	checkout := t.TempDir()
	if err := os.MkdirAll(filepath.Join(checkout, ".git", "info"), 0o700); err != nil {
		t.Fatal(err)
	}
	junctionAt(t, filepath.Join(checkout, ".git", "objects"), t.TempDir())
	if err := resetClonedGit(checkout, nil, "windows"); err == nil {
		t.Error("resetClonedGit accepted a junctioned .git/objects")
	}
}
