package conformance

import (
	"errors"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func options(t *testing.T, factory Factory, bot string) {
	sub(t, "a batch applies in the caller's order, all at once", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("ord", false)
		events := r.subscribe()
		r.set(sessionhost.SessionTarget(s.name), set("title", "a"), set("url", "u"), set("title", "b"))
		got := r.mustSession(s.name).Options
		if got["title"] != "b" || got["url"] != "u" {
			t.Errorf("after [title=a url=u title=b]: title = %q, url = %q; want %q and %q", got["title"], got["url"], "b", "u")
		}
		// One batch is one unit, so a read never sees its first write alone.
		sawA := false
		r.expect(events, "title changed to b", func(ev sessionhost.Event) bool {
			sawA = sawA || changed(s.name, "title", "a")(ev)
			return changed(s.name, "title", "b")(ev)
		})
		if sawA {
			t.Error("an OptionChanged for title=a came before title=b: the batch was visible half-applied")
		}
	})

	sub(t, "IfUnset keeps a value that is set and sets one that is not", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("ifu", false)
		to := sessionhost.SessionTarget(s.name)
		r.set(to, set("title", "kept"))
		r.set(to, sessionhost.Option{Name: "title", Value: "lost", IfUnset: true}, sessionhost.Option{Name: "url", Value: "fresh", IfUnset: true})
		got := r.mustSession(s.name).Options
		if got["title"] != "kept" {
			t.Errorf("IfUnset over a set title left %q, want %q", got["title"], "kept")
		}
		if got["url"] != "fresh" {
			t.Errorf("IfUnset on an unset url left %q, want %q", got["url"], "fresh")
		}
	})

	sub(t, "Unset removes an option, and a later write in the batch sets it again", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("uns", false)
		to := sessionhost.SessionTarget(s.name)
		r.set(to, set("title", "t"), set("url", "u"))
		r.set(to, sessionhost.Option{Name: "title", Unset: true}, sessionhost.Option{Name: "url", Unset: true}, set("url", "again"))
		got := r.mustSession(s.name).Options
		if got["title"] != "" {
			t.Errorf("title after Unset = %q, want empty", got["title"])
		}
		if got["url"] != "again" {
			t.Errorf("url after Unset then set = %q, want %q", got["url"], "again")
		}
	})

	sub(t, "a pane's option wins over its session's, and a crew pane's write stays off the session", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("scope", false)
		r.set(sessionhost.SessionTarget(s.name), set("title", "session"), set("url", "session"))
		r.set(sessionhost.PaneTarget(s.pane), set("title", "pane"))
		got := r.mustSession(s.name).Options
		if got["title"] != "pane" || got["url"] != "session" {
			t.Errorf("title = %q, url = %q; want the pane's %q and the session's %q", got["title"], got["url"], "pane", "session")
		}
		r.set(sessionhost.PaneTarget(s.pane), sessionhost.Option{Name: "title", Unset: true})
		if got := r.mustSession(s.name).Options["title"]; got != "session" {
			t.Errorf("title after the pane's was unset = %q, want the session's %q", got, "session")
		}

		boat, err := r.h.StartPane(r.ctx, s.name, sessionhost.PaneSpec{Name: "boat", Harness: "claude", Dir: r.t.TempDir(), Command: []string{r.bot, s.gate}})
		if err != nil {
			t.Fatalf("StartPane: %v", err)
		}
		r.set(sessionhost.PaneTarget(boat), set("title", "boat"))
		if got := r.mustSession(s.name).Options["title"]; got != "session" {
			t.Errorf("title after a write on the crew pane = %q, want the session's %q", got, "session")
		}
	})

	sub(t, "the state option on a pane reaches the snapshot and an event", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("st", false)
		events := r.subscribe()
		r.set(sessionhost.PaneTarget(s.pane), set("reason", "stop"), set("state", "needs_you"))
		sess := r.mustSession(s.name)
		if sess.State != "needs_you" || sess.Reason != "stop" {
			t.Errorf("State = %q, Reason = %q; want needs_you and stop", sess.State, sess.Reason)
		}
		r.expect(events, "state changed to needs_you", changed(s.name, "state", "needs_you"))
	})

	sub(t, "a batch too big for one invocation is a LimitError and applies nothing", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("big", false)
		r.set(sessionhost.SessionTarget(s.name), set("title", "before"))
		huge := strings.Repeat("x", 40000)
		err := r.h.SetOptions(r.ctx, sessionhost.SessionTarget(s.name), []sessionhost.Option{set("title", "after"), set("url", huge), set("link", huge)})
		var limit *sessionhost.LimitError
		if !errors.As(err, &limit) {
			t.Fatalf("SetOptions of 80 KB = %v, want a *LimitError", err)
		}
		got := r.mustSession(s.name).Options
		if got["title"] != "before" || got["url"] != "" {
			t.Errorf("after the refused batch: title = %q, url has %d bytes; want %q and none (a batch is never split)", got["title"], len(got["url"]), "before")
		}
	})

	sub(t, "a missing session is ErrNoSession and a missing pane is ErrPaneGone", factory, bot, func(t *testing.T, r *rig) {
		err := r.h.SetOptions(r.ctx, sessionhost.SessionTarget("nobody"), []sessionhost.Option{set("title", "x")})
		if !errors.Is(err, sessionhost.ErrNoSession) {
			t.Errorf("SetOptions on a missing session = %v, want ErrNoSession", err)
		}
		s := r.startShip("gone", false)
		boat, err := r.h.StartPane(r.ctx, s.name, sessionhost.PaneSpec{Name: "boat", Harness: "claude", Dir: r.t.TempDir(), Command: []string{r.bot, s.gate}})
		if err != nil {
			t.Fatalf("StartPane: %v", err)
		}
		if err := r.h.KillPane(r.ctx, boat); err != nil {
			t.Fatalf("KillPane: %v", err)
		}
		err = r.h.SetOptions(r.ctx, sessionhost.PaneTarget(boat), []sessionhost.Option{set("title", "x")})
		if !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("SetOptions on a killed pane = %v, want ErrPaneGone", err)
		}
	})
}
