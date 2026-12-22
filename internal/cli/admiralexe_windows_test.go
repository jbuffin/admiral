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
	for _, name := range []string{"claude", "claude.cmd", "claude.ps1", "claude.exe", "Claude-Work.cmd", "claude-notes.json"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d := Detect(home, bin, filepath.Join(home, ".admiral"), nil)
	if got := d.Harness["claude"]; !strings.EqualFold(got, filepath.Join(bin, "claude.exe")) {
		t.Errorf("claude = %q, want claude.exe", got)
	}
	// The runner's own wrappers, if any, are elsewhere.
	wrappers := slices.DeleteFunc(slices.Clone(d.Wrappers), func(w string) bool { return filepath.Dir(w) != bin })
	want := filepath.Join(bin, "Claude-Work.cmd")
	if !slices.Equal(wrappers, []string{want}) {
		t.Errorf("wrappers = %q, want only %s", wrappers, want)
	}
	if got, ok := d.WrapperFor("claude", "work"); !ok || got != want {
		t.Errorf("WrapperFor = %q, %v; want %s", got, ok, want)
	}
}

// Git Bash lines name the binary with its extension.
func TestAdmiralExeIsAdmiral(t *testing.T) {
	if !runsAdmiralStatusline("C:/h/bin/admiral.exe statusline") {
		t.Error("admiral.exe statusline is not taken for Admiral's own line, so the wrapper would run itself")
	}
	if got := scoutEnvOverrideRule("C:/h/bin/admiral.exe crew launch reviewer --ship other", 0); got != ruleScoutCrewShip {
		t.Errorf("the scout guard says %q for admiral.exe crew --ship, want %q", got, ruleScoutCrewShip)
	}
}
