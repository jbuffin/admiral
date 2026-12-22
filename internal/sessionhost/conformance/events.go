package conformance

import (
	"runtime"
	"strconv"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func events(t *testing.T, factory Factory, bot string) {
	sub(t, "a session is added, changes an option and is removed", factory, bot, func(t *testing.T, r *rig) {
		ev := r.subscribe()
		s := r.startShip("life", false)
		r.sync()
		r.expect(ev, "SessionAdded for life", func(e sessionhost.Event) bool { return e.Kind == sessionhost.SessionAdded && e.Session == s.name })
		r.set(sessionhost.SessionTarget(s.name), set("title", "hello"))
		r.sync()
		r.expect(ev, "OptionChanged title=hello", changed(s.name, "title", "hello"))
		if err := r.h.KillSession(r.ctx, s.name); err != nil {
			t.Fatalf("KillSession: %v", err)
		}
		r.sync()
		r.expect(ev, "SessionRemoved for life", func(e sessionhost.Event) bool { return e.Kind == sessionhost.SessionRemoved && e.Session == s.name })
	})

	sub(t, "a session's pane dies with its exit status", factory, bot, func(t *testing.T, r *rig) {
		ev := r.subscribe()
		s := r.startShip("exit", true)
		r.mustSession(s.name) // the host has seen the pane alive
		r.finish(s.pane, s.gate, "3")
		r.expect(ev, "PaneDied with status 3", func(e sessionhost.Event) bool {
			return e.Kind == sessionhost.PaneDied && e.Session == s.name && e.Status == 3 && e.Signal == ""
		})
		r.until("the snapshot shows the dead pane with status 3", func() bool {
			got, ok := r.cached(s.name)
			return ok && got.PaneDead && got.ExitStatus == 3 && got.Signal == ""
		})
	})

	sub(t, "a session's pane dies by a signal", factory, bot, func(t *testing.T, r *rig) {
		if r.end == nil && runtime.GOOS == "windows" {
			t.Skip("Windows ends a killed program with an exit status, never a signal")
		}
		ev := r.subscribe()
		s := r.startShip("sig", true)
		r.mustSession(s.name)
		r.finish(s.pane, s.gate, "kill")
		r.expect(ev, "PaneDied by a signal", func(e sessionhost.Event) bool {
			return e.Kind == sessionhost.PaneDied && e.Session == s.name && e.Signal != "" && e.Status == 0
		})
		r.until("the snapshot shows the signal", func() bool {
			got, ok := r.cached(s.name)
			return ok && got.PaneDead && got.Signal != ""
		})
	})

	sub(t, "a subscriber that overflowed gets Lagged before any later event", factory, bot, func(t *testing.T, r *rig) {
		overflow(t, r, r.startShip("lag", false).name)
	})

	sub(t, "losing the host sends Reset, and the connection back sends Resumed", factory, bot, func(t *testing.T, r *rig) {
		ev := r.subscribe()
		s := r.startShip("lost", false)
		r.mustSession(s.name)
		r.crash()
		r.expect(ev, "Reset", func(e sessionhost.Event) bool { return e.Kind == sessionhost.Reset })
		r.expect(ev, "Resumed", func(e sessionhost.Event) bool { return e.Kind == sessionhost.Resumed })
		if !r.h.Known() {
			t.Error("Known() = false after Resumed")
		}
		if _, ok := r.session(s.name); ok {
			t.Error("the session is still in the snapshot after its host was lost")
		}
		if _, err := r.h.StartSession(r.ctx, sessionhost.SessionSpec{Name: "after", Dir: r.t.TempDir(), Argv: []string{r.bot, s.gate}}); err != nil {
			t.Errorf("StartSession after the host came back: %v", err)
		}
	})
}

// overflow writes to the named sessions in turn until a subscriber that reads nothing must have dropped events.
func overflow(t *testing.T, r *rig, names ...string) {
	t.Helper()
	marked := names[0]
	slow := r.subscribe() // not read until the burst is over
	fast := r.subscribe()
	var fastLagged bool
	// keptUp is true once match does, noting any Lagged the subscriber that keeps up reads on the way.
	keptUp := func(match func(sessionhost.Event) bool) func(sessionhost.Event) bool {
		return func(e sessionhost.Event) bool {
			fastLagged = fastLagged || e.Kind == sessionhost.Lagged
			return match(e)
		}
	}
	// Each read changes 20 options, so 25 reads are 500 events, past any buffer a subscriber can reasonably have.
	options := []string{"title", "url", "link", "issues", "panel", "resources", "prs", "reviewing", "skill", "source",
		"order", "branch", "model", "round", "via", "scout", "commitment", "routine", "drafting", "dir"}
	for round := range 25 * len(names) {
		opts := make([]sessionhost.Option, len(options))
		for i, n := range options {
			opts[i] = set(n, strconv.Itoa(round))
		}
		r.set(sessionhost.SessionTarget(names[round%len(names)]), opts...)
		r.sync()
		// The writer waits here, so this subscriber has kept up however fast the host publishes.
		r.expect(fast, "this round's last write", keptUp(changed(names[round%len(names)], options[len(options)-1], strconv.Itoa(round))))
	}
	sawLagged := false
	for len(slow) > 0 {
		e := <-slow
		if changed(marked, "title", "marker")(e) {
			t.Fatal("the marker arrived before the burst was read")
		}
		sawLagged = sawLagged || e.Kind == sessionhost.Lagged
	}
	r.set(sessionhost.SessionTarget(marked), set("title", "marker"))
	r.sync()
	// Everything the subscriber still held is read, so the first event it gets now follows the drop.
	first := true
	r.expect(slow, "the marker, after the subscriber read again", func(e sessionhost.Event) bool {
		if first && !sawLagged && e.Kind != sessionhost.Lagged {
			t.Errorf("the first event after the drop is %v, want Lagged before any event published since", e.Kind)
		}
		first = false
		sawLagged = sawLagged || e.Kind == sessionhost.Lagged
		return changed(marked, "title", "marker")(e)
	})
	if !sawLagged {
		t.Error("the subscriber lost events, then read an event after them, and never saw Lagged first")
	}
	r.expect(fast, "the subscriber that kept up never saw the marker", keptUp(changed(marked, "title", "marker")))
	if fastLagged {
		t.Error("a subscriber that kept up got Lagged")
	}
}
