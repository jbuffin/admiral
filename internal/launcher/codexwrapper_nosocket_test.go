package launcher

import (
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/codexpane"
)

func TestACodexLaunchWithNoLocalAppDataIsStillWrappedToRunPlain(t *testing.T) {
	was := codexSocketPath
	t.Cleanup(func() { codexSocketPath = was })
	codexSocketPath = func(int) (string, error) { return "", codexpane.ErrNoLocalAppData }
	argv, opt, err := (&Launcher{Home: t.TempDir()}).wrapCodex([]string{"codex", "-m", "x"})
	if err != nil {
		t.Fatalf("wrapCodex = %v, want the launch to go on", err)
	}
	want := []string{"codex-pane", "--socket", "", "--", "codex", "-m", "x"}
	if !slices.Equal(argv[1:], want) || opt != [2]string{"codex-socket", ""} {
		t.Errorf("argv = %q and option %q, want %q with no socket", argv[1:], opt, want)
	}
}
