package shipconv

// The one connection to each --ui-server, held by the conversation's watch, the allow rules and a permission stop.

import (
	"context"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
)

// linkID is what a connection was made for; a change in any of it means another connection.
type linkID struct {
	launched, pane, id string
	port               int
}

type uiLink struct {
	session, crew  string
	of             linkID
	reader         *conversation.ServerReader
	cancel         context.CancelFunc
	watched, ruled bool
	stopped        bool
	lostAt         time.Time // since when a released stop has waited for a server to say what is open
}

func launchedOf(loc where) string { return loc.ship.Launched + "|" + loc.boatLaunched }

// linkLocked is the connection for loc, dialing it unless the one held is still for the same launch.
func (s *Service) linkLocked(k string, loc where) *uiLink {
	of := linkID{launchedOf(loc), loc.pane, loc.id, loc.port}
	old := s.links[k]
	if old != nil && old.of == of {
		return old
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &uiLink{session: loc.ship.Session, crew: loc.crew, of: of, cancel: cancel,
		reader: conversation.NewServerReader(conversation.Options{Harness: "copilot"})}
	if old != nil {
		old.cancel()
		l.watched, l.ruled, l.stopped = old.watched, old.ruled, old.stopped
	}
	if s.links == nil {
		s.links = map[string]*uiLink{}
	}
	s.links[k] = l
	go s.observe(ctx, of.pane, of.id, of.port, l.reader)
	if l.crew == "" { // a boat's prompts are its own to clear and are never answered by rule
		go s.tend(ctx, l)
	}
	return l
}

// releaseLocked drops one holder's claim and closes the connection when none is left.
func (s *Service) releaseLocked(k string, drop func(*uiLink)) {
	l := s.links[k]
	if l == nil {
		return
	}
	drop(l)
	if !l.watched && !l.ruled && !l.stopped {
		l.cancel()
		delete(s.links, k)
	}
}

func unwatch(l *uiLink) { l.watched = false }
func unrule(l *uiLink)  { l.ruled = false }
func unstop(l *uiLink)  { l.stopped = false }

// readerOf is the live reader of a ship's or boat's conversation, nil with no connection.
func (s *Service) readerOf(k string) *conversation.ServerReader {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.links[k]; l != nil {
		return l.reader
	}
	return nil
}

// tend acts on a ship's prompts as they open and close, watched or not. It is the reader's only caller of
// TerminalClosed, and never runs on the read loop, as an answer waits for a reply that loop delivers.
func (s *Service) tend(ctx context.Context, l *uiLink) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.reader.Moved():
		}
		if terminal, denied := l.reader.TerminalClosed(); terminal && s.TerminalAnswered != nil {
			s.TerminalAnswered(l.session, denied)
		}
		for _, h := range l.reader.Asked() {
			s.answerByRule(ctx, l, h)
		}
	}
}
