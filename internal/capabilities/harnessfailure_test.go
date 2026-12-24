// Tests the words for a harness that can't be found or started.
package capabilities_test

import (
	"fmt"
	"io/fs"
	"strings"
	"syscall"
	"testing"

	"github.com/jbuffin/admiral/internal/capabilities"
)

// ERROR_UNTRUSTED_MOUNT_POINT, which only the Windows syscall package could name.
const untrustedMount = syscall.Errno(448)

const refusedPath = "Windows refused the path to it (untrusted mount point)"

func TestAnUntrustedMountPointIsNamedAsWindowsRefusingThePath(t *testing.T) {
	for name, err := range map[string]error{
		"looking it up": fmt.Errorf(`C:\tools\codex.exe: %w`, untrustedMount),
		"starting it":   &fs.PathError{Op: "fork/exec", Path: `C:\tools\codex.exe`, Err: untrustedMount},
	} {
		t.Run(name, func(t *testing.T) {
			got := capabilities.HarnessFailure("windows", "codex", err)
			if !strings.Contains(got, "codex") || !strings.Contains(got, refusedPath) || strings.Contains(got, "not found") {
				t.Errorf("message = %q, want codex and %q, and never \"not found\"", got, refusedPath)
			}
		})
	}
}

func TestAnotherWindowsRefusalGivesItsReasonAndNeverNotFound(t *testing.T) {
	got := capabilities.HarnessFailure("windows", "codex", fmt.Errorf(`C:\tools\codex.exe: %w`, fs.ErrPermission))
	if !strings.Contains(got, "permission denied") || strings.Contains(got, "not found") || strings.Contains(got, "mount point") {
		t.Errorf("message = %q, want the refusal's own reason", got)
	}
}

func TestAMissingHarnessOnWindowsIsNotFound(t *testing.T) {
	got := capabilities.HarnessFailure("windows", "codex", fmt.Errorf("codex is not on PATH: %w", fs.ErrNotExist))
	if !strings.Contains(got, "codex not found") {
		t.Errorf("message = %q, want codex not found", got)
	}
}

func TestMacAndLinuxKeepSayingNotFound(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		if got := capabilities.HarnessFailure(goos, "codex", fmt.Errorf("/opt/codex: %w", fs.ErrPermission)); got != "codex not found" {
			t.Errorf("%s: message = %q, want %q", goos, got, "codex not found")
		}
	}
}
