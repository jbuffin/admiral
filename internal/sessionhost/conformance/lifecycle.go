package conformance

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func lifecycle(t *testing.T, factory Factory, bot string) {
	sub(t, "StartSession names the pane and applies its options", factory, bot, func(t *testing.T, r *rig) {
		dir := r.t.TempDir()
		pane, err := r.h.StartSession(r.ctx, sessionhost.SessionSpec{Name: "boot", Dir: dir,
			Options: [][2]string{{"name", "Boot"}, {"title", "hello"}}, PaneOptions: [][2]string{{"state", "working"}},
			Argv: []string{r.bot, r.t.TempDir() + "/gate"}})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		got := r.mustSession("boot")
		if sessionhost.PaneID(got.PaneID) != pane {
			t.Errorf("Snapshot's PaneID = %q, StartSession returned %q", got.PaneID, pane)
		}
		if got.Options["name"] != "Boot" || got.Options["title"] != "hello" || got.State != "working" || got.PaneDead {
			t.Errorf("session = options name %q title %q, state %q, dead %v; want Boot, hello, working, alive", got.Options["name"], got.Options["title"], got.State, got.PaneDead)
		}
	})

	sub(t, "an environment variable too long to launch is a LimitError and starts nothing", factory, bot, func(t *testing.T, r *rig) {
		_, err := r.h.StartSession(r.ctx, sessionhost.SessionSpec{Name: "huge", Dir: r.t.TempDir(),
			Env: map[string]string{"BIG": strings.Repeat("x", 40000)}, Argv: []string{r.bot, r.t.TempDir() + "/gate"}})
		var limit *sessionhost.LimitError
		if !errors.As(err, &limit) {
			t.Fatalf("StartSession with a 40 KB variable = %v, want a *LimitError", err)
		}
		if _, ok := r.session("huge"); ok {
			t.Error("the refused session is in the snapshot")
		}
	})

	sub(t, "an anchored pane stays after its program exits, an unanchored session ends with it", factory, bot, func(t *testing.T, r *rig) {
		kept, gone := r.startShip("kept", true), r.startShip("ends", false)
		r.mustSession(kept.name)
		r.finish(kept.pane, kept.gate, "4")
		r.finish(gone.pane, gone.gate, "0")
		r.until("the unanchored session is gone and the anchored pane shows status 4", func() bool {
			_, ends := r.cached(gone.name)
			got, stays := r.cached(kept.name)
			return !ends && stays && got.PaneDead && got.ExitStatus == 4
		})
	})

	sub(t, "StartPane adds a crew boat that stays after exit, and KillPane removes it", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("lead", false)
		gate := r.t.TempDir() + "/boat-gate"
		boat, err := r.h.StartPane(r.ctx, s.name, sessionhost.PaneSpec{Name: "scout", Harness: "codex", Dir: r.t.TempDir(), Env: clientEnv(), Role: "builder",
			PaneOptions: [][2]string{{"codex-socket", "boat.sock"}}, Command: []string{r.bot, gate}})
		if err != nil {
			t.Fatalf("StartPane: %v", err)
		}
		if boat == "" || boat == s.pane {
			t.Fatalf("StartPane gave pane %q beside the ship's %q", boat, s.pane)
		}
		if got, ship := r.own(boat, "codex-socket"), r.own(s.pane, "codex-socket"); got != "boat.sock" || ship != "" {
			t.Errorf("codex-socket = %q on the boat, %q on the ship; want it on the boat's pane only", got, ship)
		}
		crew := func() (sessionhost.Crew, bool) {
			for _, c := range r.mustSession(s.name).Crew {
				if c.Name == "scout" {
					return c, true
				}
			}
			return sessionhost.Crew{}, false
		}
		c, ok := crew()
		if !ok {
			t.Fatal("the session's crew has no scout")
		}
		if sessionhost.PaneID(c.PaneID) != boat || c.Harness != "codex" || c.Role != "builder" || c.State != sessionhost.CrewUnderway {
			t.Errorf("crew boat = pane %q harness %q role %q state %q; want pane %q, codex, builder, underway", c.PaneID, c.Harness, c.Role, c.State, boat)
		}
		r.finish(boat, gate, "5")
		r.until("the crew boat shows anchored with status 5", func() bool {
			got, found := r.cached(s.name)
			for _, c := range got.Crew {
				if c.Name == "scout" {
					return found && c.State == sessionhost.CrewAnchored && c.ExitStatus == 5
				}
			}
			return false
		})
		if got := r.mustSession(s.name); got.PaneDead || got.PaneID != string(s.pane) {
			t.Errorf("the ship's own pane changed with the boat's exit: dead %v, pane %q", got.PaneDead, got.PaneID)
		}
		if err := r.h.KillPane(r.ctx, boat); err != nil {
			t.Fatalf("KillPane: %v", err)
		}
		if _, ok := crew(); ok {
			t.Error("the crew boat is still in the snapshot after KillPane")
		}
		if _, ok := r.cached(s.name); !ok {
			t.Error("KillPane on the boat took the session with it")
		}
	})

	sub(t, "a crew boat's access and launch args are read back unchanged, unknown when none was recorded", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("lead", false)
		args := []string{"--disallowedTools", "Bash(git *),Edit", "--note", "two\nlines\tand \"quotes\" #{pid}; ';'"}
		for _, spec := range []sessionhost.PaneSpec{
			{Name: "recorded", Harness: "claude", Access: "readonly-tools", LaunchArgs: args},
			{Name: "bare", Harness: "claude"},
		} {
			spec.Dir, spec.Env, spec.Command = r.t.TempDir(), clientEnv(), []string{r.bot, r.t.TempDir() + "/gate"}
			if _, err := r.h.StartPane(r.ctx, s.name, spec); err != nil {
				t.Fatalf("StartPane(%s): %v", spec.Name, err)
			}
		}
		got := map[string]sessionhost.Crew{}
		for _, c := range r.mustSession(s.name).Crew {
			got[c.Name] = c
		}
		if c := got["recorded"]; c.Access != "readonly-tools" || !slices.Equal(c.LaunchArgs, args) {
			t.Errorf("recorded boat = access %q args %q, want readonly-tools %q", c.Access, c.LaunchArgs, args)
		}
		if c := got["bare"]; c.Access != "unknown" || len(c.LaunchArgs) != 0 {
			t.Errorf("bare boat = access %q args %q, want unknown and none", c.Access, c.LaunchArgs)
		}
	})

	sub(t, "KillSession ends the session", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("doomed", false)
		r.mustSession(s.name)
		if err := r.h.KillSession(r.ctx, s.name); err != nil {
			t.Fatalf("KillSession: %v", err)
		}
		if _, ok := r.session(s.name); ok {
			t.Error("the session is in the snapshot after KillSession and Sync")
		}
	})

	sub(t, "Sync makes the snapshot show every write made before it", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("sync", false)
		r.sync()
		if _, ok := r.cached(s.name); !ok {
			t.Fatal("no session right after StartSession and Sync")
		}
		for _, v := range []string{"one", "two", "three", "four", "five"} {
			r.set(sessionhost.SessionTarget(s.name), set("title", v))
			r.sync()
			if got, _ := r.cached(s.name); got.Options["title"] != v {
				t.Fatalf("title right after Sync = %q, want %q", got.Options["title"], v)
			}
		}
		if err := r.h.KillSession(r.ctx, s.name); err != nil {
			t.Fatalf("KillSession: %v", err)
		}
		r.sync()
		if _, ok := r.cached(s.name); ok {
			t.Error("the session is still in the snapshot right after KillSession and Sync")
		}
	})
}
