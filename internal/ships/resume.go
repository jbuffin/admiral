package ships

import (
	"context"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// enterPause is how long Codex needs between a paste and the Enter that submits it.
const enterPause = 300 * time.Millisecond

// TypeResume types only while the ship needs you because its turn ended (reason
// `stop`), never into a crew boat. One line goes in literally, so a slash command
// runs; more lines go as one bracketed paste.
func (s *Service) TypeResume(session, text string) (afloat, typed bool, err error) {
	sess, ok, err := s.findOne(session)
	if err != nil {
		return true, false, err // afloat: the text waits, it is not finished for a ship that is gone
	}
	if !ok {
		// Before its server's first snapshot a ship is missing: wait, so a
		// restart does not finish a text for a ship that is still afloat.
		return !s.view().ReadAll(), false, nil
	}
	sh := s.ship(sess)
	if sh.Status != StatusUnderway && sh.Status != StatusNeedsYou {
		return false, false, nil
	}
	if sh.Status != StatusNeedsYou || sh.Reason != "stop" || sess.PaneID == "" {
		return true, false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	typed, err = s.typeAtPrompt(ctx, sessionhost.PaneID(sess.PaneID), sh.Harness, text)
	return true, typed, err
}

// typeAtPrompt types text into the pane's prompt and submits it. typed is true once the text is in the prompt, even when Enter failed: typing it again would double it.
func (s *Service) typeAtPrompt(ctx context.Context, pane sessionhost.PaneID, harness, text string) (typed bool, err error) {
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
