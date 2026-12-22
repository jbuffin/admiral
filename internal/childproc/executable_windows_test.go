package childproc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExecutableTakesAWindowsExtensionWhereThereIsNoExecuteBit(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"tool.exe", "notes"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"tool", "tool.exe"} {
		got, ok := Executable(filepath.Join(dir, name))
		if !ok || filepath.Base(got) != "tool.exe" {
			t.Errorf("Executable(%s) = %q, %v; want tool.exe", name, got, ok)
		}
	}
	if got, ok := Executable(filepath.Join(dir, "notes")); ok {
		t.Errorf("Executable(notes) = %q, true; want a file with no extension refused", got)
	}
}

func TestExecutableRefusesAnExtensionOutsidePATHEXT(t *testing.T) {
	t.Setenv("PATHEXT", ".COM;.EXE;.BAT;.CMD")
	dir := t.TempDir()
	for _, name := range []string{"claude.json", "claude.ps1"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, ok := Executable(path); ok {
			t.Errorf("Executable(%s) = %q, true; want it refused", name, got)
		}
	}
}
