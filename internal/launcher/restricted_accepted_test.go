// A restricted ship stays on Claude Code in a fleet that accepted Codex and Copilot.
package launcher_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/riskaccept"
	"github.com/jbuffin/admiral/internal/standing"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestARestrictedShipOnAnAcceptedCodexOrCopilotIsStillRefused(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "harness")
	testexe.Write(t, exe, "#!/bin/sh\n")
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work}, Harnesses: []config.Harness{
		{Name: "codex", Executable: exe, Found: true}, {Name: "copilot", Executable: exe, Found: true}}}}}

	for _, h := range []string{"codex", "copilot"} {
		ids := []string{}
		for _, r := range riskaccept.Risks(h, "darwin") {
			ids = append(ids, r.ID)
		}
		if _, err := (&riskaccept.Store{Home: home}).Accept("work", h, "darwin", ids, "1.0.0"); err != nil {
			t.Fatal(err)
		}
		_, lerr := launcher.CheckSpec(cfg, home, launcher.Request{Fleet: "work", Harness: h, Dir: work, Skill: launcher.Skill{Kind: "none"},
			Autopilot: true, Restricted: standing.Investigate})
		if lerr == nil || !strings.Contains(lerr.Msg, "Claude Code only") {
			t.Errorf("restricted %s = %+v, want refused: it runs on Claude Code only", h, lerr)
		}
	}
}
