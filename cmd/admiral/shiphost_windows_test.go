// The server's own path to a real session host: started on demand, launched on, and listed by another client.
package main

import (
	"context"
	"net"
	"os"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/hostpipe"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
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
