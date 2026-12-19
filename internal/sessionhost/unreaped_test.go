package sessionhost

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A pane whose process tmux has not reaped reads dead with neither a status nor a signal.
// tmux before 3.6 can stay that way: utempter drops the SIGCHLD while it removes the pane's record.

// ended sets a row's pane_dead, pane_dead_status and pane_dead_signal.
func ended(row, dead, status, signal string) string {
	f := strings.Split(row, sep)
	f[2], f[3], f[4] = dead, status, signal // f[0] is the nonce, f[1] the session name
	return strings.Join(f, sep)
}

// served sets the row's last field, the tmux server's pid, before its end marker.
func served(row, pid string) string {
	f := strings.Split(row, sep)
	f[fixedFields+len(optionNames)+tailFields] = pid // f[0] is the nonce
	return strings.Join(f, sep)
}

const serverPID = 4242

func dead(status, signal string) func(paneRow) []string {
	return func(row paneRow) []string {
		return []string{served(ended(row("ship", "old"), "1", status, signal), strconv.Itoa(serverPID))}
	}
}

func deaths(events <-chan Event) (got []Event) {
	for {
		select {
		case e := <-events:
			if e.Kind == PaneDied {
				got = append(got, e)
			}
		default:
			return got
		}
	}
}

func TestAReadSignalsTmuxToReapADeadPaneAndTakesItsStatus(t *testing.T) {
	t.Parallel()
	h, f, events := knownShip(t, dead("", ""), dead("3", ""))
	if err := h.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := h.Sessions()[0]
	if !s.PaneDead || s.ExitStatus != 3 || !slices.Equal(f.signaled, []int{serverPID}) {
		t.Errorf("dead %v status %d after signaling %v, want dead with 3 after %d", s.PaneDead, s.ExitStatus, f.signaled, serverPID)
	}
	if slices.ContainsFunc(f.sent, func(line string) bool {
		return !strings.HasPrefix(line, "list-sessions ") && !strings.HasPrefix(line, "list-panes ")
	}) {
		t.Errorf("sent %q, want only the reads: the reap is a signal", f.sent)
	}
	if got := deaths(events); len(got) != 1 || got[0].Status != 3 {
		t.Errorf("PaneDied events %+v, want one with status 3", got)
	}
}

func TestAPaneWithNoStatusAndNoSignalHasNotExitedYet(t *testing.T) {
	t.Parallel()
	h, _, events := knownShip(t, dead("", ""))
	if err := h.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := h.Sessions()[0]; s.PaneDead {
		t.Errorf("session %+v reads as ended with status %d, but tmux has not said how it ended", s.Name, s.ExitStatus)
	}
	if got := deaths(events); len(got) != 0 {
		t.Errorf("PaneDied events %+v, want none", got)
	}
}

func TestADeadPaneWithAStatusOrASignalNeedsNoReap(t *testing.T) {
	t.Parallel()
	for what, row := range map[string]func(paneRow) []string{"status": dead("0", ""), "signal": dead("", "KILL")} {
		h, f, _ := knownShip(t, row)
		if err := h.Sync(context.Background()); err != nil {
			t.Fatal(err)
		}
		if s := h.Sessions()[0]; !s.PaneDead || len(f.signaled) != 0 {
			t.Errorf("%s: dead %v after signaling %v, want dead and no signal", what, s.PaneDead, f.signaled)
		}
	}
}

func TestACrewPaneWithNoStatusAndNoSignalIsNotAnchored(t *testing.T) {
	t.Parallel()
	row := func(crew, status string) string {
		f := make([]string, fixedFields+len(optionNames)+tailFields)
		f[0] = "ship"
		tail := f[fixedFields+len(optionNames):]
		tail[0], tail[1], tail[2] = crew, "%2", "@2"
		if status != "-" {
			f[1], f[2] = "1", status
		}
		return strings.Join(f, sep)
	}
	for status, anchored := range map[string]bool{"": false, "3": true} {
		sessions, _ := parseRows([]string{row("", "-"), row("mate", status)}, map[string]bool{"ship": true})
		crew := sessions["ship"].Crew
		if len(crew) != 1 || (crew[0].State == CrewAnchored) != anchored {
			t.Errorf("status %q: crew %+v, want anchored %v", status, crew, anchored)
		}
	}
}

// kill reads 0 and negative pids as whole process groups, and pid 1 is never tmux.
func TestAReadSignalsNothingWithoutAServerPid(t *testing.T) {
	t.Parallel()
	for _, pid := range []string{"", "0", "-1", "1", "12x"} {
		h, f, _ := knownShip(t, func(row paneRow) []string {
			return []string{served(ended(row("ship", "old"), "1", "", ""), pid)}
		})
		if err := h.Sync(context.Background()); err != nil {
			t.Fatal(err)
		}
		if s := h.Sessions()[0]; s.PaneDead || len(f.signaled) != 0 || f.reads != 1 {
			t.Errorf("pid %q: dead %v, signaled %v, %d reads; want running, none, 1", pid, s.PaneDead, f.signaled, f.reads)
		}
	}
}

func TestAFailedSignalLeavesThePaneRunningWithoutAnError(t *testing.T) {
	t.Parallel()
	h, f, _ := knownShip(t, dead("", ""))
	h.reap = func(int) error { return errors.New("no such process") }
	if err := h.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := h.Sessions()[0]; s.PaneDead || f.reads != 1 {
		t.Errorf("dead %v after %d reads, want running after 1", s.PaneDead, f.reads)
	}
}

// The reap signals the row's last field: it must be the server's own pid, and the server must take the signal.
func TestEveryPaneRowEndsWithTheServersPid(t *testing.T) {
	t.Parallel()
	h, ctx := testHost(t)
	want, err := h.command(ctx, "display-message -p '#{pid}'")
	if err != nil || len(want) != 1 {
		t.Fatalf("pid = %q, %v", want, err)
	}
	nonce := newNonce()
	rows, err := h.command(ctx, "list-panes -a -F '"+rowFormat(nonce)+"'")
	if err != nil {
		t.Fatal(err)
	}
	whole, cut := ownRows(rows, nonce)
	if len(whole) == 0 || len(cut) != 0 {
		t.Fatalf("rows = %q", rows)
	}
	for _, row := range whole {
		if f := strings.Split(row, sep); f[len(f)-1] != want[0] {
			t.Errorf("last field %q, want the server's pid %q", f[len(f)-1], want[0])
		}
	}
	pid, err := strconv.Atoi(want[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := reapServer(pid); err != nil {
		t.Fatal(err)
	}
	if got, err := h.command(ctx, "display-message -p after"); err != nil || !slices.Equal(got, []string{"after"}) {
		t.Errorf("after the signal the server answered %q, %v; want [after]", got, err)
	}
}

func TestAOneShotReadSignalsTmuxToReapADeadPane(t *testing.T) {
	t.Parallel()
	status := ""
	sessions, err := readSessions(func(args ...string) ([]string, error) {
		if args[0] == "list-sessions" {
			return []string{"ship"}, nil
		}
		nonce, _, _ := strings.Cut(args[len(args)-1], sep)
		f := make([]string, fixedFields+len(optionNames)+tailFields)
		f[0], f[1], f[2] = "ship", "1", status
		f[len(f)-1] = strconv.Itoa(serverPID)
		return []string{nonce + sep + strings.Join(f, sep) + sep + nonce}, nil
	}, func(pid int) error {
		if pid == serverPID {
			status = "3"
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || !sessions[0].PaneDead || sessions[0].ExitStatus != 3 {
		t.Errorf("sessions %+v, want one dead ship with status 3", sessions)
	}
}

func TestAPaneTmuxCollectedOnlyWhenSignaledIsMarkedSoItsDeadTimeIsNotTakenForTheDeath(t *testing.T) {
	t.Parallel()
	h, _, _ := knownShip(t, dead("", ""), dead("3", ""))
	if err := h.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := h.Sessions()[0]; !s.ReapedLate {
		t.Errorf("session %+v after a reap, want ReapedLate: tmux dated the death at the signal", s.Name)
	}
}

func TestAPaneTmuxCollectedOnItsOwnIsNotMarked(t *testing.T) {
	t.Parallel()
	h, _, _ := knownShip(t, dead("3", ""))
	if err := h.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := h.Sessions()[0]; !s.PaneDead || s.ReapedLate {
		t.Errorf("session dead %v ReapedLate %v, want dead and not late", s.PaneDead, s.ReapedLate)
	}
}

func TestAPaneMarkedLateStaysMarkedOnTheNextRead(t *testing.T) {
	t.Parallel()
	h, _, _ := knownShip(t, dead("", ""), dead("3", ""), dead("3", ""))
	for range 2 {
		if err := h.Sync(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if s := h.Sessions()[0]; !s.ReapedLate {
		t.Errorf("session %+v on the read after the reap, want ReapedLate still set", s.Name)
	}
}
