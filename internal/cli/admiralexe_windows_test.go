package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestWindowsDetectionReportsAHarnessOnceAndItsWrappers(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	testexe.SetHome(t, home)
	// Detection never runs a file, so any contents do.
	for _, name := range []string{"claude", "claude.cmd", "claude.ps1", "claude.exe", "Claude-Home.exe", "Claude-Work.cmd", "claude-notes.json"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d := Detect(home, bin, filepath.Join(home, ".admiral"), nil)
	if got := d.Harness["claude"]; !strings.EqualFold(got, filepath.Join(bin, "claude.exe")) {
		t.Errorf("claude = %q, want claude.exe", got)
	}
	// The runner's own wrappers, if any, are elsewhere.
	elsewhere := func(w string) bool { return filepath.Dir(w) != bin }
	want := filepath.Join(bin, "Claude-Home.exe")
	if got := slices.DeleteFunc(slices.Clone(d.Wrappers), elsewhere); !slices.Equal(got, []string{want}) {
		t.Errorf("wrappers = %q, want only %s", got, want)
	}
	if got, ok := d.WrapperFor("claude", "home"); !ok || got != want {
		t.Errorf("WrapperFor = %q, %v; want %s", got, ok, want)
	}
	shim := filepath.Join(bin, "Claude-Work.cmd")
	if got := slices.DeleteFunc(slices.Clone(d.BatchWrappers), elsewhere); !slices.Equal(got, []string{shim}) {
		t.Errorf("batch wrappers = %q, want only %s", got, shim)
	}
}
