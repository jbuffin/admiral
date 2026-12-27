package shipconv

// The permission prompts of a Copilot ship or boat that runs no --ui-server, as its transcript shows them.

import (
	"errors"
	"io/fs"
	"slices"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
)

// promptReader follows one transcript, so a long session is read whole only once.
type promptReader struct {
	mu   sync.Mutex
	path string
	r    *conversation.Reader
}

// TranscriptPrompts is the permission prompts open in the transcript of a Copilot ship, or of its boat crew, that was
// started without a server; applies is false when it has one, which answers for itself. Unreadable is unknown.
func (s *Service) TranscriptPrompts(session, crew string) (p conversation.Prompts, applies bool) {
	loc, ok, none := s.locateBoat(session, crew)
	switch {
	case loc.served:
		return conversation.Prompts{}, false
	case !ok || none || loc.harness != "copilot":
		return conversation.Prompts{Absent: true}, true
	}
	v, _ := s.promptReaders.LoadOrStore(key(session, crew), &promptReader{})
	pr := v.(*promptReader)
	pr.mu.Lock()
	defer pr.mu.Unlock()
	f, _, path, err := loc.open(true)
	if err != nil || f == nil {
		return conversation.Prompts{Absent: err == nil || errors.Is(err, fs.ErrNotExist)}, true
	}
	defer f.Close()
	if pr.path != path {
		pr.path, pr.r = path, conversation.NewWholeReader(conversation.Options{Harness: loc.harness, Keep: conversation.TextOnly, MaxBytes: 1})
	}
	p, err = pr.r.Prompts(f)
	if err != nil {
		return conversation.Prompts{}, true
	}
	if start, ok := launchStart(loc, crew); ok {
		p = p.Since(start.UnixMilli())
	}
	if crew == "" {
		n := s.liveRoundOf(loc.ship)
		p.Open = slices.Clone(p.Open)
		for i := range p.Open {
			if p.Open[i].Item != "" {
				p.Open[i].Item = idIn(n, p.Open[i].Item)
			}
		}
	}
	return p, true
}

// launchStart is when the process of a ship, or of its boat crew, was started; what was asked before it is not waiting.
func launchStart(loc where, crew string) (time.Time, bool) {
	launched := loc.ship.Launched
	if crew != "" {
		launched = loc.boatLaunched
	}
	start, err := time.Parse(time.RFC3339, launched)
	return start, err == nil
}
