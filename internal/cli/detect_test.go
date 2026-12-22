package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestAnIdentityFolderThatCannotBeResolvedHidesNoHarnessOrRoot(t *testing.T) {
	for name, broken := range map[string]func(t *testing.T, userHome string){
		"a dangling link": func(t *testing.T, userHome string) {
			link(t, filepath.Join(userHome, "gone"), filepath.Join(userHome, ".codex-old"))
		},
		"a link loop": func(t *testing.T, userHome string) {
			link(t, filepath.Join(userHome, ".codex-old"), filepath.Join(userHome, ".codex-old"))
		},
		"a link into an unreadable folder": func(t *testing.T, userHome string) {
			if os.Getuid() == 0 {
				t.Skip("root reads every folder")
			}
			locked := filepath.Join(t.TempDir(), "locked")
			if err := os.MkdirAll(filepath.Join(locked, "codex"), 0o755); err != nil {
				t.Fatal(err)
			}
			link(t, filepath.Join(locked, "codex"), filepath.Join(userHome, ".codex-old"))
			if err := testexe.ChmodDir(locked, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { testexe.ChmodDir(locked, 0o755) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			userHome := t.TempDir()
			bin := filepath.Join(userHome, "tools")
			for _, d := range []string{bin, filepath.Join(userHome, "code", "app", ".git")} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			testexe.Write(t, filepath.Join(bin, "claude"), "#!/bin/sh\n")
			broken(t, userHome)
			got := Detect(userHome, bin, filepath.Join(userHome, ".admiral"), nil)
			if got.Harness["claude"] == "" {
				t.Error("claude on PATH was not found")
			}
			if !slices.ContainsFunc(got.Suggested, func(r string) bool { return filepath.Base(r) == "code" }) {
				t.Errorf("suggested roots = %v, want code", got.Suggested)
			}
		})
	}
}

func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}
