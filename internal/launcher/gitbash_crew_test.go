// A crew boat on Windows is pinned to Git Bash like the ship it works for.
package launcher_test

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
)

func TestAWindowsCrewBoatIsGivenGitBash(t *testing.T) {
	const installed = `C:\Program Files\Git\bin\bash.exe`
	t.Setenv("CLAUDE_CODE_GIT_BASH_PATH", "")
	t.Setenv("ProgramFiles", `C:\Program Files`)
	for goos, want := range map[string]string{"windows": installed, "darwin": ""} {
		t.Run(goos, func(t *testing.T) {
			r, ops := newPaneRig(t)
			launcher.SetHost(r.l, goos, func(p string) bool {
				return strings.EqualFold(strings.ReplaceAll(p, "/", `\`), installed)
			})
			req := r.boat("claude")
			req.Autopilot = false
			if err := r.l.LaunchCrew(req); err != nil {
				t.Fatalf("LaunchCrew: %v", err)
			}
			got := ops.spec.Env["CLAUDE_CODE_GIT_BASH_PATH"]
			if !strings.EqualFold(strings.ReplaceAll(got, "/", `\`), want) {
				t.Errorf("boat's CLAUDE_CODE_GIT_BASH_PATH = %q, want %q", got, want)
			}
		})
	}
}
