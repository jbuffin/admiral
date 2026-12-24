// Tests that Codex's hook config holds no path, which would break its TOML on Windows.
package launcher

import (
	"regexp"
	"strings"
	"testing"
)

func TestCodexHookCommandsAreTheBareAdmiralWithNoWindowsPath(t *testing.T) {
	t.Parallel()
	hook := regexp.MustCompile(`^hooks\.(\w+)=\[\{hooks=\[\{type="command",command="admiral hook (\w+)"\}\]\}\]$`)
	hooks := 0
	for _, f := range codexFlags() {
		if strings.Contains(f, `\`) || strings.Contains(strings.ToLower(f), ".exe") {
			t.Errorf("codex flag %s holds a Windows path", f)
		}
		if !strings.HasPrefix(f, "hooks.") {
			continue
		}
		hooks++
		if m := hook.FindStringSubmatch(f); m == nil || m[1] != m[2] {
			t.Errorf("codex flag %s does not run the bare admiral hook for its own event", f)
		}
	}
	if hooks == 0 {
		t.Error("codex flags register no hooks")
	}
}
