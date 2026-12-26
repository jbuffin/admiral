package conformance

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// routing is the cases of a host with more than one server; each skips when the Subject lacks the hook it needs.
func routing(t *testing.T, factory Factory, bot string) {
	multi(t, "sessions on two fleets and the station are one host", factory, bot, func(t *testing.T, r *rig) {
		a, b, s := r.startOn(r.fleets[0], "a"), r.startOn(r.fleets[1], "b"), r.startOn("", "s")
		r.sync()
		ra, rb, rs := r.row("a"), r.row("b"), r.row("s")
		r.apart(ra, rb, rs)
		for _, c := range []struct {
			ship ship
			row  sessionhost.Session
		}{{a, ra}, {b, rb}, {s, rs}} {
			if c.row.PaneID != string(c.ship.pane) {
				t.Errorf("the row of %q has pane %q, StartSession gave %q", c.ship.name, c.row.PaneID, c.ship.pane)
			}
			if !strings.HasSuffix(string(c.ship.pane), "@"+c.row.Socket) {
				t.Errorf("pane %q does not name its socket %q", c.ship.pane, c.row.Socket)
			}
		}

		boat, err := r.h.StartPane(r.ctx, "b", sessionhost.PaneSpec{Name: "boat", Harness: "claude", Dir: t.TempDir(), Env: clientEnv(), Command: []string{r.bot, b.gate}})
		if err != nil {
			t.Fatalf("StartPane on a fleet's session: %v", err)
		}
		r.sync()
		if crew := r.row("b").Crew; len(crew) != 1 || crew[0].PaneID != string(boat) {
			t.Errorf("the crew of b = %+v, want the one pane %q", crew, boat)
		}

		r.set(sessionhost.PaneTarget(a.pane), set("title", "A"))
		if err := r.h.SyncSession(r.ctx, "a"); err != nil {
			t.Fatalf("SyncSession: %v", err)
		}
		if got := r.row("a").Options["title"]; got != "A" {
			t.Errorf("a's title after SyncSession = %q, want A", got)
		}
		for _, other := range []ship{b, s} {
			if got, err := r.h.ReadOption(r.ctx, sessionhost.PaneTarget(other.pane), "title"); err != nil || got != "" {
				t.Errorf("%s's title after a write to a's pane = %q, %v", other.name, got, err)
			}
		}

		if !r.h.StationKnown() || !r.h.ReadAll() || !r.h.ReadFor(r.fleets[0]) || !r.h.ReadFor("") {
			t.Errorf("StationKnown %v, ReadAll %v, ReadFor(%s) %v, ReadFor() %v; want all true",
				r.h.StationKnown(), r.h.ReadAll(), r.fleets[0], r.h.ReadFor(r.fleets[0]), r.h.ReadFor(""))
		}
		if err := r.h.AwaitRead(r.ctx, r.fleets[0]); err != nil {
			t.Errorf("AwaitRead: %v", err)
		}
		if r.h.TakeLate("a") {
			t.Error("TakeLate = true for a session this host started")
		}

		if r.ops != nil {
			ops := r.ops()
			for _, row := range []sessionhost.Session{ra, rb, rs} {
				got, err := ops.ReadSession(r.ctx, row.Name)
				if err != nil || got.Socket != row.Socket || got.PaneID != row.PaneID {
					t.Errorf("Ops.ReadSession(%q) = socket %q pane %q, %v; want %q %q", row.Name, got.Socket, got.PaneID, err, row.Socket, row.PaneID)
				}
			}
			all, err := ops.ReadSessions(r.ctx)
			if err != nil {
				t.Fatalf("Ops.ReadSessions: %v", err)
			}
			var names []string
			for _, row := range all {
				names = append(names, row.Name)
			}
			slices.Sort(names)
			if !slices.Equal(names, []string{"a", "b", "s"}) {
				t.Errorf("Ops.ReadSessions has %v, want a, b and s", names)
			}
		}

		if err := r.h.KillPane(r.ctx, a.pane); err != nil {
			t.Fatalf("KillPane: %v", err)
		}
		r.sync()
		if _, ok := r.cached("a"); ok {
			t.Error("a is still there after its only pane was killed")
		}
		r.row("b")
		r.row("s")
	})

	multi(t, "a name held on two servers is refused by every write by name", factory, bot, func(t *testing.T, r *rig) {
		if r.plant == nil {
			t.Skip("the host cannot be given a session behind its back")
		}
		dup := r.startOn(r.fleets[0], "dup")
		r.startOn(r.fleets[1], "other")
		for _, fleet := range []string{"", r.fleets[0], r.fleets[1]} {
			_, err := r.h.StartSession(r.ctx, sessionhost.SessionSpec{Name: "dup", Fleet: fleet, Dir: t.TempDir(), Argv: []string{r.bot, dup.gate}})
			if !errors.Is(err, sessionhost.ErrSessionExists) {
				t.Errorf("StartSession of a name in use, fleet %q = %v, want ErrSessionExists", fleet, err)
			}
		}
		r.plant(r.fleets[1], "dup")
		r.sync()

		refused := func(who string, ops sessionhost.Ops) {
			t.Helper()
			if ok, err := ops.HasSession(r.ctx, "dup"); err != nil || !ok {
				t.Errorf("%s HasSession of a name on two servers = %v, %v; want true", who, ok, err)
			}
			title := []sessionhost.Option{set("title", "x")}
			_, readSession := ops.ReadSession(r.ctx, "dup")
			_, readOption := ops.ReadOption(r.ctx, sessionhost.SessionTarget("dup"), "title")
			_, startPane := ops.StartPane(r.ctx, "dup", sessionhost.PaneSpec{Name: "boat", Harness: "claude", Dir: t.TempDir(), Env: clientEnv(), Command: []string{r.bot, dup.gate}})
			for call, err := range map[string]error{
				"SetOptions":  ops.SetOptions(r.ctx, sessionhost.SessionTarget("dup"), title),
				"KillSession": ops.KillSession(r.ctx, "dup"),
				"EndHarness":  ops.EndHarness(r.ctx, "dup", "why", 0),
				"ReadSession": readSession,
				"ReadOption":  readOption,
				"StartPane":   startPane,
			} {
				if !errors.Is(err, sessionhost.ErrAmbiguousSession) {
					t.Errorf("%s %s of a name on two servers = %v, want ErrAmbiguousSession", who, call, err)
				}
			}
		}
		refused("SessionHost", r.h)
		if r.ops != nil {
			refused("Ops", r.ops())
		}
		if err := r.h.SyncSession(r.ctx, "dup"); !errors.Is(err, sessionhost.ErrAmbiguousSession) {
			t.Errorf("SyncSession of a name on two servers = %v, want ErrAmbiguousSession", err)
		}
		r.sync()
		all, _ := r.h.Snapshot()
		held := 0
		for _, row := range all {
			if row.Name == "dup" {
				held++
				if row.Options["title"] != "" || row.PaneDead || len(row.Crew) != 0 {
					t.Errorf("a refused write changed dup on %s: %+v", row.Socket, row)
				}
			}
		}
		if held != 2 {
			t.Errorf("Snapshot has %d sessions named dup, want both", held)
		}

		r.set(sessionhost.PaneTarget(dup.pane), set("title", "by pane"))
		if got, err := r.h.ReadOption(r.ctx, sessionhost.PaneTarget(dup.pane), "title"); err != nil || got != "by pane" {
			t.Errorf("a write by pane id under a name clash = %q, %v", got, err)
		}
	})

	multi(t, "a lost station leaves the fleet servers working", factory, bot, func(t *testing.T, r *rig) {
		if r.hold == nil {
			t.Skip("the host's connection cannot be held")
		}
		r.hold()
		r.run()
		ev := r.subscribe()
		a := r.startOn(r.fleets[0], "a")
		r.startOn("", "s")
		r.sync()
		station, fleet := r.row("s").Socket, r.row("a").Socket
		r.apart(r.row("s"), r.row("a"))
		r.crash()
		r.expect(ev, "Reset from the station", func(e sessionhost.Event) bool { return e.Kind == sessionhost.Reset && e.Socket == station })
		all, lost := r.h.Snapshot()
		if len(lost) != 1 || !lost[station] {
			t.Errorf("lost = %v, want only %s", lost, station)
		}
		if len(all) != 1 || all[0].Name != "a" || all[0].Socket != fleet {
			t.Errorf("Snapshot with a lost station = %+v, want a on %s", all, fleet)
		}
		if r.h.Known() || r.h.StationKnown() {
			t.Errorf("Known %v, StationKnown %v with a lost station", r.h.Known(), r.h.StationKnown())
		}
		r.set(sessionhost.PaneTarget(a.pane), set("title", "still"))
		if err := r.h.SyncSession(r.ctx, "a"); err != nil {
			t.Fatalf("SyncSession on a fleet with a lost station: %v", err)
		}
		if got := r.row("a").Options["title"]; got != "still" {
			t.Errorf("a's title = %q, want still", got)
		}
		if err := r.h.Sync(r.ctx); !errors.Is(err, sessionhost.ErrHostUnavailable) {
			t.Errorf("Sync with a lost station = %v, want ErrHostUnavailable", err)
		}
	})

	multi(t, "a lost station holds a launch into a fleet", factory, bot, func(t *testing.T, r *rig) {
		r.loseStation()
		_, err := r.h.StartSession(r.ctx, sessionhost.SessionSpec{Name: "late", Fleet: r.fleets[1], Dir: t.TempDir(), Argv: []string{r.bot, filepath.Join(t.TempDir(), "gate")}})
		if !errors.Is(err, sessionhost.ErrHostUnavailable) {
			t.Errorf("StartSession into a fleet with a lost station = %v, want ErrHostUnavailable", err)
		}
	})

	multi(t, "a lost station may hold any name, so a write by name is refused", factory, bot, func(t *testing.T, r *rig) {
		a := r.loseStation()
		title := []sessionhost.Option{set("title", "x")}
		if err := r.h.SetOptions(r.ctx, sessionhost.SessionTarget("a"), title); !errors.Is(err, sessionhost.ErrHostUnavailable) {
			t.Errorf("SetOptions by name with a lost station = %v, want ErrHostUnavailable", err)
		}
		if err := r.h.KillSession(r.ctx, "a"); !errors.Is(err, sessionhost.ErrHostUnavailable) {
			t.Errorf("KillSession with a lost station = %v, want ErrHostUnavailable", err)
		}
		if got, err := r.h.ReadOption(r.ctx, sessionhost.PaneTarget(a.pane), "title"); err != nil || got != "" {
			t.Errorf("a after the refused writes: title %q, %v; want it there and unwritten", got, err)
		}
	})

	multi(t, "a Target that names a socket reaches that server alone, of two that hold the name", factory, bot, func(t *testing.T, r *rig) {
		if r.plant == nil || r.ops == nil {
			t.Skip("needs the host's own Ops, and a session started behind its back")
		}
		dup := r.startOn(r.fleets[0], "dup")
		r.startOn(r.fleets[1], "other")
		r.sync()
		first, second := r.row("dup").Socket, r.row("other").Socket
		r.apart(r.row("dup"), r.row("other"))
		r.plant(r.fleets[1], "dup")
		r.sync()
		at := func(socket string) sessionhost.Target { return sessionhost.Target{Session: "dup", Socket: socket} }
		read := func(ops sessionhost.Ops, socket, want string) {
			t.Helper()
			if got, err := ops.ReadOption(r.ctx, at(socket), "title"); err != nil || got != want {
				t.Errorf("title of dup on %s = %q, %v; want %q", socket, got, err, want)
			}
		}
		for who, ops := range map[string]sessionhost.Ops{"SessionHost": r.h, "Ops": r.ops()} {
			if err := ops.SetOptions(r.ctx, at(second), []sessionhost.Option{set("title", who)}); err != nil {
				t.Fatalf("%s SetOptions with the socket named: %v", who, err)
			}
			read(ops, second, who)
			read(ops, first, "")
		}
		if err := r.h.SetOptions(r.ctx, sessionhost.SessionTarget("dup"), []sessionhost.Option{set("title", "x")}); !errors.Is(err, sessionhost.ErrAmbiguousSession) {
			t.Errorf("SetOptions with no socket = %v, want ErrAmbiguousSession", err)
		}
		both := sessionhost.Target{Pane: dup.pane, Socket: second}
		if err := r.h.SetOptions(r.ctx, both, []sessionhost.Option{set("title", "x")}); err == nil {
			t.Error("SetOptions of a Target with a pane and a socket succeeded")
		}
		if err := r.h.KillTarget(r.ctx, at(second)); err != nil {
			t.Fatalf("KillTarget with the socket named: %v", err)
		}
		if ok, err := r.h.HasSession(r.ctx, "dup"); err != nil || !ok {
			t.Errorf("after KillTarget on %s, HasSession = %v, %v; want the one on %s left", second, ok, err, first)
		}
		read(r.h, first, "")
		if err := r.h.KillTarget(r.ctx, at(second)); !errors.Is(err, sessionhost.ErrNoSession) {
			t.Errorf("KillTarget of a name that server does not have = %v, want ErrNoSession", err)
		}
	})

	multi(t, "a Target's socket that is not one of the host's is refused", factory, bot, func(t *testing.T, r *rig) {
		if r.stranger == nil {
			t.Skip("the host has no stranger beside it")
		}
		r.startOn(r.fleets[0], "a")
		r.sync()
		other, option := r.stranger(t, "a")
		target := sessionhost.Target{Session: "a", Socket: other}
		_, readErr := r.h.ReadOption(r.ctx, target, "title")
		for call, err := range map[string]error{
			"SetOptions": r.h.SetOptions(r.ctx, target, []sessionhost.Option{set("title", "x")}),
			"ReadOption": readErr,
			"KillTarget": r.h.KillTarget(r.ctx, target),
		} {
			if !errors.Is(err, sessionhost.ErrHostUnavailable) {
				t.Errorf("%s on a stranger's socket = %v, want ErrHostUnavailable", call, err)
			}
		}
		if got := option("title"); got != "" {
			t.Errorf("the stranger's title = %q, want it unwritten", got)
		}
		gone := sessionhost.Target{Session: "a", Socket: filepath.Join(filepath.Dir(r.row("a").Socket), "gone.sock")}
		if err := r.h.SetOptions(r.ctx, gone, []sessionhost.Option{set("title", "x")}); !errors.Is(err, sessionhost.ErrNoSession) {
			t.Errorf("SetOptions on a server that is not there = %v, want ErrNoSession", err)
		}
		if got, err := r.h.ReadOption(r.ctx, sessionhost.SessionTarget("a"), "title"); err != nil || got != "" {
			t.Errorf("a's title after the refused writes = %q, %v", got, err)
		}
	})

	multi(t, "with the station lost, a Target that names a fleet's socket goes ahead", factory, bot, func(t *testing.T, r *rig) {
		r.loseStation()
		at := sessionhost.Target{Session: "a", Socket: r.row("a").Socket}
		if err := r.h.SetOptions(r.ctx, at, []sessionhost.Option{set("title", "named")}); err != nil {
			t.Fatalf("SetOptions with a fleet's socket named: %v", err)
		}
		if got, err := r.h.ReadOption(r.ctx, at, "title"); err != nil || got != "named" {
			t.Errorf("ReadOption with a fleet's socket named = %q, %v", got, err)
		}
		if err := r.h.KillTarget(r.ctx, at); err != nil {
			t.Errorf("KillTarget with a fleet's socket named: %v", err)
		}
	})

	multi(t, "a fleet server that is gone leaves the others and restarts on the next start", factory, bot, func(t *testing.T, r *rig) {
		if r.crashFleet == nil {
			t.Skip("one server cannot be ended alone")
		}
		ev := r.subscribe()
		a := r.startOn(r.fleets[0], "a")
		r.startOn(r.fleets[1], "b")
		r.sync()
		sock := r.row("a").Socket
		r.apart(r.row("a"), r.row("b"))
		r.crashFleet(r.fleets[0])
		gone := r.expect(ev, "Gone", func(e sessionhost.Event) bool { return e.Kind == sessionhost.Gone })
		if gone.Socket != sock || !slices.Equal(gone.Sessions, []string{"a"}) {
			t.Errorf("Gone = socket %q sessions %v, want %q and a", gone.Socket, gone.Sessions, sock)
		}
		all, lost := r.h.Snapshot()
		if len(lost) != 0 || len(all) != 1 || all[0].Name != "b" {
			t.Errorf("after Gone, Snapshot = %+v lost %v, want only b and nothing lost", all, lost)
		}
		if err := r.h.SendKey(r.ctx, a.pane, sessionhost.KeyEnter); !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("SendKey to a pane of a gone server = %v, want ErrPaneGone", err)
		}
		r.startOn(r.fleets[0], "again")
		r.sync()
		if got := r.row("again").Socket; got != sock {
			t.Errorf("the next start into the fleet is on %q, want %q", got, sock)
		}
	})

	multi(t, "Ops starts into a fleet only once its server runs", factory, bot, func(t *testing.T, r *rig) {
		if r.ops == nil {
			t.Skip("the host has no Ops of its own")
		}
		ops := r.ops()
		spec := func(name, gate string) sessionhost.SessionSpec {
			return sessionhost.SessionSpec{Name: name, Fleet: r.fleets[0], Dir: t.TempDir(), Argv: []string{r.bot, gate}}
		}
		gate := filepath.Join(t.TempDir(), "gate")
		if _, err := ops.StartSession(r.ctx, spec("early", gate)); !errors.Is(err, sessionhost.ErrHostUnavailable) {
			t.Fatalf("Ops.StartSession into a fleet with no server = %v, want ErrHostUnavailable", err)
		}
		a := r.startOn(r.fleets[0], "a")
		pane, err := ops.StartSession(r.ctx, spec("later", gate))
		if err != nil {
			t.Fatalf("Ops.StartSession into a running fleet: %v", err)
		}
		r.sync()
		if got := r.row("later"); got.Socket != r.row("a").Socket || got.PaneID != string(pane) || pane == a.pane {
			t.Errorf("later is pane %q on %q, Ops gave %q; a's server is %q", got.PaneID, got.Socket, pane, r.row("a").Socket)
		}
		if _, err := ops.StartSession(r.ctx, spec("a", gate)); !errors.Is(err, sessionhost.ErrSessionExists) {
			t.Errorf("Ops.StartSession of a name in use = %v, want ErrSessionExists", err)
		}
	})

	multi(t, "EnsureFleet brings a fleet's server up, new or gone, and a session starts into it", factory, bot, func(t *testing.T, r *rig) {
		if r.ops == nil || r.crashFleet == nil {
			t.Skip("needs the host's own Ops, and a server ended alone")
		}
		r.run()
		ev := r.subscribe()
		fleet := r.fleets[0]
		// Ops starts into a fleet only when its server already runs, so its start shows what EnsureFleet did.
		start := func(name string) error {
			_, err := r.ops().StartSession(r.ctx, sessionhost.SessionSpec{Name: name, Fleet: fleet, Dir: t.TempDir(), Argv: []string{r.bot, filepath.Join(t.TempDir(), "gate")}, Anchor: true})
			return err
		}
		if err := r.h.EnsureFleet(r.ctx, fleet); err != nil {
			t.Fatalf("EnsureFleet of a new fleet: %v", err)
		}
		if err := start("first"); err != nil {
			t.Fatalf("a start after EnsureFleet of a new fleet: %v", err)
		}
		r.startOn(fleet, "through the host")
		r.crashFleet(fleet)
		r.expect(ev, "Gone", func(e sessionhost.Event) bool { return e.Kind == sessionhost.Gone })
		if err := start("early"); !errors.Is(err, sessionhost.ErrHostUnavailable) {
			t.Fatalf("a start into the gone server = %v, want ErrHostUnavailable", err)
		}
		if err := r.h.EnsureFleet(r.ctx, fleet); err != nil {
			t.Fatalf("EnsureFleet of a gone server: %v", err)
		}
		if err := start("again"); err != nil {
			t.Fatalf("a start after EnsureFleet of a gone server: %v", err)
		}
	})

	// Not parallel: it sets the variables a hook runs under.
	t.Run("a pane's hook variables name that pane", func(t *testing.T) {
		r := newRig(t, factory, bot)
		r.needFleets()
		dir := t.TempDir()
		record, gate := filepath.Join(dir, "env"), filepath.Join(dir, "gate")
		pane, err := r.h.StartSession(r.ctx, sessionhost.SessionSpec{Name: "hook", Fleet: r.fleets[0], Dir: dir, Argv: []string{r.bot, gate, record}, Anchor: true})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		var body []byte
		r.until("the pane recorded its variables", func() bool {
			body, err = os.ReadFile(record)
			return err == nil
		})
		vars := strings.Split(string(body), "\n")
		socket, paneVar := vars[0], vars[1]
		at, err := sessionhost.PaneAt(socket, paneVar)
		if err != nil || at != pane {
			t.Fatalf("PaneAt(%q, %q) = %q, %v; StartSession gave %q", socket, paneVar, at, err, pane)
		}
		r.set(sessionhost.PaneTarget(at), set("title", "from the hook"))
		r.sync()
		if got := r.row("hook").Options["title"]; got != "from the hook" {
			t.Errorf("title after a write by PaneAt = %q", got)
		}

		t.Setenv(sessionhost.SocketEnv, socket)
		t.Setenv(sessionhost.PaneEnv, paneVar)
		t.Setenv("TMUX", "")
		t.Setenv("TMUX_PANE", "")
		ops, id, err := sessionhost.OpenFromEnv(nil)
		if err != nil || id != pane {
			t.Fatalf("OpenFromEnv = %q, %v; want %q", id, err, pane)
		}
		if err := ops.SetOptions(r.ctx, sessionhost.PaneTarget(id), []sessionhost.Option{set("url", "u")}); err != nil {
			t.Fatalf("SetOptions through OpenFromEnv: %v", err)
		}
		got, err := ops.ReadSession(r.ctx, "hook")
		if err != nil || got.Options["url"] != "u" || got.PaneID != string(pane) {
			t.Errorf("ReadSession through OpenFromEnv = url %q pane %q, %v", got.Options["url"], got.PaneID, err)
		}
	})

	multi(t, "a bare pane id or a socket outside the home is refused", factory, bot, func(t *testing.T, r *rig) {
		a := r.startOn(r.fleets[0], "a")
		raw, sock, ok := strings.Cut(string(a.pane), "@")
		if !ok {
			t.Fatalf("StartSession gave %q, want %%N@<socket>", a.pane)
		}
		if err := r.h.SendText(r.ctx, a.pane, ""); err != nil {
			t.Fatalf("SendText to the pane's own id: %v", err)
		}
		ids := map[string]sessionhost.PaneID{
			"a bare pane id":          sessionhost.PaneID(raw),
			"a socket outside home":   sessionhost.PaneID(raw + "@" + filepath.Join(t.TempDir(), filepath.Base(sock))),
			"a file that is no .sock": sessionhost.PaneID(raw + "@" + filepath.Join(filepath.Dir(sock), "harness")),
		}
		for what, id := range ids {
			err := r.h.SetOptions(r.ctx, sessionhost.PaneTarget(id), []sessionhost.Option{set("title", what)})
			if err == nil {
				t.Errorf("SetOptions on %s (%q) succeeded", what, id)
			}
		}
		if got, err := r.h.ReadOption(r.ctx, sessionhost.PaneTarget(a.pane), "title"); err != nil || got != "" {
			t.Errorf("title after the refused writes = %q, %v", got, err)
		}
	})

	multi(t, "sizes, a paste and the session's own option reach a fleet's session", factory, bot, func(t *testing.T, r *rig) {
		a := r.startOn(r.fleets[0], "a")
		base, memo, err := r.h.Grow(r.ctx, a.pane, 1, 1)
		if err != nil || memo.Grown {
			t.Fatalf("Grow(1, 1) = %+v, %+v, %v; want the window's own size", base, memo, err)
		}
		bigger, memo, err := r.h.Grow(r.ctx, a.pane, base.Cols+20, base.Rows+10)
		if want := (sessionhost.Size{Cols: base.Cols + 20, Rows: base.Rows + 10}); err != nil || bigger != want {
			t.Fatalf("Grow on a fleet's pane = %+v, %v; want %+v", bigger, err, want)
		}
		if got, err := r.h.RestoreSize(r.ctx, a.pane, memo); err != nil || got != base {
			t.Errorf("RestoreSize on a fleet's pane = %+v, %v; want %+v", got, err, base)
		}
		if err := r.h.Paste(r.ctx, a.pane, "ab", true); err != nil {
			t.Errorf("Paste on a fleet's pane: %v", err)
		}
		r.set(sessionhost.SessionTarget("a"), set("title", "A"))
		if got, err := r.h.ReadSessionOption(r.ctx, "a", "title"); err != nil || got != "A" {
			t.Errorf("ReadSessionOption of a fleet's session = %q, %v; want A", got, err)
		}
	})

	multi(t, "the state rules write and unset a fleet session's options", factory, bot, func(t *testing.T, r *rig) {
		a := r.startOn(r.fleets[0], "a")
		r.startOn("", "s")
		at := sessionhost.PaneTarget(a.pane)
		write := func(opts []sessionhost.Option) {
			t.Helper()
			if err := r.h.SetOptions(r.ctx, at, opts); err != nil {
				t.Fatalf("SetOptions(%+v): %v", opts, err)
			}
		}
		read := func(name, want string) {
			t.Helper()
			if got, err := r.h.ReadOption(r.ctx, at, name); err != nil || got != want {
				t.Errorf("%s on a fleet's pane = %q, %v; want %q", name, got, err, want)
			}
		}
		write(sessionhost.StopAnsweredOptions("k3 via_station"))
		read("stop-answered", "k3 via_station")
		write(sessionhost.StopAnsweredOptions(""))
		read("stop-answered", "")
		write(sessionhost.MapOptions(map[string]string{"reviewing": "r", "prs": "p"}))
		write(sessionhost.MapOptions(map[string]string{"reviewing": ""}))
		read("reviewing", "")
		read("prs", "p")
		write(sessionhost.UnsetOptions("prs", "never-set"))
		read("prs", "")
		stamp := time.Date(2026, 12, 9, 10, 30, 5, 0, time.FixedZone("plus two", 2*60*60))
		write(sessionhost.ActivityOptions(stamp))
		r.sync()
		if got := r.row("a").Activity; !got.Equal(stamp) {
			t.Errorf("a's activity = %v, want %v", got, stamp)
		}
		if got := r.row("s").Activity; !got.IsZero() {
			t.Errorf("the station's ship has activity %v after a write to a fleet's", got)
		}
	})

	multi(t, "a crew name two windows claim is taken on that fleet's ship alone", factory, bot, func(t *testing.T, r *rig) {
		r.startOn(r.fleets[0], "a")
		r.startOn(r.fleets[1], "b")
		boat := func(session string) {
			t.Helper()
			if _, err := r.h.StartPane(r.ctx, session, sessionhost.PaneSpec{Name: "scribe", Harness: "claude", Dir: t.TempDir(), Env: clientEnv(), Command: []string{r.bot, filepath.Join(t.TempDir(), "gate")}}); err != nil {
				t.Fatalf("StartPane on %s: %v", session, err)
			}
		}
		claims := func(who string, s sessionhost.Session, crew int, clashed ...string) {
			t.Helper()
			if len(s.Crew) != crew || !slices.Equal(s.ClashedCrew, clashed) {
				t.Errorf("%s of %s has crew %+v and clashed %v, want %d crew and %v", who, s.Name, s.Crew, s.ClashedCrew, crew, clashed)
			}
		}
		boat("a")
		boat("b")
		r.sync()
		r.apart(r.row("a"), r.row("b"))
		claims("Snapshot", r.row("a"), 1)
		claims("Snapshot", r.row("b"), 1)
		boat("a")
		r.sync()
		claims("Snapshot", r.row("a"), 0, "scribe")
		claims("Snapshot", r.row("b"), 1)
		if r.ops != nil {
			got, err := r.ops().ReadSession(r.ctx, "a")
			if err != nil {
				t.Fatalf("Ops.ReadSession: %v", err)
			}
			claims("Ops.ReadSession", got, 0, "scribe")
		}
	})

	multi(t, "Sync and SyncSession read a fleet's server again while its rows are cut", factory, bot, func(t *testing.T, r *rig) {
		if r.cutRows == nil {
			t.Skip("the host's rows cannot be cut")
		}
		cut := r.cutRows()
		a := r.startOn(r.fleets[0], "a")
		r.startOn("", "s")
		r.sync()
		for call, read := range map[string]func() error{
			"Sync":        func() error { return r.h.Sync(r.ctx) },
			"SyncSession": func() error { return r.h.SyncSession(r.ctx, "a") },
		} {
			r.set(sessionhost.PaneTarget(a.pane), set("title", call))
			// More than one read retries by itself.
			left := cut(r.fleets[0], "a", 4)
			if err := read(); err != nil {
				t.Fatalf("%s over cut rows: %v", call, err)
			}
			if got := r.row("a").Options["title"]; got != call || left() != 0 {
				t.Errorf("after %s, title = %q with %d rows still to cut, want %q and none", call, got, left(), call)
			}
		}
		cut(r.fleets[0], "a", 1000)
		if err := r.h.SyncSession(r.ctx, "a"); err == nil || errors.Is(err, sessionhost.ErrHostUnavailable) {
			t.Errorf("SyncSession when every row is cut = %v, want an error that is not ErrHostUnavailable", err)
		}
	})

	multi(t, "a subscriber that overflowed on two servers gets Lagged", factory, bot, func(t *testing.T, r *rig) {
		r.startOn(r.fleets[0], "a")
		r.startOn(r.fleets[1], "b")
		r.sync()
		r.apart(r.row("a"), r.row("b"))
		overflow(t, r, "a", "b")
	})
}

// multi is sub for a case that needs fleets; the host is idle until run.
func multi(t *testing.T, name string, factory Factory, bot string, body func(*testing.T, *rig)) {
	t.Run(name, func(t *testing.T) {
		t.Parallel()
		r, cancel := idleRig(t, factory, bot)
		r.needFleets()
		done := make(chan struct{})
		var started bool
		r.run = func() {
			if started {
				return
			}
			started = true
			go func() { r.h.Run(r.ctx); close(done) }()
			select {
			case <-r.h.Ready():
			case <-r.ctx.Done():
				t.Fatal("the host was not ready by the deadline")
			}
		}
		t.Cleanup(func() {
			cancel()
			if started {
				<-done
			}
		})
		body(t, r)
	})
}

// loseStation starts a ship on the first fleet and one on the station, then ends the station's server for good.
func (r *rig) loseStation() ship {
	r.t.Helper()
	if r.hold == nil {
		r.t.Skip("the host's connection cannot be held")
	}
	r.hold()
	r.run()
	ev := r.subscribe()
	a := r.startOn(r.fleets[0], "a")
	r.startOn("", "s")
	r.sync()
	station := r.row("s").Socket
	r.crash()
	r.expect(ev, "Reset from the station", func(e sessionhost.Event) bool { return e.Kind == sessionhost.Reset && e.Socket == station })
	return a
}

func (r *rig) needFleets() {
	r.t.Helper()
	if len(r.fleets) < 2 {
		r.t.Skip("the host has one server")
	}
}

// startOn starts a session on the fleet's server, "" for the station.
func (r *rig) startOn(fleet, name string) ship {
	r.t.Helper()
	if r.run != nil {
		r.run()
	}
	gate := filepath.Join(r.t.TempDir(), "gate")
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	pane, err := r.h.StartSession(ctx, sessionhost.SessionSpec{Name: name, Fleet: fleet, Dir: r.t.TempDir(),
		Options: [][2]string{{"name", name}}, Argv: []string{r.bot, gate}, Anchor: true})
	if err != nil {
		r.t.Fatalf("StartSession(%q) on fleet %q: %v", name, fleet, err)
	}
	return ship{name, pane, gate}
}

// row is the snapshot's session as last read.
func (r *rig) row(name string) sessionhost.Session {
	r.t.Helper()
	s, ok := r.cached(name)
	if !ok {
		r.t.Fatalf("Snapshot has no session %q", name)
	}
	return s
}

// apart fails the case unless each row is on a server of its own.
func (r *rig) apart(rows ...sessionhost.Session) {
	r.t.Helper()
	seen := map[string]string{}
	for _, row := range rows {
		if other, ok := seen[row.Socket]; ok || row.Socket == "" {
			r.t.Fatalf("%q and %q are both on socket %q, want a server each", other, row.Name, row.Socket)
		}
		seen[row.Socket] = row.Name
	}
}
