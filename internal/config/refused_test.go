package config_test

import (
	"fmt"
	"io/fs"
	"strings"
	"syscall"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

func TestRefusedSaysWhyWindowsWouldNotStartAFileThatIsThere(t *testing.T) {
	denied := fmt.Errorf(`C:\tools\codex.exe: %w`, fs.ErrPermission)
	missing := fmt.Errorf("codex is not on PATH: %w", fs.ErrNotExist)
	untrusted := fmt.Errorf(`C:\tools\codex.exe: %w`, syscall.Errno(448))
	for _, c := range []struct {
		name, goos string
		err        error
		want       string
	}{
		{"no permission", "windows", denied, `codex could not be started: C:\tools\codex.exe: permission denied`},
		{"untrusted mount", "windows", untrusted, "codex: Windows refused the path to it (untrusted mount point), so set the fleet's executable to its real path"},
		{"missing", "windows", missing, ""},
		{"no error", "windows", nil, ""},
		{"mac", "darwin", denied, ""},
		{"linux", "linux", untrusted, ""},
	} {
		if got := config.Refused(c.goos, "codex", c.err); got != c.want || strings.Contains(got, "not found") {
			t.Errorf("%s: Refused = %q, want %q", c.name, got, c.want)
		}
	}
}
