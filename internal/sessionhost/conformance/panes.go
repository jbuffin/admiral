package conformance

import (
	"errors"
	"maps"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// crewBoat starts a crew boat beside s, running the pane program until its gate opens.
func (r *rig) crewBoat(s ship, name, harness string) ship {
	r.t.Helper()
	gate := r.t.TempDir() + "/gate"
	pane, err := r.h.StartPane(r.ctx, s.name, sessionhost.PaneSpec{Name: name, Harness: harness, Dir: r.t.TempDir(),
		Env: clientEnv(), Command: []string{r.bot, gate}})
	if err != nil {
		r.t.Fatalf("StartPane(%q): %v", name, err)
	}
	return ship{name, pane, gate}
}

func (r *rig) own(pane sessionhost.PaneID, name string) string {
	r.t.Helper()
	v, err := r.h.ReadOwnOption(r.ctx, pane, name)
	if err != nil {
		r.t.Fatalf("ReadOwnOption(%s, %q): %v", pane, name, err)
	}
	return v
}

func panes(t *testing.T, factory Factory, bot string) {
	sub(t, "SetPaneBatches writes several panes in the order given", factory, bot, func(t *testing.T, r *rig) {
		a, b := r.startShip("one", false), r.startShip("two", false)
		r.set(sessionhost.PaneTarget(b.pane), set("reason", "kept"), set("url", "gone soon"))
		err := r.h.SetPaneBatches(r.ctx, []sessionhost.PaneBatch{
			{Pane: a.pane, Options: []sessionhost.Option{set("title", "first"), set("link", "a's")}},
			{Pane: b.pane, Options: append(sessionhost.StateOptions("stop", true, "needs_you"), sessionhost.UnsetOptions("url")...)},
			{Pane: a.pane, Options: []sessionhost.Option{set("title", "last")}},
		})
		if err != nil {
			t.Fatalf("SetPaneBatches: %v", err)
		}
		if r.own(b.pane, sessionhost.OptStopID) == "" {
			t.Error("a needs_you state write minted no stop id")
		}
		for _, w := range []struct {
			pane       sessionhost.PaneID
			name, want string
		}{{a.pane, "title", "last"}, {a.pane, "link", "a's"}, {b.pane, "reason", "kept"}, {b.pane, "state", "needs_you"}, {b.pane, "url", ""}, {b.pane, "title", ""}} {
			if got := r.own(w.pane, w.name); got != w.want {
				t.Errorf("%s on %s = %q, want %q", w.name, w.pane, got, w.want)
			}
		}
	})

	sub(t, "a CrewOnly batch lands on a crew boat and is skipped on a ship", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("lead", false)
		// "0" is a valid crew name that tmux would read as false.
		boat := r.crewBoat(s, "0", "codex")
		err := r.h.SetPaneBatches(r.ctx, []sessionhost.PaneBatch{
			{Pane: s.pane, CrewOnly: true, Options: []sessionhost.Option{set("crew-transcript", "/t/ship.jsonl")}},
			{Pane: boat.pane, CrewOnly: true, Options: []sessionhost.Option{set("crew-transcript", "/t/boat.jsonl")}},
			{Pane: s.pane, Options: []sessionhost.Option{set("state", "working")}},
		})
		if err != nil {
			t.Fatalf("SetPaneBatches: %v", err)
		}
		if got := r.own(boat.pane, "crew-transcript"); got != "/t/boat.jsonl" {
			t.Errorf("the crew boat's crew-transcript = %q, want the guarded write", got)
		}
		if got := r.own(s.pane, "crew-transcript"); got != "" {
			t.Errorf("the ship's crew-transcript = %q, want the guarded batch skipped", got)
		}
		if got := r.own(s.pane, "state"); got != "working" {
			t.Errorf("state after a skipped batch = %q, want the next batch applied", got)
		}
	})

	sub(t, "transcript paths with spaces or a Windows form are kept", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("paths", false)
		boat := r.crewBoat(s, "scout", "codex")
		const windows = `C:\Users\First Last\.codex\sessions\rollout-x.jsonl`
		err := r.h.SetPaneBatches(r.ctx, []sessionhost.PaneBatch{
			{Pane: boat.pane, CrewOnly: true, Options: []sessionhost.Option{set("crew-transcript", windows)}},
		})
		if err != nil {
			t.Fatalf("SetPaneBatches: %v", err)
		}
		if got := r.own(boat.pane, "crew-transcript"); got != windows {
			t.Errorf("the crew boat's crew-transcript = %q, want %q", got, windows)
		}

		// Only a path with a drive is absolute on Windows.
		root := "/h/"
		if runtime.GOOS == "windows" {
			root = `C:\h\`
		}
		paths := []string{root + "First Last/a.jsonl", root + "First Last/b.jsonl"}
		r.set(sessionhost.PaneTarget(s.pane), set("rollouts", sessionhost.AppendRollout(sessionhost.AppendRollout("", paths[0]), paths[1])))
		raw, err := r.h.ReadOption(r.ctx, sessionhost.PaneTarget(s.pane), "rollouts")
		if got := sessionhost.ParseRollouts(raw); err != nil || !slices.Equal(got, paths) {
			t.Errorf("rollouts read back = %q, %v; want %q", got, err, paths)
		}

		boats := []sessionhost.ClosedBoat{{Name: "scout", Harness: "codex", Path: paths[0]}, {Name: "codey", Harness: "codex", Path: root + "100% %20/c.jsonl"}}
		r.set(sessionhost.SessionTarget(s.name), set(sessionhost.OptClosedCrew, sessionhost.AppendClosed("", boats)))
		sessions, err := r.h.ReadSessions(r.ctx)
		i := slices.IndexFunc(sessions, func(ss sessionhost.Session) bool { return ss.Name == s.name })
		if err != nil || i < 0 {
			t.Fatalf("ReadSessions = %v, want the ship %q", err, s.name)
		}
		if got := sessionhost.ParseClosed(sessions[i].Options[sessionhost.OptClosedCrew]); !slices.Equal(got, boats) {
			t.Errorf("closed crew read back = %+v, want %+v", got, boats)
		}
	})

	sub(t, "ReadOwnOption never inherits the window's or the session's value", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("own", false)
		r.set(sessionhost.SessionTarget(s.name), set("title", "the session's"))
		if got := r.own(s.pane, "title"); got != "" {
			t.Errorf("a pane with no title of its own reads %q, want empty", got)
		}
		r.set(sessionhost.PaneTarget(s.pane), set("title", "the pane's"))
		if got := r.own(s.pane, "title"); got != "the pane's" {
			t.Errorf("the pane's own title = %q", got)
		}
		for _, pane := range []sessionhost.PaneID{r.missing(s.pane), ""} {
			if _, err := r.h.ReadOwnOption(r.ctx, pane, "title"); !errors.Is(err, sessionhost.ErrPaneGone) {
				t.Errorf("ReadOwnOption of pane %q = %v, want ErrPaneGone", pane, err)
			}
		}
		if _, err := r.h.ReadOwnOption(r.ctx, s.pane, "No Good"); err == nil {
			t.Error("ReadOwnOption of a bad option name succeeded")
		}
	})

	sub(t, "ReadOptions reads several names at once, the missing ones empty", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("many", false)
		r.set(sessionhost.SessionTarget(s.name), set("model", "opus"), set("title", "café 日本"), set("effort", "session"))
		r.set(sessionhost.PaneTarget(s.pane), set("effort", "pane"), set("url", "a|b %c"))
		want := map[string]string{"model": "opus", "title": "café 日本", "effort": "pane", "url": "a|b %c", "link": ""}
		names := []string{"model", "title", "effort", "url", "link"}
		for _, target := range []sessionhost.Target{sessionhost.PaneTarget(s.pane), sessionhost.SessionTarget(s.name)} {
			got, err := r.h.ReadOptions(r.ctx, target, names)
			if err != nil || !maps.Equal(got, want) {
				t.Errorf("ReadOptions(%+v) = %q, %v; want %q", target, got, err, want)
			}
		}
		if _, err := r.h.ReadOptions(r.ctx, sessionhost.PaneTarget(r.missing(s.pane)), names); !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("ReadOptions of a missing pane = %v, want ErrPaneGone", err)
		}
		if _, err := r.h.ReadOptions(r.ctx, sessionhost.SessionTarget("nobody"), names); !errors.Is(err, sessionhost.ErrNoSession) {
			t.Errorf("ReadOptions of a missing session = %v, want ErrNoSession", err)
		}
		if _, err := r.h.ReadOptions(r.ctx, sessionhost.PaneTarget(s.pane), []string{"model", "No Good"}); err == nil {
			t.Error("ReadOptions with a bad option name succeeded")
		}
	})

	sub(t, "ReadSessions is every session as the snapshot holds it", factory, bot, func(t *testing.T, r *rig) {
		lead := r.startShip("b-ship", false, [2]string{"fleet", "work"})
		r.startShip("a-ship", false)
		r.crewBoat(lead, "scout", "claude")
		got, err := r.h.ReadSessions(r.ctx)
		if err != nil {
			t.Fatalf("ReadSessions: %v", err)
		}
		var names []string
		for _, s := range got {
			if s.Name == "a-ship" || s.Name == "b-ship" {
				names = append(names, s.Name)
			}
		}
		if !slices.Equal(names, []string{"a-ship", "b-ship"}) {
			t.Fatalf("ReadSessions names = %q, want both ships sorted by name", names)
		}
		i := slices.IndexFunc(got, func(s sessionhost.Session) bool { return s.Name == "b-ship" })
		cached := r.mustSession("b-ship")
		if got[i].PaneID != string(lead.pane) || !reflect.DeepEqual(got[i].Options, cached.Options) {
			t.Errorf("b-ship = pane %s options %q, want pane %s options %q", got[i].PaneID, got[i].Options, lead.pane, cached.Options)
		}
		if len(got[i].Crew) != 1 || got[i].Crew[0].Name != "scout" || got[i].Crew[0].Harness != "claude" {
			t.Errorf("b-ship crew = %+v, want the one boat scout", got[i].Crew)
		}
	})

	sub(t, "ReadPaneSession gives a pane's session and the panes beside it", factory, bot, func(t *testing.T, r *rig) {
		lead := r.startShip("fleet-ship", false, [2]string{"harness", "claude"})
		boat, done := r.crewBoat(lead, "scout", "codex"), r.crewBoat(lead, "spent", "claude")
		other := r.startShip("elsewhere", false)
		r.set(sessionhost.PaneTarget(lead.pane), set("crew-held", "1"), set("launched", "L0"), set("activity", ""))
		r.set(sessionhost.PaneTarget(boat.pane), set("launched", "L1"), set("activity", "A1"))
		r.finish(done.pane, done.gate, "0")
		r.until("the finished boat's pane is dead", func() bool {
			return slices.ContainsFunc(r.mustSession(lead.name).Crew, func(c sessionhost.Crew) bool { return c.Name == "spent" && c.State == sessionhost.CrewAnchored })
		})

		for _, from := range []struct {
			pane    sessionhost.PaneID
			harness string
		}{{lead.pane, "claude"}, {boat.pane, "codex"}} {
			got, err := r.h.ReadPaneSession(r.ctx, from.pane)
			if err != nil {
				t.Fatalf("ReadPaneSession(%s): %v", from.pane, err)
			}
			if got.Session != lead.name || got.Harness != from.harness {
				t.Errorf("ReadPaneSession(%s) = session %q harness %q, want %q and %q", from.pane, got.Session, got.Harness, lead.name, from.harness)
			}
			byID := map[sessionhost.PaneID]sessionhost.SessionPane{}
			for _, p := range got.Panes {
				byID[p.ID] = p
			}
			if len(got.Panes) != 3 || byID[other.pane] != (sessionhost.SessionPane{}) {
				t.Fatalf("panes = %+v, want the ship's three and none of another session's", got.Panes)
			}
			if want := (sessionhost.SessionPane{ID: lead.pane, Launched: "L0", CrewHeld: "1"}); byID[lead.pane] != want {
				t.Errorf("the lead's pane = %+v, want %+v", byID[lead.pane], want)
			}
			if want := (sessionhost.SessionPane{ID: boat.pane, CrewName: "scout", Launched: "L1", Activity: "A1"}); byID[boat.pane] != want {
				t.Errorf("the boat's pane = %+v, want %+v", byID[boat.pane], want)
			}
			if p := byID[done.pane]; !p.Dead || p.CrewName != "spent" {
				t.Errorf("the finished boat's pane = %+v, want it dead", p)
			}
		}
		if _, err := r.h.ReadPaneSession(r.ctx, r.missing(lead.pane)); !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("ReadPaneSession of a missing pane = %v, want ErrPaneGone", err)
		}
	})
}
