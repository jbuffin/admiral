package ships

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// sessions is the host's snapshot of the ships, in name order.
func (s *Service) sessions() []sessionhost.Session {
	out, _ := s.Host.Snapshot()
	return out
}

// HostSessions is the host's snapshot of the ships, for readers outside this package that held the host.
func (s *Service) HostSessions() []sessionhost.Session { return s.sessions() }

// shipPane is the ship's own pane, never a crew boat's; a ship the snapshot has no pane for is read from the host, and one it cannot name is an error, never a skipped write.
func (s *Service) shipPane(ctx context.Context, session string) (sessionhost.PaneID, error) {
	sessions, _ := s.Host.Snapshot()
	for _, sess := range sessions {
		if sess.Name == session && sess.PaneID != "" {
			return sessionhost.PaneID(sess.PaneID), nil
		}
	}
	sess, err := s.Host.ReadSession(ctx, session)
	if err != nil {
		return "", err
	}
	if sess.PaneID == "" {
		return "", fmt.Errorf("ship %s has no pane: %w", session, sessionhost.ErrPaneGone)
	}
	return sessionhost.PaneID(sess.PaneID), nil
}

// setShipState writes a state change on the ship's pane.
func (s *Service) setShipState(ctx context.Context, session, state, reason string) error {
	pane, err := s.shipPane(ctx, session)
	if err != nil {
		return err
	}
	return s.Host.SetOptions(ctx, sessionhost.PaneTarget(pane), sessionhost.StateOptions(reason, false, state))
}

func (s *Service) setShipNeedsYou(ctx context.Context, session, reason string) error {
	return s.setShipState(ctx, session, "needs_you", reason)
}

func (s *Service) setShipWorking(ctx context.Context, session string) error {
	return s.setShipState(ctx, session, "working", "")
}

// setPaneState names the pane by its id, so a crew boat's write never lands on the ship's pane.
func (s *Service) setPaneState(ctx context.Context, pane, state, reason string) error {
	return s.Host.SetOptions(ctx, sessionhost.PaneTarget(sessionhost.PaneID(pane)), sessionhost.StateOptions(reason, false, state))
}

// markStopAnsweredOn records which route answered the stop, or clears the mark when value is empty.
func (s *Service) markStopAnsweredOn(ctx context.Context, pane sessionhost.PaneID, value string) error {
	return s.Host.SetOptions(ctx, sessionhost.PaneTarget(pane), sessionhost.StopAnsweredOptions(value))
}

// unsetShipPaneOption removes an option from the ship's own pane, which wins over the session's.
func (s *Service) unsetShipPaneOption(ctx context.Context, session, name string) error {
	pane, err := s.shipPane(ctx, session)
	if err != nil {
		return err
	}
	return s.Host.SetOptions(ctx, sessionhost.PaneTarget(pane), sessionhost.UnsetOptions(name))
}

// setSessionOptions writes session options in name order; an empty value unsets the option.
func (s *Service) setSessionOptions(ctx context.Context, session string, opts map[string]string) error {
	names := make([]string, 0, len(opts))
	for n := range opts {
		names = append(names, n)
	}
	sort.Strings(names)
	list := make([]sessionhost.Option, 0, len(names))
	for _, n := range names {
		list = append(list, sessionhost.Option{Name: n, Value: opts[n], Unset: opts[n] == ""})
	}
	if len(list) == 0 {
		return nil
	}
	return s.Host.SetOptions(ctx, sessionhost.SessionTarget(session), list)
}

// readPaneOption is the pane's option; a pane that is gone reads as unset, since it holds nothing a caller can act on.
func (s *Service) readPaneOption(ctx context.Context, pane sessionhost.PaneID, name string) (string, error) {
	v, err := s.Host.ReadOption(ctx, sessionhost.PaneTarget(pane), name)
	if errors.Is(err, sessionhost.ErrPaneGone) {
		return "", nil
	}
	return v, err
}

// stampPaneActivity stamps a pane as a hook does.
func (s *Service) stampPaneActivity(ctx context.Context, pane string, at time.Time) error {
	return s.Host.SetOptions(ctx, sessionhost.PaneTarget(sessionhost.PaneID(pane)), sessionhost.ActivityOptions(at))
}

// readPaneFacts reads a ship's transcript option, start command and rollouts option; one failed read leaves all three empty.
func (s *Service) readPaneFacts(ctx context.Context, pane sessionhost.PaneID) (transcript, startCmd, rollouts string, err error) {
	if transcript, err = s.readPaneOption(ctx, pane, "transcript"); err != nil {
		return "", "", "", err
	}
	if startCmd, err = s.Host.ReadPaneStartCommand(ctx, pane); err != nil {
		return "", "", "", err
	}
	if rollouts, err = s.readPaneOption(ctx, pane, "rollouts"); err != nil {
		return "", "", "", err
	}
	return transcript, startCmd, rollouts, nil
}
