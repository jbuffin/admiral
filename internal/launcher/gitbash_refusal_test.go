// A Claude launch on a Windows station without Git Bash is refused before it makes anything.
package launcher_test

import (
	"os"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
)

func TestAWindowsClaudeLaunchWithoutGitBashMakesNothing(t *testing.T) {
	t.Setenv("CLAUDE_CODE_GIT_BASH_PATH", "")
	for _, c := range []struct {
		name   string
		launch func(r *gateRig) error
	}{
		{"a ship", func(r *gateRig) error {
			_, err := r.l.Launch(launcher.Request{Fleet: "harbor", Harness: "claude", Dir: r.work, Text: "go", Skill: launcher.Skill{Kind: "none"}})
			return err
		}},
		{"a crew boat", func(r *gateRig) error {
			req := r.boat("claude")
			req.Autopilot = false
			return r.l.LaunchCrew(req)
		}},
		{"the chat", func(r *gateRig) error {
			r.l.Config().Fleets[0].Chat.Harness = "claude"
			return r.l.StartChat("harbor")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, ops := newPaneRig(t)
			launcher.SetHost(r.l, "windows", func(string) bool { return false })
			err := c.launch(r)
			if err == nil || !strings.Contains(err.Error(), "winget install Git.Git") {
				t.Fatalf("launch = %v, want a refusal saying how to install Git", err)
			}
			if ops.spec.Command != nil {
				t.Errorf("a refused launch started %q", ops.spec.Command)
			}
			if made, err := os.ReadDir(r.home); err != nil || len(made) != 0 {
				t.Errorf("a refused launch made %v (%v) in the Admiral home", made, err)
			}
		})
	}
}
