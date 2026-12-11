package sessionhost_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// sizelessTmux logs each run; once it has resized a window it can no longer give the size, and it warns on stderr while reading options.
func sizelessTmux(t *testing.T) (ops sessionhost.Ops, ran func() string) {
	t.Helper()
	dir := t.TempDir()
	tmux, log, resized := filepath.Join(dir, "tmux"), filepath.Join(dir, "log"), filepath.Join(dir, "resized")
	script := `#!/bin/sh
echo "$*" >> ` + log + `
case "$*" in
*resize-window*) : > ` + resized + ` ;;
*show-options*) echo "a warning" >&2; echo largest ;;
*window_width*) if [ -e ` + resized + ` ]; then echo "lost the size" >&2; exit 1; fi; echo '%1|80x24' ;;
esac
`
	if err := os.WriteFile(tmux, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return sessionhost.OpenAt(tmux, "unused"), func() string {
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

func TestGrowThatResizedButFailedAfterStillSaysWhatToRestore(t *testing.T) {
	ops, _ := sizelessTmux(t)

	_, memo, err := ops.Grow(context.Background(), "%1", 120, 40)

	want := sessionhost.SizeMemo{Before: sessionhost.Size{Cols: 80, Rows: 24}, Own: "largest", Grown: true}
	if err == nil || memo != want {
		t.Errorf("Grow = memo %+v, err %v; want an error and memo %+v", memo, err, want)
	}
}

func TestRestoreSizePutsWindowSizeBackEvenWhenTheSizeCannotBeRead(t *testing.T) {
	ops, ran := sizelessTmux(t)

	_, err := ops.RestoreSize(context.Background(), "%1", sessionhost.SizeMemo{Before: sessionhost.Size{Cols: 80, Rows: 24}, Own: "largest", Grown: true})

	if err == nil || !strings.Contains(ran(), "set-option -w -t %1 window-size largest\n") {
		t.Errorf("err = %v after running:\n%swant an error with window-size put back first", err, ran())
	}
}
