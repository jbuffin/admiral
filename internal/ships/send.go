package ships

// Typing a message into Copilot, whose dialogs take the keys typed at them: the message box must be on the screen
// before the text goes in and before the one Enter. A dialog that opens between that last look and Enter still takes it.

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync"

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
func TypeIntoCopilot(ctx context.Context, host CopilotPane, pane sessionhost.PaneID, text string, paste bool, ready func(context.Context) (box string, ok bool)) (typed bool, err error) {
	text = sessionhost.PastedText(text, true)
	box, ok := ready(ctx)
	// A box that already holds the text was left by a send that stopped before Enter.
	if !ok || box != "" && squash(box) != squash(text) {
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
	landed, err := screen.waitFor(ctx, func(at string) bool {
		held, ok := keymap.CopilotBox(at)
		return ok && boxTook(held, text, typedNow, pasted)
	}, stepWait)
	if err != nil || !landed {
		return true, keymap.ErrUnconfirmed
	}
	// A prompt can have opened while the text went in.
	if held, ok := ready(ctx); !ok || !boxTook(held, text, typedNow, pasted) {
		return true, keymap.ErrUnconfirmed
	}
	if err := host.SendKey(ctx, pane, sessionhost.KeyEnter); err != nil {
		return true, keymap.ErrUnconfirmed
	}
	return true, nil
}

// sendCopilot is TypeIntoCopilot for a ship or boat, under the pane's lock, which the caller holds.
func (s *Service) sendCopilot(ctx context.Context, pane sessionhost.PaneID, session, crew, text string, paste bool) (typed bool, err error) {
	return TypeIntoCopilot(ctx, s.Host, pane, text, paste, func(ctx context.Context) (string, bool) {
		return s.copilotReady(ctx, pane, session, crew)
	})
}

// copilotReady is what the message box of a Copilot pane holds; ok is false when a prompt is open or Admiral can't tell.
func (s *Service) copilotReady(ctx context.Context, pane sessionhost.PaneID, session, crew string) (box string, ok bool) {
	if _, open, err := s.copilotPrompt(ctx, pane, session, crew); err != nil || open {
		return "", false
	}
	screen, err := s.Host.Capture(ctx, pane)
	if err != nil {
		return "", false
	}
	return keymap.CopilotBox(screen)
}

var collapsedPaste = regexp.MustCompile(`^\[Paste #\d+ - (\d+) lines\]$`)

// boxTook is whether the box shows the text typed into it.
func boxTook(box, text string, typedNow, pasted bool) bool {
	if squash(box) == squash(text) {
		return true
	}
	// Text taller than the box's room shows its last rows alone, which text only partly landed would not.
	if typedNow && strings.Contains(box, "\n") && strings.HasSuffix(squash(text), squash(box)) {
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
