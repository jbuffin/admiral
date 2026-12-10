package main

import (
	"context"
	"errors"
	"time"

	"github.com/jbuffin/admiral/internal/routines"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// serverReads is the part of the host's view the wiring reads.
type serverReads interface {
	Snapshot() ([]sessionhost.Session, map[string]bool)
	Unreadable() []string
}

// hostState is what the ship cards need to know of the servers: whether any is lost, and every unreadable name.
func hostState(view serverReads) (lost bool, unreadable []string) {
	_, lostBy := view.Snapshot()
	return len(lostBy) > 0, view.Unreadable()
}

// wallClockEnderVia ends a ship's harness on the server that holds it; its pane stays, so the ship shows anchored.
func wallClockEnderVia(h sessionhost.Ops) func(session string, minutes int) error {
	return func(session string, minutes int) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := h.EndHarness(ctx, session, routines.WallClockReason(minutes), 5*time.Second)
		if errors.Is(err, sessionhost.ErrPaneDead) {
			return routines.ErrAlreadyEnded
		}
		return err
	}
}

// titleSetter writes a ship's title options on the server that holds it.
func titleSetter(h sessionhost.Ops) func(ctx context.Context, session string, opts map[string]string) error {
	return func(ctx context.Context, session string, opts map[string]string) error {
		return h.SetOptions(ctx, sessionhost.SessionTarget(session), sessionhost.MapOptions(opts))
	}
}

// memberServers is the station's server and the server of each socket the view lists a ship on.
func memberServers(view serverReads, tmux, station string) func() []sessionhost.Server {
	return func() []sessionhost.Server {
		out := []sessionhost.Server{sessionhost.NewServer(tmux, station)}
		seen := map[string]bool{station: true}
		rows, _ := view.Snapshot()
		for _, sess := range rows {
			if sess.Socket != "" && !seen[sess.Socket] {
				seen[sess.Socket] = true
				out = append(out, sessionhost.NewServer(tmux, sess.Socket))
			}
		}
		return out
	}
}
