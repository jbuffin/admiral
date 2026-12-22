package editors

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVSCodeInstalledOnThisWindowsMachine(t *testing.T) {
	local, system, bin := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("ProgramFiles", system)
	t.Setenv("ProgramFiles(x86)", t.TempDir())
	t.Setenv("PATH", bin)
	if VSCodeInstalled() {
		t.Fatal("found VS Code on a machine with none")
	}
	for name, dir := range map[string]string{
		"the user install":   filepath.Join(local, "Programs", "Microsoft VS Code"),
		"the system install": filepath.Join(system, "Microsoft VS Code"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if !VSCodeInstalled() {
			t.Errorf("%s was not found", name)
		}
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "code.cmd"), []byte("@exit /b 0\r\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !VSCodeInstalled() {
		t.Error("code.cmd on PATH was not found")
	}
}
