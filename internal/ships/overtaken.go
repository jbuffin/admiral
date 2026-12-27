package ships

// The permission stop of a prompt still open after a hook for something beside it wrote working.

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// restoredStop is the stop id last given to these prompts, so hook after hook raises one card and one push.
type restoredStop struct {
	requests []string
	stopID   string
}

// keyed records which overtaking a person's keystroke has seen: its clear stands until another one.
func (s *Service) keyed(session string) {
	if s.ServerOvertaken != nil {
		mark, _, _ := s.ServerOvertaken(session)
		s.keyedPast.Store(session, mark)
	}
}

func (s *Service) restoreOvertakenStops() {
	if s.ServerOvertaken == nil {
		return
	}
	for _, sess := range s.sessions() {
		if sess.IsShip() && !sess.PaneDead && sess.PaneID != "" && sess.Options["harness"] == "copilot" && sess.State == "working" {
			s.restoreOvertakenStop(ruledPane{sess.Name, sess.PaneID})
		}
	}
}

func (s *Service) restoreOvertakenStop(p ruledPane) {
	waiting := func() (string, bool) {
		mark, requestID, ok := s.ServerOvertaken(p.session)
		seen, _ := s.keyedPast.Load(p.session)
		return requestID, ok && seen != mark
	}
	// Taken before the transcript is read, so the prompt it shows open ends after it.
	raised := time.Now().UnixMilli()
	if _, ok := waiting(); !ok {
		return
	}
	mu, _ := s.answering.LoadOrStore(p.pane, new(sync.Mutex))
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pane := sessionhost.PaneID(p.pane)
	// Only working is overwritten: a stop of any other kind is newer than the prompt's.
	if state, err := s.readPaneOption(ctx, pane, "state"); err != nil || state != "working" {
		return
	}
	requestID, ok := waiting()
	if !ok {
		return
	}
	opts := sessionhost.StateOptions(permissionPromptReason, false, "needs_you")
	opts = append(opts, sessionhost.Option{Name: sessionhost.OptRaised, Value: strconv.FormatInt(raised, 10)})
	prev, _ := s.restored.Load(p)
	answered, err := s.readPaneOption(ctx, pane, sessionhost.OptStopAnswered)
	if err != nil {
		return
	}
	marked, _, _ := strings.Cut(answered, " ")
	for i := range opts {
		if opts[i].Name != sessionhost.OptStopID {
			continue
		}
		if old, had := prev.(restoredStop); had && slices.Contains(old.requests, requestID) && old.stopID != marked {
			opts[i].Value = old.stopID
		}
		s.restored.Store(p, restoredStop{[]string{requestID}, opts[i].Value})
	}
	if err := s.Host.SetOptions(ctx, sessionhost.PaneTarget(pane), opts); err == nil {
		_ = s.Host.SyncSession(ctx, p.session)
		s.broadcast()
	}
}
