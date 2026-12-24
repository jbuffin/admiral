package fakehost_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/conformance"
	"github.com/jbuffin/admiral/internal/sessionhost/fakehost"
)

func TestConformanceModel(t *testing.T) {
	conformance.RunModel(t, subject)
}

// The suite's pane deaths and crash go through the exported helpers, so it proves them too.
func subject(t *testing.T) conformance.Subject {
	h := fakehost.New()
	return conformance.Subject{Host: h,
		Crash: func() { h.Lose(); h.Restore() },
		End: func(pane sessionhost.PaneID, how string) {
			t.Helper()
			var err error
			if how == "kill" {
				err = h.Signal(pane, how)
			} else {
				status, convErr := strconv.Atoi(how)
				if convErr != nil {
					t.Fatalf("End(%q): %v", how, convErr)
				}
				err = h.Exit(pane, status)
			}
			if err != nil {
				t.Fatalf("ending pane %q with %q: %v", pane, how, err)
			}
		},
		Missing:   func(sessionhost.PaneID) sessionhost.PaneID { return h.MissingPane() },
		NoProgram: "the fake runs no program to read and print what is typed",
		Typed:     h.Typed,
		OwnWindowSize: func(t *testing.T, pane sessionhost.PaneID) string {
			t.Helper()
			value, err := h.OwnWindowSize(pane)
			if err != nil {
				t.Fatalf("OwnWindowSize: %v", err)
			}
			return value
		},
		SetOwnWindowSize: func(t *testing.T, pane sessionhost.PaneID, value string) {
			t.Helper()
			if err := h.SetOwnWindowSize(pane, value); err != nil {
				t.Fatalf("SetOwnWindowSize(%q): %v", value, err)
			}
		},
	}
}

// running is a connected fake whose context bounds every wait of the test.
func running(t *testing.T) (*fakehost.Host, context.Context) {
	t.Helper()
	h := fakehost.New()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-h.Ready():
	case <-ctx.Done():
		t.Fatal("the host was not ready by the deadline")
	}
	return h, ctx
}

func start(t *testing.T, ctx context.Context, h *fakehost.Host, name string) sessionhost.PaneID {
	t.Helper()
	pane, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: name, Dir: t.TempDir(), Options: [][2]string{{"name", name}}, Argv: []string{"claude"}, Anchor: true})
	if err != nil {
		t.Fatalf("StartSession(%q): %v", name, err)
	}
	return pane
}

func row(t *testing.T, ctx context.Context, h *fakehost.Host, name string) sessionhost.Session {
	t.Helper()
	if err := h.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	all, _ := h.Snapshot()
	i := slices.IndexFunc(all, func(s sessionhost.Session) bool { return s.Name == name })
	if i < 0 {
		t.Fatalf("Snapshot has no session %q", name)
	}
	return all[i]
}

func expect(t *testing.T, ctx context.Context, events <-chan sessionhost.Event, what string, match func(sessionhost.Event) bool) {
	t.Helper()
	for {
		select {
		case ev := <-events:
			if match(ev) {
				return
			}
		case <-ctx.Done():
			t.Fatalf("no event by the deadline: %s", what)
		}
	}
}

func TestBellIsAnEventAndANewStamp(t *testing.T) {
	h, ctx := running(t)
	events, cancel := h.Subscribe()
	defer cancel()
	pane := start(t, ctx, h, "ringer")
	stamp := row(t, ctx, h, "ringer").BellStamp
	for range 2 {
		if err := h.Bell(pane); err != nil {
			t.Fatalf("Bell: %v", err)
		}
		expect(t, ctx, events, "Bell for ringer", func(e sessionhost.Event) bool { return e.Kind == sessionhost.Bell && e.Session == "ringer" })
		next := row(t, ctx, h, "ringer").BellStamp
		if next == stamp {
			t.Fatalf("BellStamp stayed %q after a bell", stamp)
		}
		stamp = next
	}
	if err := h.Bell(h.MissingPane()); !errors.Is(err, sessionhost.ErrPaneGone) {
		t.Errorf("Bell on a missing pane = %v, want ErrPaneGone", err)
	}
}

func TestHookWritesReachTheSnapshotAndTheEvents(t *testing.T) {
	h, ctx := running(t)
	events, cancel := h.Subscribe()
	defer cancel()
	pane := start(t, ctx, h, "hooked")
	if err := h.Hook(pane, sessionhost.StateOptions("stop", false, "needs_you")...); err != nil {
		t.Fatalf("Hook: %v", err)
	}
	expect(t, ctx, events, "state changed to needs_you", func(e sessionhost.Event) bool {
		return e.Kind == sessionhost.OptionChanged && e.Session == "hooked" && e.Option == "state" && e.Value == "needs_you"
	})
	if got := row(t, ctx, h, "hooked"); got.State != "needs_you" || got.Reason != "stop" {
		t.Errorf("State = %q, Reason = %q; want needs_you and stop", got.State, got.Reason)
	}
	if err := h.Hook(h.MissingPane(), sessionhost.Option{Name: "state", Value: "working"}); !errors.Is(err, sessionhost.ErrPaneGone) {
		t.Errorf("Hook on a missing pane = %v, want ErrPaneGone", err)
	}
}

// The suite's crash restores at once, so only this sees the host while it is lost.
func TestALostHostIsUnavailableUntilRestored(t *testing.T) {
	h, ctx := running(t)
	start(t, ctx, h, "before")
	h.Lose()
	if err := h.Sync(ctx); !errors.Is(err, sessionhost.ErrHostUnavailable) {
		t.Errorf("Sync of a lost host = %v, want ErrHostUnavailable", err)
	}
	if sessions, lost := h.Snapshot(); len(sessions) != 0 || len(lost) == 0 || h.Known() {
		t.Errorf("a lost host has sessions %v, lost %v, Known %v; want none, something lost and false", sessions, lost, h.Known())
	}
	h.Restore()
	start(t, ctx, h, "after")
	row(t, ctx, h, "after")
	if sessions, lost := h.Snapshot(); len(sessions) != 1 || len(lost) != 0 || !h.Known() {
		t.Errorf("a restored host has sessions %v, lost %v, Known %v; want the new one alone, nothing lost and true", sessions, lost, h.Known())
	}
}

func TestPaneHelpersOnAMissingPaneAreErrPaneGone(t *testing.T) {
	h, ctx := running(t)
	start(t, ctx, h, "alive")
	gone := h.MissingPane()
	if gone == "" {
		t.Error("MissingPane is empty, want an id that names no pane")
	}
	for call, err := range map[string]error{"Exit": h.Exit(gone, 1), "Signal": h.Signal(gone, "kill")} {
		if !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("%s on a missing pane = %v, want ErrPaneGone", call, err)
		}
	}
}

func TestJoinSaysThereIsNoTerminal(t *testing.T) {
	h, ctx := running(t)
	pane := start(t, ctx, h, "joined")
	if _, err := h.Join(ctx, pane); err == nil || !strings.Contains(err.Error(), "no terminal") {
		t.Errorf("Join = %v, want an error that says the fake has no terminal", err)
	}
}

// The fake refuses a fleet as tmux opened without fleets does.
func TestStartSessionOnAFleetIsRefused(t *testing.T) {
	h, ctx := running(t)
	_, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "adrift", Fleet: "north", Dir: t.TempDir(), Argv: []string{"claude"}})
	if err == nil || !strings.Contains(err.Error(), "opened without fleets") {
		t.Errorf("StartSession on a fleet = %v, want it refused as opened without fleets", err)
	}
	if has, err := h.HasSession(ctx, "adrift"); has || err != nil {
		t.Errorf("HasSession = %v, %v; want no session", has, err)
	}
}

func TestReadsOfAnotherServersTargetAreUnavailable(t *testing.T) {
	h, ctx := running(t)
	start(t, ctx, h, "here")
	elsewhere := sessionhost.Target{Session: "here", Socket: "/elsewhere"}
	_, one := h.ReadOption(ctx, elsewhere, "name")
	_, many := h.ReadOptions(ctx, elsewhere, []string{"name"})
	for call, err := range map[string]error{"ReadOption": one, "ReadOptions": many} {
		if !errors.Is(err, sessionhost.ErrHostUnavailable) {
			t.Errorf("%s on another server = %v, want ErrHostUnavailable", call, err)
		}
	}
}

// tmux sends a crew boat's writes quoted inside one gated command, which is what its limit measures.
func TestACrewOnlyBatchIsMeasuredAsTmuxSendsIt(t *testing.T) {
	h, ctx := running(t)
	pane := start(t, ctx, h, "crewed")
	write := func(size int, crewOnly bool) error {
		return h.SetPaneBatches(ctx, []sessionhost.PaneBatch{{Pane: pane, CrewOnly: crewOnly,
			Options: []sessionhost.Option{{Name: "title", Value: strings.Repeat("v", size)}}}})
	}
	// Under the message limit bare, over it once quoted and gated.
	const nearly = sessionhost.MaxMessage - 60
	if err := write(nearly, false); err != nil {
		t.Errorf("a bare batch of %d bytes = %v, want it written", nearly, err)
	}
	var limit *sessionhost.LimitError
	if err := write(nearly, true); !errors.As(err, &limit) {
		t.Errorf("a crew-only batch of %d bytes = %v, want a LimitError", nearly, err)
	}
	if err := write(100, true); err != nil {
		t.Errorf("a small crew-only batch = %v, want it taken", err)
	}
}

func TestATargetWithAPaneAndASocketIsAUsageError(t *testing.T) {
	h, ctx := running(t)
	pane := start(t, ctx, h, "both")
	both := sessionhost.Target{Pane: pane, Socket: "/elsewhere"}
	_, read := h.ReadOption(ctx, both, "name")
	for call, err := range map[string]error{"ReadOption": read,
		"SetOptions": h.SetOptions(ctx, both, []sessionhost.Option{{Name: "title", Value: "x"}}),
		"KillTarget": h.KillTarget(ctx, both)} {
		if err == nil || errors.Is(err, sessionhost.ErrHostUnavailable) || !strings.Contains(err.Error(), "takes no Socket") {
			t.Errorf("%s of a pane and a socket = %v, want a usage error", call, err)
		}
	}
}

func TestRefusalsComeInTmuxsOrder(t *testing.T) {
	h, ctx := running(t)
	big := []sessionhost.Option{{Name: "title", Value: strings.Repeat("v", sessionhost.MaxMessage)}}
	nobody := sessionhost.SessionTarget("nobody")
	if _, err := h.StartPane(ctx, "nobody", sessionhost.PaneSpec{Name: "boat"}); !errors.Is(err, sessionhost.ErrNoSession) {
		t.Errorf("StartPane with neither session nor PATH = %v, want ErrNoSession", err)
	}
	if err := h.SetOptions(ctx, nobody, big); !errors.Is(err, sessionhost.ErrNoSession) {
		t.Errorf("an oversized write to a missing session = %v, want ErrNoSession", err)
	}
	var limit *sessionhost.LimitError
	if err := h.SetOptions(ctx, sessionhost.PaneTarget(h.MissingPane()), big); !errors.As(err, &limit) {
		t.Errorf("an oversized write to a missing pane = %v, want a LimitError", err)
	}
	for what, target := range map[string]sessionhost.Target{"a missing session": nobody, "another server": {Session: "nobody", Socket: "/elsewhere"}} {
		if err := h.SetOptions(ctx, target, nil); err != nil {
			t.Errorf("no options for %s = %v, want nil", what, err)
		}
	}
}
