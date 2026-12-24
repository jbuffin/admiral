package probes_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/probes"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestAWindowsClaudeProbeNamesTheGitBashThatIsNotThere(t *testing.T) {
	defer probes.SetHostGOOS("windows")()
	home := t.TempDir()
	dock := config.Harness{Name: "claude", Executable: testexe.Program(), Found: true,
		Env: map[string]string{"CLAUDE_CODE_GIT_BASH_PATH": `Z:\nowhere\bin\bash.exe`}}
	got := probes.ClaudeGuard().Run(context.Background(), probes.Target{Home: home, Fleet: config.Fleet{Harnesses: []config.Harness{dock}}, Harness: "claude"})
	if got.Passed || !strings.Contains(got.Detail, "CLAUDE_CODE_GIT_BASH_PATH") {
		t.Errorf("outcome = %+v, want a failure naming CLAUDE_CODE_GIT_BASH_PATH", got)
	}
}
