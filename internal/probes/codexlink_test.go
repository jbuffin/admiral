package probes

import (
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

func TestACodexLoginLinkWindowsRefusesForWantOfThePrivilegeAsksForDeveloperMode(t *testing.T) {
	// ERROR_PRIVILEGE_NOT_HELD, which only the Windows syscall package could name.
	refused := &os.LinkError{Op: "symlinkat", Old: "auth.json", New: "auth.json.new", Err: syscall.Errno(1314)}
	if got := codexLinkFailure("windows", refused); got+"." != config.CodexChatNeedsDeveloperMode {
		t.Errorf("Windows: detail = %q, want %q", got, config.CodexChatNeedsDeveloperMode)
	}
	if got := codexLinkFailure("darwin", refused); !strings.HasPrefix(got, "could not link the Codex login: ") {
		t.Errorf("Mac: detail = %q, want the link's own error", got)
	}
}
