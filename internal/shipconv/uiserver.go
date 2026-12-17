package shipconv

// A Copilot ship's or crew boat's live conversation from its --ui-server, and the file when the server is not there.

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

// uiServerPort is the loopback port Admiral gave a ship's or boat's Copilot with --ui-server --port, read from the start
// command, which the pane cannot rewrite.
func uiServerPort(startCmd string) (int, bool) {
	if _, on := transcriptfs.StartFlag(startCmd, "--ui-server"); !on {
		return 0, false
	}
	v, ok := transcriptfs.StartFlag(startCmd, "--port")
	n, err := strconv.Atoi(v)
	if !ok || err != nil || n < 1 || n > 65535 {
		return 0, false
	}
	return n, true
}

// observe follows the pane's server until ctx ends. A missing or refusing server is the ordinary case, so it
// retries slowly and the file serves meanwhile.
func (s *Service) observe(ctx context.Context, w *watch, port int) {
	first, most := orDefault(s.uiRetry, time.Second), 15*time.Second
	wait := first
	for ctx.Err() == nil {
		if s.ownsPort(w.loc.pane, port) {
			began := time.Now()
			// The listener is checked again after connect, before the session id goes out.
			_ = conversation.ObserveUIServerChecked(ctx, port, w.loc.id, w.server, func() bool { return s.ownsPort(w.loc.pane, port) })
			if time.Since(began) > 10*time.Second {
				wait = first
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, most)
	}
}

// OpenHandle is the open answer handle for a ship's tool call. A ship has one only while its conversation is open.
func (s *Service) OpenHandle(session, toolCallID string) (conversation.AnswerHandle, bool) {
	r := s.serverOf(session)
	if r == nil {
		return conversation.AnswerHandle{}, false
	}
	return r.Handle(toolCallID)
}

// Answer sends the engineer's answer to a ship's open request.
func (s *Service) Answer(ctx context.Context, session, requestID string, a conversation.Answer) conversation.AnswerOutcome {
	r := s.serverOf(session)
	if r == nil {
		return conversation.AnswerOutcome{Status: conversation.CannotAnswer, Reason: "the ship has no server connection"}
	}
	return r.Answer(ctx, requestID, a)
}

func (s *Service) serverOf(session string) *conversation.ServerReader {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w := s.watches[key(session, "")]; w != nil {
		return w.server
	}
	return nil
}

func (s *Service) panePID(pane string) (int, bool) {
	if pane == "" || s.Ships == nil || s.Ships.Host == nil {
		return 0, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pid, err := s.Ships.Host.ReadPanePID(ctx, sessionhost.PaneID(pane))
	return pid, err == nil
}

func (s *Service) ownsPort(pane string, port int) bool {
	if s.owns != nil {
		return s.owns(pane, port)
	}
	pid, ok := s.panePID(pane)
	return ok && listenerBelongsTo(port, pid)
}

const probeWait = 5 * time.Second

// listenerBelongsTo is true when every process listening on the port is the pane's process or one of its
// descendants. A foreign server on a taken port would answer session.resume for a session it does not own,
// so the observer attaches only to its own. Unknown counts as no.
func listenerBelongsTo(port, panePID int) bool {
	ctx, cancel := context.WithTimeout(context.Background(), probeWait)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsof", "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-t").Output()
	if err != nil {
		return false
	}
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		if n, err := strconv.Atoi(f); err == nil {
			pids = append(pids, n)
		}
	}
	return descendsFrom(pids, panePID, func(pid int) (int, bool) {
		out, err := exec.CommandContext(ctx, "ps", "-o", "ppid=", "-p", strconv.Itoa(pid)).Output()
		n, perr := strconv.Atoi(strings.TrimSpace(string(out)))
		return n, err == nil && perr == nil
	})
}

// descendsFrom is true when pids is not empty and each is root or has it among its ancestors.
func descendsFrom(pids []int, root int, parent func(int) (int, bool)) bool {
	if len(pids) == 0 || root <= 1 {
		return false
	}
	for _, pid := range pids {
		ok := false
		for hops := 0; hops < 64 && pid > 1; hops++ {
			if pid == root {
				ok = true
				break
			}
			var found bool
			if pid, found = parent(pid); !found {
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}
