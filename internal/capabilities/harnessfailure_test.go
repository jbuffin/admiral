// Tests the words for a harness that can't be found or started.
package capabilities_test

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/capabilities"
)

func TestHarnessFailureGivesWindowsRefusalAndElseSaysNotFound(t *testing.T) {
	refused := fmt.Errorf(`C:\tools\codex.exe: %w`, fs.ErrPermission)
	if got := capabilities.HarnessFailure("windows", "codex", refused); !strings.Contains(got, "codex could not be started") {
		t.Errorf("Windows refusal: message = %q, want codex could not be started", got)
	}
	for _, goos := range []string{"darwin", "linux"} {
		if got := capabilities.HarnessFailure(goos, "codex", refused); got != "codex not found" {
			t.Errorf("%s: message = %q, want %q", goos, got, "codex not found")
		}
	}
}
