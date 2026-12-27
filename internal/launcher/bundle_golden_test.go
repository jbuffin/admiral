// The Claude settings files a Mac or Linux launch gets are fixed byte for byte.
package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jbuffin/admiral/internal/allowrules"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/standing"
)

// ruledSettings is the --settings file a launch on goos gets in a repo with one allow rule.
func ruledSettings(t *testing.T, goos, home string) string {
	t.Helper()
	dir := t.TempDir()
	l := &Launcher{Home: home, GOOS: goos, Config: func() *config.Config { return &config.Config{} }}
	if err := l.AllowRules().Add("work", allowrules.Rule{Harness: "claude", Repo: RepoKey(dir), Rule: "Bash(make check)"}); err != nil {
		t.Fatal(err)
	}
	flags := l.ruledFlags(config.Fleet{Key: "work"}, "claude", dir)
	if len(flags) != 2 || flags[0] != "--settings" {
		t.Fatalf("flags = %q, want --settings and a file", flags)
	}
	return flags[1]
}

func wantGolden(t *testing.T, path, golden string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "golden", golden))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("%s differs from testdata/golden/%s:\n%s", filepath.Base(path), golden, got)
	}
}

func TestMacAndLinuxClaudeSettingsAreUnchanged(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			if err := writeBundle(goos, home); err != nil {
				t.Fatal(err)
			}
			wantGolden(t, ClaudeSettingsPath(home), "claude-settings.json")
			wantGolden(t, claudeChatSettingsPath(home), "chat-claude-settings.json")

			ruled := ruledSettings(t, goos, home)
			wantGolden(t, ruled, "claude-settings-ruled.json")
			// The name is a hash of the content, so a live ship's file never changes under it.
			if got, want := filepath.Base(ruled), "claude-settings-cca2c83adc952694.json"; got != want {
				t.Errorf("ruled settings file = %s, want %s", got, want)
			}
		})
	}
}

func TestMacAndLinuxCopilotHooksAreUnchanged(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			if err := writeBundle(goos, home); err != nil {
				t.Fatal(err)
			}
			wantGolden(t, filepath.Join(copilotPluginDir(home), "hooks.json"), "copilot-hooks.json")
		})
	}
}

func TestRestrictedShipsKeepTheMacAndLinuxHooks(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("testdata", "golden", "claude-settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want struct{ Hooks map[string]any }
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	delete(want.Hooks, "SessionStart")
	for _, level := range []standing.Restricted{standing.DraftFix, standing.Investigate} {
		var got struct{ Hooks map[string]any }
		if err := json.Unmarshal(settingsJSON(t, restrictedSettings("darwin", level, nestCheckout, "/home/x/admiral", nestTemp, nil)), &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Hooks, want.Hooks) {
			t.Errorf("%v hooks = %v, want %v", level, got.Hooks, want.Hooks)
		}
	}
}
