// The crew page is told why Add crew can't run on a Windows station; the platform is injected.
package crewapi_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
)

// pluginCommodoreAt puts a plugin Commodore of version in a fresh claude identity directory.
func pluginCommodoreAt(t *testing.T, version string) {
	t.Helper()
	identity := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", identity)
	root := filepath.Join(identity, "plugins", "cache", "jbuffinskills", "jasonbuffin", version)
	put := func(path string, v any) {
		b, err := json.Marshal(v)
		if s, ok := v.(string); ok {
			b = []byte(s)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(root, ".claude-plugin", "plugin.json"), map[string]any{"name": "jasonbuffin", "version": version, "skills": []string{"./skills/engineering/"}})
	put(filepath.Join(root, "skills", "engineering", "commodore", "SKILL.md"), "---\nname: commodore\n---\n")
	put(filepath.Join(identity, "plugins", "installed_plugins.json"), map[string]any{"version": 2, "plugins": map[string]any{
		"jasonbuffin@jbuffinskills": []any{map[string]any{"scope": "user", "installPath": root, "version": version}}}})
	put(filepath.Join(identity, "settings.json"), map[string]any{"enabledPlugins": map[string]any{"jasonbuffin@jbuffinskills": true}})
}

func TestOnAWindowsStationTheCrewSaysWhyCommodoreCantDraftAMemberOrMission(t *testing.T) {
	for _, c := range []struct {
		goos, version string
		reason        any
	}{
		{"windows", "3.9.9", "This Commodore doesn't run on Windows yet"},
		{"windows", "3.10.0", nil},
		{"darwin", "3.9.9", nil},
	} {
		t.Run(c.goos+" "+c.version, func(t *testing.T) {
			pluginCommodoreAt(t, c.version)
			f := newFixture(t)
			t.Cleanup(computer.SetGOOS(c.goos))
			status, body := f.do("GET", "/api/fleets/work/crew?harness=claude", nil)
			var got map[string]any
			if err := json.Unmarshal([]byte(body), &got); err != nil || status != http.StatusOK {
				t.Fatalf("crew = %d %s", status, body)
			}
			if got["commodore_reason"] != c.reason {
				t.Errorf("commodore_reason = %v, want %v", got["commodore_reason"], c.reason)
			}
			for _, route := range []string{"crew", "missions"} {
				status, body = f.do("POST", "/api/fleets/work/"+route+"/draft?harness=claude", map[string]string{"description": "a scribe"})
				var drafted map[string]any
				if err := json.Unmarshal([]byte(body), &drafted); err != nil {
					t.Fatalf("%s draft = %d %s", route, status, body)
				}
				if refused := drafted["error"] == "This Commodore doesn't run on Windows yet"; refused != (c.reason != nil) {
					t.Errorf("%s draft = %d %s, want refused %t", route, status, body, c.reason != nil)
				}
			}
		})
	}
}
