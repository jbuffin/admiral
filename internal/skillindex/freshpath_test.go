package skillindex_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/skillindex"
)

func TestSkillFoldersFollowTheHomeVariablesWhateverTheirSpellingOnWindows(t *testing.T) {
	t.Cleanup(childenv.SetGOOS("windows"))
	home := t.TempDir()
	dirs := skillindex.LooseDirs("codex", []string{"Home=" + home})
	want := filepath.Join(home, ".agents", "skills")
	if len(dirs) == 0 || dirs[0].Dir != want {
		t.Errorf("LooseDirs = %+v, want %s first", dirs, want)
	}
}

func TestPluginSkillsFollowTheCacheVariableWhateverItsSpellingOnWindows(t *testing.T) {
	t.Cleanup(childenv.SetGOOS("windows"))
	cache, plugin := t.TempDir(), t.TempDir()
	for path, body := range map[string]string{
		filepath.Join(cache, "installed_plugins.json"):         `{"plugins":{"tools@shop":[{"scope":"user","installPath":"` + filepath.ToSlash(plugin) + `"}]}}`,
		filepath.Join(plugin, ".claude-plugin", "plugin.json"): `{"name":"tools"}`,
		filepath.Join(plugin, "skills", "saw", "SKILL.md"):     "---\nname: saw\ndescription: cuts\n---\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := skillindex.PluginSkills("claude",
		[]string{"claude_config_dir=" + t.TempDir(), "claude_code_plugin_cache_dir=" + cache}, "tools@shop")
	if err != nil || !slices.Equal(got, []string{"saw"}) {
		t.Errorf("PluginSkills = %q, %v; want saw", got, err)
	}
}
