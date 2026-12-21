package ships

// The needs-you stop of a Copilot prompt an allow rule answered.

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

func TestARuleAnswerClearsOnlyTheStopForAPermissionPrompt(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", nil)

	p.needsYou(permReason)
	p.s.RuleAnswered("alpha")
	waitUntil(t, "the permission stop is cleared", func() bool { return p.option("state") == "working" })

	p.needsYou("question")
	p.s.RuleAnswered("alpha")
	if st, why := p.option("state"), p.reason(); st != "needs_you" || why != "question" {
		t.Errorf("a question's stop after a rule answer = %s %s, want it left alone", st, why)
	}
}

func TestAPermissionStopForAPromptStillOpenStaysAfterARuleAnswered(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", nil)
	var open atomic.Bool
	checked := make(chan struct{}, 1)
	p.s.PermissionOpen = func(string) bool {
		if !open.Load() {
			return false
		}
		select {
		case checked <- struct{}{}:
		default:
		}
		return true
	}
	tmuxtest.Go(t, p.s.Run)

	p.s.RuleAnswered("alpha")
	open.Store(true) // the next prompt, one no rule covers
	p.needsYou(permReason)

	waitUntil(t, "the stop is checked against the open prompts", func() bool { return len(checked) == 1 })
	if st := p.option("state"); st != "needs_you" {
		t.Errorf("the state with a permission prompt open = %q, want needs_you", st)
	}
}

func TestAPermissionStopThatLandsAfterTheRuleAnsweredIsCleared(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", nil)
	tmuxtest.Go(t, p.s.Run)

	p.s.RuleAnswered("alpha")
	p.needsYou(permReason) // Copilot's notification hook is slower than the answer

	waitUntil(t, "the late permission stop is cleared", func() bool { return p.option("state") == "working" })
}

func TestEachLateStopWithinTheWindowOfARuleAnswerIsCleared(t *testing.T) {
	p := newAnswerPane(t, "copilot", nil)
	p.s.PermissionOpen = func(string) bool { return false }
	tmuxtest.Go(t, p.s.Run)

	p.s.RuleAnswered("alpha") // the first prompt
	p.s.RuleAnswered("alpha") // the second, before either hook landed

	for range 2 {
		p.needsYou(permReason)
		waitUntil(t, "a late hook's stop to be cleared", func() bool { return p.option("state") == "working" })
	}
}

func TestAPermissionStopAfterARuleAnswersWindowStays(t *testing.T) {
	p := newAnswerPane(t, "copilot", nil)
	now := time.Unix(1_700_000_000, 0)
	p.s.sentNow = func() time.Time { return now }
	p.s.PermissionOpen = func(string) bool { return false }
	p.s.RuleAnswered("alpha")

	now = now.Add(time.Minute)
	p.needsYou(permReason)
	p.s.clearLateRuleStops()

	if st := p.option("state"); st != "needs_you" {
		t.Errorf("state = %q, want needs_you", st)
	}
}

func TestAStopKeptForAnOpenPromptIsNotClearedByAnOlderRuleAnswer(t *testing.T) {
	p := newAnswerPane(t, "copilot", nil)
	open := true
	p.s.PermissionOpen = func(string) bool { return open }
	p.needsYou(permReason)
	p.s.RuleAnswered("alpha")

	open = false // the person answered it in the terminal
	p.s.clearLateRuleStops()

	if st := p.option("state"); st != "needs_you" {
		t.Errorf("state = %q, want needs_you", st)
	}
}
