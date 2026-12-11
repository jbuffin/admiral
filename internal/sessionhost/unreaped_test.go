package sessionhost

import (
	"context"
	"slices"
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

func dead(status, signal string) func(paneRow) []string {
	return func(row paneRow) []string { return []string{ended(row("ship", "old"), "1", status, signal)} }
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

func TestAReadHasTmuxReapADeadPaneAndTakesItsStatus(t *testing.T) {
	t.Parallel()
	h, f, events := knownShip(t, dead("", ""), dead("3", ""))
	if err := h.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := h.Sessions()[0]
	if !s.PaneDead || s.ExitStatus != 3 || f.reaps != 1 {
		t.Errorf("dead %v status %d after %d reaps, want dead with 3 after 1", s.PaneDead, s.ExitStatus, f.reaps)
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
		if s := h.Sessions()[0]; !s.PaneDead || f.reaps != 0 {
			t.Errorf("%s: dead %v after %d reaps, want dead and none", what, s.PaneDead, f.reaps)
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

// The reap is sent in the middle of a read, so a second or missing reply would shift every later one.
func TestTheReapAnswersOnceOverTheControlConnection(t *testing.T) {
	t.Parallel()
	h, ctx := testHost(t)
	if got, err := h.command(ctx, strings.Join(reapArgs, " ")); err != nil || len(got) != 0 {
		t.Fatalf("reap = %q, %v; want an empty reply", got, err)
	}
	if got, err := h.command(ctx, "display-message -p after"); err != nil || !slices.Equal(got, []string{"after"}) {
		t.Errorf("the next command = %q, %v; want its own reply [after]", got, err)
	}
}

func TestAOneShotReadHasTmuxReapADeadPane(t *testing.T) {
	t.Parallel()
	status := ""
	var calls []string
	sessions, err := readSessions(func(args ...string) ([]string, error) {
		calls = append(calls, args[0])
		switch args[0] {
		case "list-sessions":
			return []string{"ship"}, nil
		case "run-shell":
			status = "3"
			return []string{""}, nil
		}
		nonce, _, _ := strings.Cut(args[len(args)-1], sep)
		f := make([]string, fixedFields+len(optionNames)+tailFields)
		f[0], f[1], f[2] = "ship", "1", status
		return []string{nonce + sep + strings.Join(f, sep) + sep + nonce}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || !sessions[0].PaneDead || sessions[0].ExitStatus != 3 || !slices.Contains(calls, "run-shell") {
		t.Errorf("sessions %+v after %v, want one dead ship with status 3", sessions, calls)
	}
}
