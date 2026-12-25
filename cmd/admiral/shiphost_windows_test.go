// The server's own path to a real session host: started on demand, launched on, and listed by another client.
package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/hostpipe"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/state"
)

func TestTheServerStartsAHostOnDemandAndANewClientListsTheShip(t *testing.T) {
	dir, work := t.TempDir(), t.TempDir()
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
	h, err := openShipHost(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); h.run(ctx) }()
	defer func() { cancel(); <-done }()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work},
		Harnesses: []config.Harness{{Name: "claude", Executable: exe, Found: true}}}}}
	l := &launcher.Launcher{Home: dir, Config: func() *config.Config { return cfg }}
	h.wire(l)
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
	deadline := time.After(time.Minute)
	for !lost() {
		select {
		case <-changed:
		case <-deadline:
			t.Fatalf("the ship never turned lost: %+v", s.List())
		}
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
