package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// StateOption is needs_you or working.
const StateOption = Prefix + "state"

// ReasonOption is set with needs_you and unset with working.
const ReasonOption = Prefix + "reason"

// tmux accepts the write on a dead pane without storing anything, so callers check PaneDead first.
func (h *Host) SetNeedsYou(ctx context.Context, session, reason string) error {
	return h.setPane(ctx, session, "needs_you", reason)
}

func (h *Host) SetWorking(ctx context.Context, session string) error {
	return h.setPane(ctx, session, "working", "")
}

// The reason goes first, in the same command list, so a poll never sees needs_you without it.
func (h *Host) setPane(ctx context.Context, session, state, reason string) error {
	return h.setPaneAt(ctx, h.shipPane(session), state, reason)
}

// SetPaneWorking names the pane by its id, so a crew boat's write never lands on the ship's pane.
func (h *Host) SetPaneWorking(ctx context.Context, paneID string) error {
	return h.setPaneAt(ctx, paneID, "working", "")
}

// StampPaneActivity sets the pane's activity stamp, the one a hook writes, so a key counts as the session's first sign of life.
func (h *Host) StampPaneActivity(ctx context.Context, paneID string, at time.Time) error {
	_, err := h.command(ctx, "set-option -p -t "+tmuxQuote(paneID)+" "+ActivityOption+" "+tmuxQuote(at.UTC().Format(time.RFC3339)))
	return err
}

// SetPaneNeedsYou names the pane by its id, like SetPaneWorking.
func (h *Host) SetPaneNeedsYou(ctx context.Context, paneID, reason string) error {
	return h.setPaneAt(ctx, paneID, "needs_you", reason)
}

func (h *Host) setPaneAt(ctx context.Context, pane, state, reason string) error {
	var cmds []string
	for _, o := range StateOptions(reason, false, state) {
		cmds = append(cmds, quotedLine(setOptionArgs("set-option", true, pane, o)))
	}
	_, err := h.commandList(ctx, cmds...)
	return err
}

// quotedLine is args as one control-mode command.
func quotedLine(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = tmuxQuote(a)
	}
	return strings.Join(q, " ")
}

// MarkStopAnswered records on the pane which route answered the stop with this id; value is "<id>" or "<id> <via>", and empty clears the mark.
func (h *Host) MarkStopAnswered(ctx context.Context, paneID, value string) error {
	if value == "" {
		_, err := h.command(ctx, "set-option -p -u -q -t "+tmuxQuote(paneID)+" "+Prefix+OptStopAnswered)
		return err
	}
	_, err := h.command(ctx, "set-option -p -t "+tmuxQuote(paneID)+" "+Prefix+OptStopAnswered+" "+tmuxQuote(value))
	return err
}

// UnsetPaneOption removes an Admiral option from a ship's own pane, which wins over the session's; a ship can set one there.
func (h *Host) UnsetPaneOption(ctx context.Context, session, name string) error {
	_, err := h.commandList(ctx, "set-option -p -u -q -t "+tmuxQuote(h.shipPane(session))+" "+Prefix+name)
	return err
}

// "=session:" would be the current window's active pane, which can be a crew boat's.
func (h *Host) shipPane(session string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id := h.sessions[session].PaneID; id != "" {
		return id
	}
	return "=" + session + ":^"
}

// An empty value unsets the option. Unlike a pane option, a session option is stored while
// the pane is dead.
func (h *Host) SetOptions(ctx context.Context, session string, opts map[string]string) error {
	names := make([]string, 0, len(opts))
	for n := range opts {
		names = append(names, n)
	}
	sort.Strings(names)
	target := tmuxQuote("=" + session + ":")
	cmds := make([]string, 0, len(names))
	for _, n := range names {
		if opts[n] == "" {
			cmds = append(cmds, "set-option -u -t "+target+" "+Prefix+n)
		} else {
			cmds = append(cmds, "set-option -t "+target+" "+Prefix+n+" "+tmuxQuote(opts[n]))
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	_, err := h.commandList(ctx, cmds...)
	return err
}

func IsNoSession(err error) bool {
	return err != nil && strings.Contains(err.Error(), "can't find session")
}

func (h *Host) KillSession(ctx context.Context, session string) error {
	_, err := h.command(ctx, "kill-session -t "+tmuxQuote("="+session+":"))
	return err
}

// ErrPaneDead is what EndHarness answers for a pane whose process had already ended.
var ErrPaneDead = errors.New("the pane's process had already ended")

// EndHarness notes why, then signals the pane's process group and every descendant it can see (TERM, then KILL after grace, or as soon
// as the leader is gone) and keeps the pane. remain-on-exit leaves the dead pane, so the ship reads anchored with the signal.
func (h *Host) EndHarness(ctx context.Context, session, reason string, grace time.Duration) error {
	pane := h.shipPane(session)
	return endHarness(ctx, grace, func() (int, bool, error) { return h.panePID(ctx, pane) },
		func() error { return h.SetOptions(ctx, session, map[string]string{OptStoppedBy: reason}) }, pane)
}

// endHarness is EndHarness over how to read the pane's process and how to note why; pane only names it in an error.
func endHarness(ctx context.Context, grace time.Duration, panePID func() (pid int, dead bool, err error), note func() error, pane string) error {
	pid, dead, err := panePID()
	if err != nil {
		return err
	}
	if dead {
		return ErrPaneDead
	}
	if pid <= 1 {
		return fmt.Errorf("pane %s has pid %d", pane, pid)
	}
	if err := note(); err != nil {
		return err
	}
	// a child in its own group still has the leader as an ancestor, so the tree is read before TERM
	tree := descendants(pid)
	signal := func(sig syscall.Signal) (first error) {
		for _, target := range append([]int{-pid}, tree...) {
			if err := syscall.Kill(target, sig); err != nil && err != syscall.ESRCH && first == nil {
				first = err
			}
		}
		return first
	}
	if err := signal(syscall.SIGTERM); err != nil {
		return err
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
		if _, dead, err := panePID(); err != nil || dead {
			if err != nil {
				return err
			}
			break
		}
	}
	return signal(syscall.SIGKILL)
}

// descendants is the pids below root, read from the process table.
func descendants(root int) []int {
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=").Output()
	if err != nil {
		return nil
	}
	children := map[int][]int{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		p, e1 := strconv.Atoi(f[0])
		pp, e2 := strconv.Atoi(f[1])
		if e1 == nil && e2 == nil {
			children[pp] = append(children[pp], p)
		}
	}
	var tree []int
	for queue := []int{root}; len(queue) > 0; queue = queue[1:] {
		for _, c := range children[queue[0]] {
			tree = append(tree, c)
			queue = append(queue, c)
		}
	}
	return tree
}

func (h *Host) panePID(ctx context.Context, pane string) (pid int, dead bool, err error) {
	// display-message prints nothing useful over the control connection, so read the list and pick the pane
	lines, err := h.command(ctx, "list-panes -a -F '#{pane_id}|#{pane_pid}|#{pane_dead}'")
	if err != nil {
		return 0, false, err
	}
	for _, line := range lines {
		f := strings.Split(line, "|")
		if len(f) != 3 || f[0] != pane {
			continue
		}
		if f[2] == "1" { // a dead pane has no pid
			return 0, true, nil
		}
		if pid, err = strconv.Atoi(f[1]); err != nil {
			return 0, false, err
		}
		return pid, false, nil
	}
	return 0, false, fmt.Errorf("no pane %s", pane)
}
