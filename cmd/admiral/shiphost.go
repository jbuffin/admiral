package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"

	"github.com/jbuffin/admiral/internal/bridge"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// shipHost is where the server's ships run: tmux, or on Windows Admiral's session host.
type shipHost struct {
	sessions sessionhost.SessionHost
	// socket is what a row of the station's own server carries.
	socket string
	// tmux is empty where ships run on a session host, or where tmux is missing.
	tmux string
	pipe bool
	// unavailable is why the session host cannot be readied; nil where it can.
	unavailable error
	// sockets looks a session up over several servers; nil where there is one.
	sockets func(session string) []string
	// run watches the ships until ctx ends; nil when there is nothing to watch.
	run func(ctx context.Context)
	// restart ends a session host and starts none; nil where there is none to end.
	restart func(ctx context.Context) error
}

func (h shipHost) available() bool { return h.unavailable == nil && (h.pipe || h.tmux != "") }

func (h shipHost) wireBridge(b *bridge.Service, dir string) {
	b.Host, b.Sockets, b.Unavailable = h.sessions, h.sockets, h.unavailable
	if exe, err := os.Executable(); err == nil && h.available() {
		b.Setup = &bridge.SetupCommand{Exe: exe, Home: dir}
	}
}

func (h shipHost) wire(l *launcher.Launcher) {
	l.Tmux, l.Pipe, l.Socket, l.Ops, l.Sessions = h.tmux, h.pipe, h.socket, h.sessions, liveSessions(h.sessions)
	l.Unavailable = h.unavailable
	// With nothing to run on there are no fleet servers, so no fleet chat is looked for on one.
	if h.available() {
		l.Fleets = h.sessions
	}
}

// start runs the host and returns once it takes a launch, so that Admiral serves none it would refuse for being early.
func (h shipHost) start(ctx context.Context, background *sync.WaitGroup) {
	if h.run == nil {
		return
	}
	returned := make(chan struct{})
	background.Add(1)
	go func() {
		defer background.Done()
		defer close(returned)
		h.run(ctx)
	}()
	// A session host's calls wait for Run themselves.
	if s, ok := h.sessions.(interface{ Started() <-chan struct{} }); ok {
		select {
		case <-s.Started():
		case <-returned:
		case <-ctx.Done():
		}
	}
}

// tmuxShipHost is one host over the station and every Fleet tmux server. Without tmux Admiral still serves its
// config; there are no ships and a launch is refused.
func tmuxShipHost(dir string, fleets func() []string) (shipHost, error) {
	tmux, err := sessionhost.FindTmux()
	if err != nil {
		fmt.Fprintln(os.Stderr, "admiral: tmux not found on PATH: ships are unavailable")
		tmux = ""
	} else if tmux, err = filepath.Abs(tmux); err != nil {
		return shipHost{}, err
	}
	sessions := sessionhost.Start(dir, fleets)
	servers, station, _ := sessionhost.TmuxServers(sessions)
	station.HoldReconnect = stationReconnectHold()
	h := shipHost{sessions: sessions, socket: filepath.Join(dir, "tmux.sock"), tmux: tmux, sockets: servers.SocketsOf}
	if tmux != "" {
		h.run = sessions.Run
	}
	return h, nil
}

// pipeClient is the server's one hold on the home's session host.
type pipeClient interface {
	Dial(ctx context.Context) (net.Conn, error)
	DialOrStart(ctx context.Context) (net.Conn, error)
	Retire(ctx context.Context) error
	Restart(ctx context.Context) error
}

func pipeShipHost(client pipeClient, version string) (shipHost, error) {
	retire := func(ctx context.Context) {
		if err := client.Retire(ctx); err != nil && !errors.Is(ctx.Err(), context.Canceled) {
			fmt.Fprintln(os.Stderr, "admiral: the session host of another build was not replaced:", err)
		}
	}
	sessions, err := sessionhost.NewPipeHost(client.Dial, version, sessionhost.StartsHost(client.DialOrStart), sessionhost.RetiresFirst(retire))
	if err != nil {
		return shipHost{}, err
	}
	return shipHost{sessions: sessions, socket: pipeproto.Socket, pipe: true, run: sessions.Run, restart: client.Restart}, nil
}

// noShipHost is the server's host when the session host cannot be readied: it starts and watches nothing.
func noShipHost(cause error, version string) (shipHost, error) {
	sessions, err := sessionhost.NewPipeHost(func(context.Context) (net.Conn, error) { return nil, cause }, version)
	if err != nil {
		return shipHost{}, err
	}
	return shipHost{sessions: sessions, socket: pipeproto.Socket, pipe: true, unavailable: cause}, nil
}
