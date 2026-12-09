package main

import (
	"context"
	"errors"
	"time"

	"github.com/jbuffin/admiral/internal/routines"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// hostState is what the ship cards need to know of the servers: whether any member is lost, and every unreadable name.
func hostState(view sessionhost.Servers) (lost bool, unreadable []string) {
	_, lostBy := view.Snapshot()
	return len(lostBy) > 0, view.Unreadable()
}

// wallClockEnderVia ends a ship's harness on the server the resolver finds it on; its pane stays, so the ship shows anchored.
func wallClockEnderVia(res sessionhost.Resolver) func(session string, minutes int) error {
	return func(session string, minutes int) error {
		_, _, h, err := res(session)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err = h.EndHarness(ctx, session, routines.WallClockReason(minutes), 5*time.Second)
		if errors.Is(err, sessionhost.ErrPaneDead) {
			return routines.ErrAlreadyEnded
		}
		return err
	}
}

// titleSetter writes a ship's title options on the server the resolver finds it on.
func titleSetter(res sessionhost.Resolver) func(ctx context.Context, session string, opts map[string]string) error {
	return func(ctx context.Context, session string, opts map[string]string) error {
		_, _, h, err := res(session)
		if err != nil {
			return err
		}
		return h.SetOptions(ctx, session, opts)
	}
}

// memberServers is the station's server and the server of each socket the view lists a ship on.
func memberServers(view sessionhost.Servers, tmux, station string) func() []sessionhost.Server {
	return func() []sessionhost.Server {
		out := []sessionhost.Server{sessionhost.NewServer(tmux, station)}
		seen := map[string]bool{station: true}
		for _, sess := range view.Sessions() {
			if sess.Socket != "" && !seen[sess.Socket] {
				seen[sess.Socket] = true
				out = append(out, sessionhost.NewServer(tmux, sess.Socket))
			}
		}
		return out
	}
}
