// The server's own path to a real session host: started on demand, launched on, and listed by another client.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/windows/registry"

	"github.com/jbuffin/admiral/internal/bridge"
	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/hostpipe"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/state"
)

// hostedLauncher is a launcher wired as the server wires it, on a real session host of a temporary home.
// Its harness is this binary.
func hostedLauncher(t *testing.T, chat config.ChatSettings, docks map[string]string) (dir, work string, h shipHost, l *launcher.Launcher) {
	t.Helper()
	dir, work = t.TempDir(), t.TempDir()
	t.Setenv("ADMIRAL_HOME", dir)
	client, err := hostpipe.Open(dir, version)
	if err != nil {
		t.Fatal(err)
	}
	// Registered after TempDir so that it runs first: the host and its panes sit in those folders.
	t.Cleanup(func() {
		if err := client.Restart(context.Background()); err != nil {
			t.Errorf("end the test's host: %v", err)
		}
	})
	h, err = openShipHost(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); h.run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work}, Chat: chat,
		Harnesses: []config.Harness{{Name: "claude", Executable: exe, Found: true, Env: docks}}}}}
	l = &launcher.Launcher{Home: dir, Config: func() *config.Config { return cfg }}
	h.wire(l)
	return dir, work, h, l
}

func TestTheServerStartsAHostOnDemandAndANewClientListsTheShip(t *testing.T) {
	dir, work, _, l := hostedLauncher(t, config.ChatSettings{}, nil)
	got, err := l.Launch(launcher.Request{Fleet: "work", Harness: "claude", Dir: work, Skill: launcher.Skill{Kind: "none"}})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}

	other, err := sessionhost.NewPipeHost(func(ctx context.Context) (net.Conn, error) { return hostpipe.Dial(ctx, dir) }, version)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := other.ReadSessions(t.Context())
	if err != nil || !slices.ContainsFunc(rows, func(s sessionhost.Session) bool { return s.Name == got.Session }) {
		t.Errorf("a new client lists %v, %v, want %s", rows, err, got.Session)
	}
}

func TestAShipOfARealHostThatEndedTurnsLostAndResumesOnANewOne(t *testing.T) {
	dir, work, claudeDir := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("ADMIRAL_HOME", dir)
	client, err := hostpipe.Open(dir, version)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Restart(context.Background()); err != nil {
			t.Errorf("end the test's host: %v", err)
		}
	})
	h, err := openShipHost(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	t.Cleanup(func() { cancel(); running.Wait() })
	running.Go(func() { h.run(ctx) })

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work},
		Harnesses: []config.Harness{{Name: "claude", Executable: exe, Found: true, Env: map[string]string{"CLAUDE_CONFIG_DIR": claudeDir}}}}}}
	l := &launcher.Launcher{Home: dir, Config: func() *config.Config { return cfg }}
	h.wire(l)
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	log := outcomes.New(filepath.Join(dir, "outcomes"), t.Logf)
	t.Cleanup(log.Close)
	changed := make(chan struct{}, 1)
	s := &ships.Service{Host: h.sessions, State: st, Hub: server.NewHub(), Outcomes: log, Launcher: l, OnChange: func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}}
	running.Go(func() { s.Run(ctx) })
	<-s.Started()

	got, lerr := s.Launch(t.Context(), launcher.Request{Fleet: "work", Harness: "claude", Dir: work, Skill: launcher.Skill{Kind: "none"}})
	if lerr != nil {
		t.Fatalf("Launch: %v", lerr)
	}
	rec, ok, err := moor.ReadLaunch(dir, got.Session)
	if err != nil || !ok {
		t.Fatalf("no launch record of %s: %v", got.Session, err)
	}
	// The stand-in harness writes no conversation, so the test writes the one a Resume looks for.
	for _, path := range []string{
		launcher.ConversationPath("claude", claudeDir, rec.Checkout, rec.Conversation),
		launcher.ResumePath("claude", claudeDir, rec.Checkout, rec.Conversation),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := client.Restart(t.Context()); err != nil {
		t.Fatalf("end the host: %v", err)
	}
	lost := func() bool {
		return slices.ContainsFunc(s.List(), func(sh ships.Ship) bool { return sh.Session == got.Session && sh.Status == ships.StatusLost })
	}
	for !lost() {
		<-changed
	}

	if _, lerr := s.Resume(t.Context(), got.Session); lerr != nil {
		t.Fatalf("Resume: %v", lerr)
	}
	other, err := sessionhost.NewPipeHost(func(ctx context.Context) (net.Conn, error) { return hostpipe.Dial(ctx, dir) }, version)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := other.ReadSessions(t.Context())
	if err != nil || !slices.ContainsFunc(rows, func(row sessionhost.Session) bool { return row.Name == got.Session }) {
		t.Errorf("the new host lists %v, %v, want %s", rows, err, got.Session)
	}
}

// paneEnded returns once the host no longer runs session, or a pane of it, with what the host said.
func paneEnded(conn net.Conn, session string) error {
	send := func(request map[string]any) error {
		body, err := json.Marshal(request)
		if err != nil {
			return err
		}
		return pipeproto.WriteFrame(conn, pipeproto.KindJSON, body)
	}
	if err := send(map[string]any{"op": pipeproto.OpHello, "protocol": pipeproto.Protocol}); err != nil {
		return err
	}
	if _, err := pipeproto.ReadMessage(conn); err != nil {
		return err
	}
	if err := send(map[string]any{"id": 1, "op": pipeproto.OpSubscribe}); err != nil {
		return err
	}
	seen := false
	for {
		_, payload, err := pipeproto.ReadFrame(conn)
		if err != nil {
			return fmt.Errorf("the host's events: %w", err)
		}
		var change pipeproto.Change
		if err := json.Unmarshal(payload, &change); err != nil {
			return fmt.Errorf("the host's events: %w", err)
		}
		if change.Event == pipeproto.EventLagged {
			return errors.New("the host's events lagged")
		}
		if change.Event == pipeproto.EventReady && !seen || slices.Contains(change.Removed, session) {
			return fmt.Errorf("the host has no session %s", session)
		}
		for _, s := range change.Sessions {
			if s.Name != session {
				continue
			}
			seen = true
			for _, p := range s.Panes {
				if p.Dead {
					return fmt.Errorf("pane %s of %s died: status %d %s", p.ID, session, p.Status, p.Signal)
				}
			}
		}
	}
}

func TestAPanesEnvironmentIsAFreshOneAndNotTheServers(t *testing.T) {
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("SERVERS_OWN_THING", "server")
	t.Setenv("HOME", `C:\servers-home`)
	// As `admiral serve` does, before anything starts the host.
	restore, err := childenv.Serve()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	// The dock names another home, which no pane may be left with.
	docks := map[string]string{"DOCKS_OWN": "dock", "ADMIRAL_HOME": t.TempDir()}
	dir, work, h, l := hostedLauncher(t, config.ChatSettings{Harness: "claude", Model: "sonnet"}, docks)

	reports, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reports.Close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = os.Remove(exe+paneReport), os.Remove(exe+paneFailure) })
	if err := os.WriteFile(exe+paneReport, []byte(reports.Addr().String()), 0o600); err != nil {
		t.Fatal(err)
	}
	// pane is the environment of session's newest pane, checked for what every pane gets and must not.
	pane := func(row, session string) map[string]string {
		t.Helper()
		watch, err := hostpipe.Dial(t.Context(), dir)
		if err != nil {
			t.Fatalf("%s: watch its pane: %v", row, err)
		}
		defer watch.Close()
		ended := make(chan error, 1)
		go func() { ended <- paneEnded(watch, session) }()
		type report struct {
			list []string
			err  error
		}
		reported := make(chan report, 1)
		go func() {
			var r report
			conn, err := reports.Accept()
			if r.err = err; err == nil {
				r.err = json.NewDecoder(conn).Decode(&r.list)
				_ = conn.Close()
			}
			reported <- r
		}()
		var got report
		select {
		case got = <-reported:
		case err := <-ended:
			why, _ := os.ReadFile(exe + paneFailure)
			t.Fatalf("%s: its pane never reported: %v %s", row, err, why)
		}
		if got.err != nil {
			t.Fatalf("%s: read its environment: %v", row, got.err)
		}
		env := map[string]string{}
		for _, kv := range got.list {
			name, value, _ := strings.Cut(kv, "=")
			env[strings.ToUpper(name)] = value
		}
		for _, name := range []string{"CLAUDECODE", "SERVERS_OWN_THING"} {
			if v, ok := env[name]; ok {
				t.Errorf("%s: inherits %s=%s from the server's process", row, name, v)
			}
		}
		if env["ADMIRAL_HOME"] != dir {
			t.Errorf("%s: ADMIRAL_HOME = %q, want %q", row, env["ADMIRAL_HOME"], dir)
		}
		if env["ADMIRAL_SESSION_HOST"] == "" {
			t.Errorf("%s: no ADMIRAL_SESSION_HOST", row)
		}
		return env
	}
	has := func(row string, env map[string]string, name, value string) {
		t.Helper()
		if env[name] != value {
			t.Errorf("%s: %s = %q, want %q", row, name, env[name], value)
		}
	}
	launch := func(row string) (string, map[string]string) {
		t.Helper()
		got, err := l.Launch(launcher.Request{Fleet: "work", Harness: "claude", Dir: work, Skill: launcher.Skill{Kind: "none"}})
		if err != nil {
			t.Fatalf("%s: %v", row, err)
		}
		env := pane(row, got.Session)
		has(row, env, "DOCKS_OWN", "dock")
		if env["ADMIRAL_REPORT"] == "" {
			t.Errorf("%s: no ADMIRAL_REPORT", row)
		}
		return got.Session, env
	}
	ship, _ := launch("ship")

	// A name of the test's own, added once the host is running.
	late := "LATE_PANE_THING_" + strconv.Itoa(os.Getpid())
	key, _, err := registry.CreateKey(registry.CURRENT_USER, "Environment", registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := key.DeleteValue(late); err != nil && !errors.Is(err, registry.ErrNotExist) {
			t.Error(err)
		}
		key.Close()
	})
	if err := key.SetStringValue(late, "late"); err != nil {
		t.Fatal(err)
	}
	_, second := launch("a ship after a user variable changed")
	has("a ship after a user variable changed", second, late, "late")

	// Added after the ship started, so only the boat's own launch can give it to a pane.
	docks["BOATS_OWN"] = "boat"
	if err := l.LaunchCrew(launcher.CrewRequest{Session: ship, Name: "mate", Dir: work}); err != nil {
		t.Fatalf("LaunchCrew: %v", err)
	}
	has("crew boat", pane("crew boat", ship), "BOATS_OWN", "boat")

	if err := l.StartChat("work"); err != nil {
		t.Fatalf("StartChat: %v", err)
	}
	chat := pane("chat", sessionhost.ChatSession("work"))
	has("chat", chat, "DOCKS_OWN", "dock")
	has("chat", chat, "ADMIRAL_CHAT_FLEET", "work")

	b := &bridge.Service{Socket: h.socket}
	h.wireBridge(b, dir)
	mux := http.NewServeMux()
	b.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/setup", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/setup = %d %s", rec.Code, rec.Body)
	}
	setup := pane("setup terminal", sessionhost.SetupName)
	has("setup terminal", setup, sessionhost.SetupTerminalEnv, "1")
	if setup["HOME"] == `C:\servers-home` {
		t.Errorf("setup terminal: HOME is the server's, %q", setup["HOME"])
	}
}
