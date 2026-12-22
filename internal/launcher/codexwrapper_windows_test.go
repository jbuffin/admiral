package launcher

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestWindowsCodexWrapperRunsAdmiralExeWithASocketInTheCxFolder(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	l := &Launcher{Home: `C:\Users\First Last\.admiral`}
	argv, opt, err := l.wrapCodex([]string{"codex.exe", "-m", "x"})
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Dir(opt[1]); got != filepath.Join(local, "admiral", "cx") {
		t.Errorf("socket = %q, want it under %%LOCALAPPDATA%%\\admiral\\cx", opt[1])
	}
	want := []string{`C:\Users\First Last\.admiral\bin\admiral.exe`, "codex-pane", "--socket", opt[1], "--", "codex.exe", "-m", "x"}
	if !slices.Equal(argv, want) {
		t.Errorf("argv = %q, want %q", argv, want)
	}
}
