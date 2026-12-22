package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestADanglingIdentityLinkDoesNotHideHarnessesOrRoots(t *testing.T) {
	userHome := t.TempDir()
	bin := filepath.Join(userHome, "tools")
	code := filepath.Join(userHome, "code")
	for _, dir := range []string{bin, filepath.Join(code, "app", ".git")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	claude := filepath.Join(bin, "claude")
	if err := os.WriteFile(claude, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(userHome, "gone"), filepath.Join(userHome, ".codex-old")); err != nil {
		t.Skip("this machine can't make a symlink:", err)
	}

	d := Detect(userHome, bin, filepath.Join(userHome, ".admiral"), nil)

	if d.Harness["claude"] != claude {
		t.Errorf("claude = %q, want %q", d.Harness["claude"], claude)
	}
	if !slices.Contains(d.Suggested, code) {
		t.Errorf("suggested roots = %v, want %s among them", d.Suggested, code)
	}
}
