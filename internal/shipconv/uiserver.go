package shipconv

// A Copilot ship's or crew boat's live conversation from its --ui-server, and the file when the server is not there.

import (
	"context"
	"net/netip"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/proctree"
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
func (s *Service) observe(ctx context.Context, pane, sessionID string, port int, r *conversation.ServerReader) {
	first, most := orDefault(s.uiRetry, time.Second), 15*time.Second
	wait := first
	for ctx.Err() == nil {
		if s.ownsPort(pane, port, netip.AddrPort{}) == proctree.OwnerPane {
			began := time.Now()
			// The listener is checked again after connect, before the session id goes out.
			_ = conversation.ObserveUIServerChecked(ctx, port, sessionID, r, func(client netip.AddrPort) proctree.Owner { return s.ownsPort(pane, port, client) })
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

// OpenHandle is the open answer handle for a ship's tool call. A ship has one while its conversation is open, or while an
// allow rule could answer its prompts.
func (s *Service) OpenHandle(session, toolCallID string) (conversation.AnswerHandle, bool) {
	r := s.serverOf(session)
	if r == nil {
		return conversation.AnswerHandle{}, false
	}
	return r.Handle(toolCallID)
}

// OpenHandleOfItem is the open answer handle for a ship's conversation item, by the id a client received.
func (s *Service) OpenHandleOfItem(session, itemID string) (conversation.AnswerHandle, bool) {
	r := s.serverOf(session)
	if r == nil {
		return conversation.AnswerHandle{}, false
	}
	return r.HandleOfItem(itemID)
}

// ItemSettled says whether the prompt of a ship's conversation item ended, as the reader saw it.
func (s *Service) ItemSettled(session, itemID string) bool {
	r := s.serverOf(session)
	return r != nil && r.ItemSettled(itemID)
}

// PermissionOpen says whether a permission prompt other than except is open on the ship.
func (s *Service) PermissionOpen(session, except string) bool {
	r := s.serverOf(session)
	return r != nil && r.PermissionOpen(except)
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
	return s.readerOf(key(session, ""))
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

// ownsPort judges the listener on port, or with a client address the server's end of that connection.
func (s *Service) ownsPort(pane string, port int, client netip.AddrPort) proctree.Owner {
	if s.owns != nil {
		return s.owns(pane, port, client)
	}
	if pid, ok := s.panePID(pane); ok && listenerBelongsTo(port, pid) {
		return proctree.OwnerPane
	}
	return proctree.OwnerOther
}

const probeWait = 5 * time.Second

// listenerBelongsTo is true when every process listening on the port is the pane's process or one of its
// descendants. A foreign server on a taken port would answer session.resume for a session it does not own,
// so the observer attaches only to its own. Unknown counts as no.
func listenerBelongsTo(port, panePID int) bool {
	if runtime.GOOS == "linux" {
		return listenerBelongsToProc("/proc", port, panePID)
	}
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
	return proctree.DescendsFrom(pids, panePID, proctree.Parent(ctx))
}

// listenerBelongsToProc is listenerBelongsTo read from /proc, so a Linux machine needs neither lsof nor ps.
func listenerBelongsToProc(root string, port, panePID int) bool {
	return proctree.DescendsFrom(proctree.ListenersOnPort(root, port), panePID, proctree.ParentFromProc(root))
}
