// AdmiralBot's prompt says what to do when a launch names something merged or closed, or something unread.
package launcher

import (
	"slices"
	"strings"
	"testing"
)

func TestEveryChatPromptSaysWhatToDoAboutMergedClosedAndUncheckedItems(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{"claude", "codex", "copilot"} {
		prompt := chatPromptFor(harness)
		i := strings.Index(prompt, "known_closed")
		if i < 0 {
			t.Errorf("%s prompt never names known_closed", harness)
			continue
		}
		near := strings.ToLower(prompt[max(0, i-500):min(len(prompt), i+500)])
		for _, want := range []string{"merged", "closed", "purpose", "could not be checked"} {
			if !strings.Contains(near, want) {
				t.Errorf("%s prompt near known_closed lacks %q: %q", harness, want, near)
			}
		}
	}
}

func TestStaleLinksEveryChatPromptCoversTheThreeToolsThatSendAShipText(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{"claude", "codex", "copilot"} {
		sentences := strings.Split(chatPromptFor(harness), ". ")
		for _, tool := range []string{"message_ship", "next_prompt", "wake_ship"} {
			if !slices.ContainsFunc(sentences, func(s string) bool {
				return strings.Contains(s, tool) && (strings.Contains(s, "merged") || strings.Contains(s, "known_closed"))
			}) {
				t.Errorf("%s prompt has no sentence naming %s with merged links or known_closed", harness, tool)
			}
		}
	}
}
