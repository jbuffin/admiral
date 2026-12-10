// AdmiralBot fixes its own fleet's Commodore through its MCP tools.
package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdmiralBot_FixesItsFleetsCommodore(t *testing.T) {
	t.Parallel()
	c := newBotWorld(t, botOpts{chatCodex: true})
	w := c.world
	skills := filepath.Join(c.cfgDir, "skills")
	for _, name := range []string{"commodore", "agent-teammates", "mine"} {
		w.writeRaw(filepath.Join(skills, name, "SKILL.md"), "---\nname: "+name+"\ndescription: a loose copy\n---\n", 0o644)
	}
	codexHome := w.identity("codex", chatFleet)
	w.seedPlugin("codex", codexHome, "3.4.0")

	w.writeCue(`event UserPromptSubmit {"prompt":"fix Commodore on this fleet"}`, "mcp fix", "mcp status")
	w.start()

	// The two docks must start out with an issue each, or the end state below proves nothing.
	code, body := send(t, http.MethodGet, c.in.LocalURL+"/api/commodore/status", nil)
	var before struct {
		Docks []struct{ Fleet, Harness, State, Installed string }
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &before) != nil {
		t.Fatalf("GET /api/commodore/status = %d: %s", code, body)
	}
	start := map[string]string{}
	for _, d := range before.Docks {
		if d.Fleet == chatFleet {
			start[d.Harness] = strings.TrimSpace(d.State + " " + d.Installed)
		}
	}
	if start["claude"] != "unknown-version" || start["codex"] != "outdated 3.4.0" {
		t.Fatalf("fleet %s starts as %v, want a loose claude dock and codex outdated at 3.4.0", chatFleet, start)
	}
	c.start()

	started := c.mcpCall("fix", "fix_commodore", map[string]any{})
	if started.IsError || !strings.Contains(started.text(), "claude") || !strings.Contains(started.text(), "codex") {
		t.Fatalf("fix_commodore = error %v %q, want the claude and codex docks started", started.IsError, started.text())
	}

	type dock struct {
		Harness string
		State   string
		Loose   bool
		Fix     *struct{ State, Action, By, Code, Message, Backup string }
	}
	docks := map[string]dock{}
	eventually(t, "both fixes of fleet "+chatFleet+" finishing", func() (bool, string) {
		code, body := send(t, http.MethodGet, c.in.LocalURL+"/api/fleets/"+chatFleet+"/commodore", nil)
		var got struct{ Docks []dock }
		if code != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil {
			return false, fmt.Sprintf("%d %s", code, body)
		}
		for _, d := range got.Docks {
			docks[d.Harness] = d
		}
		for _, h := range []string{"claude", "codex"} {
			if f := docks[h].Fix; f == nil || f.State == "running" {
				return false, body
			}
		}
		return true, ""
	})
	for harness, action := range map[string]string{"claude": "switch", "codex": "update"} {
		d := docks[harness]
		if d.State != "ok" || d.Loose || d.Fix.State != "done" || d.Fix.Action != action || d.Fix.By != "AdmiralBot" {
			t.Errorf("%s dock = %s loose %v, fix %+v; want ok, done, action %s by AdmiralBot", harness, d.State, d.Loose, *d.Fix, action)
		}
	}

	backup := docks["claude"].Fix.Backup
	if !strings.HasPrefix(backup, filepath.Join(w.home, "commodore-backup", chatFleet+"-claude")+string(filepath.Separator)) {
		t.Fatalf("backup = %q, want a directory under ADMIRAL_HOME/commodore-backup/%s-claude", backup, chatFleet)
	}
	for _, name := range []string{"commodore", "agent-teammates"} {
		if _, err := os.Stat(filepath.Join(backup, "identity-skills", name, "SKILL.md")); err != nil {
			t.Errorf("the loose %s is not in the backup: %v", name, err)
		}
		if _, err := os.Lstat(filepath.Join(skills, name)); !os.IsNotExist(err) {
			t.Errorf("the loose %s is still in the configuration directory: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(skills, "mine", "SKILL.md")); err != nil {
		t.Errorf("the engineer's own skill was touched: %v", err)
	}

	status := c.mcpCall("status", "commodore_status", map[string]any{})
	if status.IsError || !strings.Contains(status.text(), `"done"`) {
		t.Errorf("commodore_status = error %v %q, want the finished fixes", status.IsError, status.text())
	}
}
