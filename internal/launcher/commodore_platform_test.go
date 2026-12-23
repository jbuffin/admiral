// A Windows station refuses a Commodore ship below its minimum, for every harness; the platform is injected.
package launcher_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/testexe"
)

var commodoreIdentity = map[string]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME", "copilot": "COPILOT_HOME"}

// installCommodore puts a plugin Commodore of version in the harness identity id, as that harness records it.
func installCommodore(t *testing.T, harness, id, version string) {
	t.Helper()
	put := func(path string, body []byte) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(id, "plugins", "cache", "jbuffinskills", "jasonbuffin", version)
	if harness == "copilot" {
		root = filepath.Join(id, "installed-plugins", "jbuffinskills", "jasonbuffin")
	}
	put(filepath.Join(root, ".claude-plugin", "plugin.json"), []byte(`{"name":"jasonbuffin","version":"`+version+`","skills":["./skills/engineering/"]}`))
	put(filepath.Join(root, "skills", "engineering", "commodore", "SKILL.md"), []byte("---\nname: commodore\n---\n"))
	record := func(name string, v any) {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		put(filepath.Join(id, name), b)
	}
	switch harness {
	case "claude":
		record(filepath.Join("plugins", "installed_plugins.json"), map[string]any{"version": 2, "plugins": map[string]any{
			"jasonbuffin@jbuffinskills": []any{map[string]any{"scope": "user", "installPath": root, "version": version}}}})
		record("settings.json", map[string]any{"enabledPlugins": map[string]any{"jasonbuffin@jbuffinskills": true}})
	case "codex":
		put(filepath.Join(id, "config.toml"), []byte("[plugins.\"jasonbuffin@jbuffinskills\"]\nenabled = true\n"))
	case "copilot":
		record("config.json", map[string]any{"installedPlugins": []any{map[string]any{
			"name": "jasonbuffin", "marketplace": "jbuffinskills", "version": version, "cache_path": root, "enabled": true}}})
	}
}

func TestAWindowsStationRefusesACommodoreShipBelowItsMinimum(t *testing.T) {
	for _, harness := range []string{"claude", "codex", "copilot"} {
		for _, c := range []struct {
			goos, version string
			refused       bool
		}{
			{"windows", "3.9.9", true},
			{"windows", "3.10.0", false},
			{"darwin", "3.9.9", false},
		} {
			t.Run(harness+" "+c.goos+" "+c.version, func(t *testing.T) {
				root, _ := filepath.EvalSymlinks(t.TempDir())
				work, id := filepath.Join(root, "work"), filepath.Join(root, "id")
				repo := filepath.Join(work, "a")
				if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
					t.Fatal(err)
				}
				installCommodore(t, harness, id, c.version)
				cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work},
					Harnesses: []config.Harness{{Name: harness, Executable: testexe.Program(), Found: true,
						Env: map[string]string{commodoreIdentity[harness]: id, "HOME": filepath.Join(root, "home")}}}}}}
				home := t.TempDir()
				t.Cleanup(computer.SetGOOS(c.goos))

				got, lerr := launcher.CheckSpec(cfg, home, launcher.Request{Fleet: "work", Harness: harness, Dir: repo,
					Skill: launcher.Skill{Kind: "commodore"}})

				if !c.refused {
					if lerr != nil || got.Skill != "jasonbuffin:commodore" {
						t.Errorf("CheckSpec = %q, %+v, want jasonbuffin:commodore accepted", got.Skill, lerr)
					}
					return
				}
				want := "This Commodore doesn't run on Windows yet"
				if lerr == nil || lerr.Msg != want || lerr.Status < http.StatusBadRequest || lerr.Status >= http.StatusInternalServerError {
					t.Errorf("CheckSpec = %+v, want a 4xx refusal saying %q", lerr, want)
				}
				if _, lerr := launcher.CheckSpec(cfg, home, launcher.Request{Fleet: "work", Harness: harness, Dir: repo,
					Skill: launcher.Skill{Kind: "none"}}); lerr != nil {
					t.Errorf("a ship with no skill = %+v, want accepted", lerr)
				}
				for _, name := range []string{"jasonbuffin:commodore", "/commodore"} {
					if _, lerr := launcher.CheckSpec(cfg, home, launcher.Request{Fleet: "work", Harness: harness, Dir: repo,
						Skill: launcher.Skill{Kind: "skill", Name: name}}); lerr == nil || lerr.Msg != want {
						t.Errorf("skill %q = %+v, want the refusal %q", name, lerr, want)
					}
				}
				if _, lerr := launcher.CheckSpec(cfg, home, launcher.Request{Fleet: "work", Harness: harness, Dir: repo,
					Skill: launcher.Skill{Kind: "skill", Name: "tdd"}}); lerr != nil {
					t.Errorf("another skill = %+v, want accepted", lerr)
				}
			})
		}
	}
}
