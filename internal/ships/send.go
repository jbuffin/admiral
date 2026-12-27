package ships

// Typing a message into Copilot, whose dialogs take the keys typed at them: the message box must be on the screen
// before the text goes in and before the one Enter. A dialog that opens between that last look and Enter still takes it.

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/keymap"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// paneLock is what every input to one pane is taken in turn under.
func (s *Service) paneLock(pane sessionhost.PaneID) *sync.Mutex {
	mu, _ := s.answering.LoadOrStore(string(pane), new(sync.Mutex))
	return mu.(*sync.Mutex)
}

// CopilotPane is what typing into a Copilot pane needs of a session host.
type CopilotPane interface {
	Capture(ctx context.Context, pane sessionhost.PaneID) (string, error)
	Paste(ctx context.Context, pane sessionhost.PaneID, text string, keepLF bool) error
	SendText(ctx context.Context, pane sessionhost.PaneID, text string) error
	SendKey(ctx context.Context, pane sessionhost.PaneID, key sessionhost.Key) error
}

// TypeIntoCopilot types text into a Copilot pane and presses Enter once, so long as ready finds its message box.
// typed says whether the pane got any of it; a nil error says Enter was pressed, not that Copilot took the message.
func TypeIntoCopilot(ctx context.Context, host CopilotPane, pane sessionhost.PaneID, text string, paste bool, ready func(context.Context) (screen string, ok bool)) (typed bool, err error) {
	text = sessionhost.PastedText(text, true)
	// A leading ! turns the box into shell mode, where Enter runs the text as a command.
	if strings.HasPrefix(strings.TrimSpace(text), "!") {
		return false, keymap.ErrHeld
	}
	shown, ok := ready(ctx)
	if !ok {
		return false, keymap.ErrHeld
	}
	box, ok := boxTakes(shown, text)
	if !ok {
		return false, keymap.ErrHeld
	}
	typedNow := box == ""
	pasted := paste && typedNow
	if typedNow {
		if paste {
			err = host.Paste(ctx, pane, text, true)
		} else {
			err = host.SendText(ctx, pane, text)
		}
		if err != nil {
			return false, err
		}
	}
	screen := paneIO{capture: func(ctx context.Context) (string, error) { return host.Capture(ctx, pane) }}
	var took string
	landed, err := screen.waitFor(ctx, func(at string) bool {
		held, ok := keymap.CopilotBox(at)
		took = held
		return ok && boxTook(held, text, typedNow && keymap.CopilotBoxFull(at), pasted)
	}, stepWait)
	if err != nil || !landed {
		return true, keymap.ErrUnconfirmed
	}
	// A prompt can have opened while the text went in.
	at, ok := ready(ctx)
	if !ok {
		return true, keymap.ErrUnconfirmed
	}
	if held, ok := keymap.CopilotBox(at); !ok || held != took {
		return true, keymap.ErrUnconfirmed
	}
	// The mode can have left the screen over a box that already held the text.
	if !typedNow && keymap.CopilotModeHidden(at) {
		return true, keymap.ErrUnconfirmed
	}
	if err := host.SendKey(ctx, pane, sessionhost.KeyEnter); err != nil {
		return true, keymap.ErrUnconfirmed
	}
	return true, nil
}

// sendCopilot is TypeIntoCopilot for a ship or boat, under the pane's lock, which the caller holds.
func (s *Service) sendCopilot(ctx context.Context, pane sessionhost.PaneID, session, crew, text string, paste bool) (typed bool, err error) {
	typed, err = TypeIntoCopilot(ctx, s.Host, pane, text, paste, func(ctx context.Context) (string, bool) {
		return s.copilotReady(ctx, pane, session, crew)
	})
	return typed, err
}

// boxTakes is the screen's message box and whether the text can go into it; one already holding the text was left by a
// send that stopped before Enter. A screen that names no mode doesn't say such text is no shell line.
func boxTakes(screen, text string) (box string, ok bool) {
	box, ok = keymap.CopilotBox(screen)
	if !ok || box == "" {
		return box, ok
	}
	return box, !keymap.CopilotModeHidden(screen) && squash(box) == squash(sessionhost.PastedText(text, true))
}

// copilotFree is whether the pane's message box can be seen and would take the text.
func (s *Service) copilotFree(ctx context.Context, pane sessionhost.PaneID, session, text string) bool {
	screen, ok := s.copilotReady(ctx, pane, session, "")
	if !ok {
		return false
	}
	_, ok = boxTakes(screen, text)
	return ok
}

// copilotReady is a Copilot pane's screen; ok is false when a prompt is open or Admiral can't tell.
func (s *Service) copilotReady(ctx context.Context, pane sessionhost.PaneID, session, crew string) (screen string, ok bool) {
	if _, open, err := s.copilotPrompt(ctx, pane, session, crew); err != nil || open {
		return "", false
	}
	screen, err := s.Host.Capture(ctx, pane)
	if err != nil {
		return "", false
	}
	_, ok = keymap.CopilotBox(screen)
	return screen, ok
}

var collapsedPaste = regexp.MustCompile(`^\[Paste #\d+ - (\d+) lines\]$`)

// boxTook is whether the box shows the text typed into it.
func boxTook(box, text string, scrolled, pasted bool) bool {
	if squash(box) == squash(text) {
		return true
	}
	// A full box shows the last rows alone of text taller than it.
	if scrolled && squash(box) != "" && strings.HasSuffix(squash(text), squash(box)) {
		return true
	}
	// Copilot writes a command's arguments hint after it.
	if strings.HasPrefix(text, "/") && !strings.Contains(text, "\n") {
		return strings.HasPrefix(box, text+" ")
	}
	if m := collapsedPaste.FindStringSubmatch(box); pasted && m != nil {
		return m[1] == strconv.Itoa(strings.Count(text, "\n")+1)
	}
	return false
}

// squash drops the white space the box's own wrapping and indenting change.
func squash(s string) string { return strings.Join(strings.Fields(s), "") }

// confirmCopilot waits for a sign that Copilot took the message Enter was pressed on: an empty box, which a queued or
// pending message leaves too, or a new prompt of its text in the transcript. A slash command writes no prompt.
func (s *Service) confirmCopilot(ctx context.Context, pane sessionhost.PaneID, text string, written func(string) bool) error {
	screen := paneIO{capture: func(ctx context.Context) (string, error) { return s.Host.Capture(ctx, pane) }}
	empty, err := screen.waitFor(ctx, func(at string) bool {
		held, ok := keymap.CopilotBox(at)
		return ok && held == ""
	}, stepWait)
	if err == nil && empty || written != nil && written(text) {
		return nil
	}
	return keymap.ErrUnconfirmed
}

// stopMark is which stop a pane waits at, as its own options say.
type stopMark struct{ state, reason, id string }

func (s *Service) stopAt(ctx context.Context, pane sessionhost.PaneID) (at stopMark, err error) {
	if at.state, err = s.readPaneOption(ctx, pane, "state"); err != nil {
		return at, err
	}
	if at.reason, err = s.readPaneOption(ctx, pane, "reason"); err != nil {
		return at, err
	}
	at.id, err = s.readPaneOption(ctx, pane, sessionhost.OptStopID)
	return at, err
}

// stopOpenedSince is whether the pane waits on a stop it did not at before, so nothing typed since may clear it.
func (s *Service) stopOpenedSince(ctx context.Context, pane sessionhost.PaneID, before stopMark) bool {
	now, err := s.stopAt(ctx, pane)
	return err != nil || now.state == "needs_you" && now != before
}

// copilotStopBefore goes before a prompt typed at a Copilot ship; opened then says a prompt of its own has come up.
func (s *Service) copilotStopBefore(name string) (opened func(context.Context) bool) {
	sess, ok := s.find(name)
	if !ok || sess.Options["harness"] != "copilot" {
		return func(context.Context) bool { return false }
	}
	pane := sessionhost.PaneID(sess.PaneID)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	before, readErr := s.stopAt(ctx, pane)
	return func(ctx context.Context) bool { return readErr == nil && s.stopOpenedSince(ctx, pane, before) }
}

// noteUnsent shows on the ship why a prompt Admiral typed by itself may not have reached it, until its next turn.
func (s *Service) noteUnsent(name, what string, why error) {
	sess, ok := s.find(name)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// On the pane, where the hook that starts a turn unsets it.
	note := []sessionhost.Option{{Name: sessionhost.OptUnsent, Value: what + ": " + why.Error()}}
	if err := s.Host.SetOptions(ctx, sessionhost.PaneTarget(sessionhost.PaneID(sess.PaneID)), note); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: %s: %v\n", name, what, err)
	}
	_ = s.Host.SyncSession(ctx, name)
	s.broadcast()
}

// NoteUnsentAnswers is noteUnsent for the answers typed at a ship from the Inbox.
func (s *Service) NoteUnsentAnswers(session string, why error) {
	s.noteUnsent(session, "Your Inbox answers", why)
}

// answeringStop goes before an input that answers the ship's stop, and what it returns after, told whether it was sent.
// Claude and Codex are marked before the input so a hook that follows cannot race the mark; a Copilot message can be
// held, so only the stop read before it is marked, and only once it was sent.
func (s *Service) answeringStop(ctx context.Context, t target, stopID, via string) (done func(sent bool)) {
	if t.harness != "copilot" {
		undo := s.markStopAnswered(ctx, t, stopID, via)
		return func(sent bool) {
			if !sent {
				undo()
			}
		}
	}
	if t.crew != "" || !t.needsYou || t.pane == "" {
		return func(bool) {}
	}
	id, err := stopID, error(nil)
	if id == "" {
		id, err = s.readPaneOption(ctx, t.pane, sessionhost.OptStopID)
	}
	return func(sent bool) {
		if sent && err == nil && id != "" {
			s.markStopAnswered(context.WithoutCancel(ctx), t, id, via)
		}
	}
}
