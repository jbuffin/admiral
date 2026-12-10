package sessionhost

import (
	"context"
	"strings"
)

// Transitional: the launcher's session list still reads tmux directly; it goes when its callers take a Sessions func.

// SessionRowsAt lists (session name, @admiral-name) pairs on the socket; a server that is not running has none.
//
// Transitional: it goes when the launcher takes every taken name from a Sessions func.
func SessionRowsAt(tmux, sock string) ([][2]string, error) {
	return NewServer(tmux, sock).SessionRows()
}

// GlobalEnvNamesAt names the server's global environment; a server that is not up yet is an error.
//
// Transitional: it goes when the launcher reads the global environment through the host.
func GlobalEnvNamesAt(ctx context.Context, tmux, sock string) ([]string, error) {
	return NewServer(tmux, sock).GlobalEnvNames(ctx)
}

// TmuxPane is the id tmux itself knows a pane by, for code that still talks to the pane's server; a raw id is returned as is.
//
// Transitional: it goes when the terminal bridge and the conversation reader reach panes through the host.
func TmuxPane(id string) string {
	pane, _, _ := strings.Cut(id, "@")
	return pane
}

// PaneSocket is the socket of the server an encoded pane id means, "" for an id tmux spelled itself.
//
// Transitional: a caller reads that server itself until the bridge and the conversation reader move.
func PaneSocket(id string) string {
	_, socket, _ := strings.Cut(id, "@")
	return socket
}

// PaneOn is whether id may be used on the server at socket: one tmux spelled itself names no server.
//
// Transitional: the same callers send tmux the raw number, which another server gives to another pane.
func PaneOn(id, socket string) bool {
	named := PaneSocket(id)
	return named == "" || sameFile(named, socket)
}

// SyncStation is Sync for the station alone, so a hung fleet server holds no setup start.
//
// Transitional: it goes with the bridge's tmux-only surface.
func SyncStation(ctx context.Context, h SessionHost) error {
	if t, ok := h.(*tmuxHost); ok {
		return t.host.Sync(ctx)
	}
	return h.Sync(ctx)
}
