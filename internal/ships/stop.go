package ships

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/keymap"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// StopAnswered is who answered a stop: Via is "admiralbot" for the AdmiralBot actor token and empty for the engineer.
type StopAnswered struct {
	StopID string `json:"stop_id"`
	Via    string `json:"via,omitempty"`
}

// StopAnswer answers one stop of a ship: a permission prompt by Choice ("allow" or "deny"), a finished turn by Text.
// Reason is the reason the card was posted for; the answer holds only while the pane's live state, Reason and StopID still match.
type StopAnswer struct {
	StopID string
	Reason string
	Choice string
	Text   string
}

// ErrStopMoved is AnswerStop's refusal when the pane no longer waits on that stop; nothing was sent.
var ErrStopMoved = errors.New("the ship is no longer at that stop")

// StopRefused is AnswerStop's refusal of an answer the stop cannot take: a menu with no recorded keys, an unknown choice, text that cannot be typed.
type StopRefused struct{ Msg string }

func (e *StopRefused) Error() string { return e.Msg }

// AnswerStop takes the pane's answer lock, re-reads the live state, reason and stop id, and only then sends the keys or types the text.
func (s *Service) AnswerStop(ctx context.Context, session string, a StopAnswer) error {
	sess, ok := s.find(session)
	if !ok {
		return ErrNotFound
	}
	// A name on two servers is refused: answering either would be a guess.
	if _, _, err := s.findOne(session); err != nil {
		return &StopRefused{err.Error()}
	}
	pane, err := s.shipPane(ctx, session)
	if err != nil {
		return fmt.Errorf("ship %s could not be read: %w", session, err)
	}
	// The same mutex serveAnswer holds: a second answer must see what the first did.
	mu, _ := s.answering.LoadOrStore(string(pane), new(sync.Mutex))
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	// Not the request's context: a client that hangs up must not leave a half-sent answer.
	ctx2, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	live := map[string]string{}
	for _, name := range []string{"state", "reason", sessionhost.OptStopID, sessionhost.OptStopAnswered} {
		v, err := s.readPaneOption(ctx2, pane, name)
		if err != nil {
			return fmt.Errorf("ship %s could not be read: %w", session, err)
		}
		live[name] = v
	}
	if status(sess, time.Now()) == StatusAnchored || live["state"] != "needs_you" || live["reason"] != a.Reason || !stopStillOpen(a.StopID, live[sessionhost.OptStopID], live[sessionhost.OptStopAnswered]) {
		return ErrStopMoved
	}
	if a.Reason != "stop" && s.terminalOnly(sess.Options["harness"], sess.Options["launched"], pane) {
		return &StopRefused{answerInTerminal}
	}
	via := viaOfCtx(ctx)
	mark := a.StopID
	if via != "" {
		mark += " " + via
	}
	if a.Reason == "stop" {
		text := a.Text
		switch {
		case a.Choice != "":
			return &StopRefused{"a finished turn takes text, not a choice"}
		case !inbox.Typable(text):
			return &StopRefused{"the text is empty or holds a control character, so it can't be typed at a prompt"}
		case via != "" && runsAsCommand(text):
			return &StopRefused{"AdmiralBot may give a ship a prompt, never a harness command: the text can't start with / or !"}
		case len(text) > sessionhost.MaxPaste:
			return &StopRefused{fmt.Sprintf("the text is %d bytes; at most %d", len(text), sessionhost.MaxPaste)}
		}
		// A Copilot message can be held, which answers nothing, so its stop is marked only once it is sent.
		copilot := sess.Options["harness"] == "copilot"
		if !copilot {
			if err := s.markStopAnsweredOn(ctx2, pane, mark); err != nil {
				return err
			}
		}
		// AdmiralBot's words are held until their record is written, so the chat never shows them as the engineer's.
		var held *conversation.Sent
		if via != "" {
			words := strings.TrimSpace(text)
			h := conversation.NewSent(words, 0, len(words))
			held = &h
			s.holdBotSend(session, h)
		}
		typed, err := s.typeAtPrompt(ctx2, pane, session, sess.Options["harness"], text)
		unconfirmed := errors.Is(err, keymap.ErrUnconfirmed)
		sent := typed && !unconfirmed
		switch {
		case sent && copilot:
			_ = s.markStopAnsweredOn(context.WithoutCancel(ctx2), pane, mark)
		case !sent && !copilot:
			_ = s.markStopAnsweredOn(ctx2, pane, "")
		}
		fields := map[string]any{"live": true}
		var written func(error)
		if held != nil {
			fields["sent"] = held
			written = func(error) { s.dropBotSend(session, *held) }
		}
		switch {
		case sent:
			s.record(outcomes.Record{Ship: session, Event: "resumed", Fields: withVia(fields, via)}, written)
		case held != nil && !unconfirmed:
			// An unconfirmed send stays held: a message that did arrive is still shown as the actor's.
			s.dropBotSend(session, *held)
		}
		if err == nil && !typed {
			return ErrStopMoved
		}
		return err
	}
	if a.Text != "" {
		return &StopRefused{"a permission prompt takes a choice, not text"}
	}
	if a.Choice != "allow" && a.Choice != "deny" {
		return &StopRefused{"the choice is allow or deny"}
	}
	t := target{pane: pane, what: "ship " + session, harness: sess.Options["harness"], needsYou: true, reason: a.Reason,
		clearSeen: func() error { _, err := s.InputSeen(session); return err }}
	keys, _, why := s.answerKeys(ctx2, t, session, answerRequest{Card: "permission", Reason: a.Reason, Choice: a.Choice})
	if why != "" {
		return &StopRefused{why}
	}
	another := t.harness == "copilot" && len(s.serverPrompts(session)) > 1
	if err := s.markStopAnsweredOn(ctx2, pane, mark); err != nil {
		return err
	}
	if err := s.Host.SendText(ctx2, pane, keys); err != nil {
		_ = s.markStopAnsweredOn(ctx2, pane, "")
		return fmt.Errorf("could not send the answer: %w", err)
	}
	if err := s.finishPermission(ctx2, t, session, a.Choice, "keys", "", another); err != nil || !another {
		return err
	}
	s.stopForTheRest(ctx2, t, session)
	return nil
}
