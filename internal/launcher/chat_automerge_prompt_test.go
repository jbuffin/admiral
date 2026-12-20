// What every chat harness is told about auto-merge for a campaign.
package launcher

import (
	"strings"
	"testing"
)

func TestEveryChatPromptTurnsAutoMergeOnOnlyWhenTheEngineerAsks(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{"claude", "codex", "copilot"} {
		prompt := chatPromptFor(harness)
		i := strings.Index(prompt, "auto_merge")
		if i < 0 {
			t.Errorf("%s prompt never names auto_merge", harness)
			continue
		}
		near := strings.ToLower(prompt[max(0, i-500):min(len(prompt), i+600)])
		for _, want := range []string{"work_on_campaign", "merge automatically", "otherwise", "github allows", "campaign page"} {
			if !strings.Contains(near, want) {
				t.Errorf("%s prompt near auto_merge lacks %q: %q", harness, want, near)
			}
		}
	}
}

func TestEveryChatPromptTurnsAShipsAutoMergeOnOnlyWhenTheEngineerAsks(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{"claude", "codex", "copilot"} {
		prompt := chatPromptFor(harness)
		i := strings.Index(prompt, "set_ship_auto_merge")
		if i < 0 {
			t.Errorf("%s prompt never names set_ship_auto_merge", harness)
			continue
		}
		near := strings.ToLower(prompt[max(0, i-600):min(len(prompt), i+600)])
		for _, want := range []string{"launch_ship", "auto_merge", "own words", "github allows", "ship page"} {
			if !strings.Contains(near, want) {
				t.Errorf("%s prompt near set_ship_auto_merge lacks %q: %q", harness, want, near)
			}
		}
	}
}
