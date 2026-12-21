package launcher

import (
	"slices"
	"strings"
	"testing"
)

// promptSays is whether one sentence of the harness's chat prompt holds every phrase, case folded.
func promptSays(harness string, phrases ...string) bool {
	return slices.ContainsFunc(strings.Split(chatPromptFor(harness), ". "), func(sentence string) bool {
		s := strings.ToLower(sentence)
		for _, p := range phrases {
			if !strings.Contains(s, p) {
				return false
			}
		}
		return true
	})
}

func TestTheChatPromptSaysToAskWithAskQuestionAndNeverInPlainText(t *testing.T) {
	t.Parallel()
	for _, h := range []string{"claude", "codex", "copilot"} {
		if !promptSays(h, "ask_question", "never", "plain") {
			t.Errorf("%s: no sentence says to ask the engineer with ask_question and never in plain chat text", h)
		}
		if strings.Contains(chatPromptFor(h), "offer any follow-up work in plain text") {
			t.Errorf("%s: the prompt still tells AdmiralBot to offer follow-up work in plain text", h)
		}
	}
}

func TestTheChatPromptSaysToEndTheTurnAndActOnTheAnswerTurn(t *testing.T) {
	t.Parallel()
	for _, h := range []string{"claude", "codex", "copilot"} {
		if !promptSays(h, "[answer:", "end", "turn") {
			t.Errorf("%s: no sentence says to end the turn after asking and act on the [Answer: <id>] turn", h)
		}
		if strings.Contains(chatPromptFor(h), "call it again with wait_id until the engineer answers") {
			t.Errorf("%s: the prompt still tells AdmiralBot to loop on wait_id after every ask", h)
		}
	}
}

func TestTheChatPromptSaysToWaitOnlyOnAVoiceCallAndNeverOnSiri(t *testing.T) {
	t.Parallel()
	for _, h := range []string{"claude", "codex", "copilot"} {
		if !promptSays(h, "wait", "voice call", "siri", "never") {
			t.Errorf("%s: no sentence says to wait for the answer only on a [Voice call] turn and never on a [Siri] turn", h)
		}
	}
}
