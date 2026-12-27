package ships

import (
	"context"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/keymap"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// enterPause is how long Codex needs between a paste and the Enter that submits it.
const enterPause = 300 * time.Millisecond

// TypeResume types only while the ship needs you because its turn ended (reason
// `stop`), never into a crew boat. One line goes in literally, so a slash command
// runs; more lines go as one bracketed paste. A Copilot ship's text waits, held,
// while another input to the pane is under way or its message box can't be seen.
func (s *Service) TypeResume(session, text string) (afloat, typed bool, err error) {
	sess, ok, err := s.findOne(session)
	if err != nil {
		return true, false, err // afloat: the text waits, it is not finished for a ship that is gone
	}
	if !ok {
		// Before its server's first snapshot a ship is missing: wait, so a
		// restart does not finish a text for a ship that is still afloat.
		return !s.Host.ReadAll(), false, nil
	}
	sh := s.ship(sess)
	if !IsLive(sh.Status) {
		return false, false, nil
	}
	if sh.Status == StatusUnderway || sh.Reason != "stop" || sess.PaneID == "" {
		return true, false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if sh.Harness == "copilot" {
		mu := s.paneLock(sessionhost.PaneID(sess.PaneID))
		// Not waited for: callers hold locks of their own, and try again.
		if !mu.TryLock() {
			return true, false, keymap.ErrHeld
		}
		defer mu.Unlock()
	}
	typed, err = s.typeAtPrompt(ctx, sessionhost.PaneID(sess.PaneID), session, sh.Harness, text)
	return true, typed, err
}

// typeAtPrompt types text into the pane's prompt and submits it. typed is true once the text is in the prompt, even when Enter failed: typing it again would double it.
// A Copilot caller holds the pane's lock.
func (s *Service) typeAtPrompt(ctx context.Context, pane sessionhost.PaneID, session, harness, text string) (typed bool, err error) {
	if harness == "copilot" {
		return s.sendCopilot(ctx, pane, session, "", text, strings.Contains(text, "\n"))
	}
	if !strings.Contains(text, "\n") {
		err = s.Host.SendText(ctx, pane, text)
	} else {
		err = s.Host.Paste(ctx, pane, text, true)
	}
	if err != nil {
		return false, err
	}
	if harness == "codex" {
		time.Sleep(enterPause)
	}
	if err := s.Host.SendKey(ctx, pane, sessionhost.KeyEnter); err != nil {
		return true, err
	}
	return true, nil
}
