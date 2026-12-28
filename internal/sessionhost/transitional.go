package sessionhost

import (
	"context"
	"strings"

	"github.com/jbuffin/admiral/internal/childenv"
)

// Transitional: the launcher's session list still reads tmux directly; it goes when its callers take a Sessions func.

// SessionRowsAt lists (session name, @admiral-name) pairs on the socket; a server that is not running has none.
//
// Transitional: it goes when the launcher takes every taken name from a Sessions func.
func SessionRowsAt(tmux, sock string) ([][2]string, error) {
	return NewServer(tmux, sock).SessionRows()
}

// OpsAt is OpenAt, refused at once when h knows the server on sock has stopped answering.
//
// Transitional: it goes with the launcher's own calls by socket.
func OpsAt(h any, tmux, sock string) Ops {
	if t, ok := h.(*tmuxHost); ok && t.stalls.err(sock) != nil {
		return t.server(sock)
	}
	return OpenAt(tmux, sock)
}

// StalledAt refuses a read of the server on sock when h knows it has stopped answering, else nil.
//
// Transitional: it goes with SessionRowsAt.
func StalledAt(h any, sock string) error {
	if t, ok := h.(*tmuxHost); ok {
		return t.stalls.err(sock)
	}
	return nil
}

// GlobalEnvNamesAt names the server's global environment; a server that is not up yet is an error.
//
// Transitional: it goes when the launcher reads the global environment through the host.
func GlobalEnvNamesAt(ctx context.Context, tmux, sock string) ([]string, error) {
	return NewServer(tmux, sock).GlobalEnvNames(ctx)
}

// TmuxPane is the id tmux itself knows a pane by, for code that still talks to the pane's server; a raw id is returned as is.
//
// Transitional: it goes when the conversation reader reaches panes through the host.
func TmuxPane(id string) string {
	pane, _, _ := strings.Cut(id, "@")
	return pane
}

// PaneSocket is the socket of the server an encoded pane id means, "" for an id tmux spelled itself.
//
// Transitional: a caller reads that server itself until the conversation reader moves.
func PaneSocket(id string) string {
	_, socket, _ := strings.Cut(id, "@")
	return socket
}

// SyncStation is Sync for the station alone, so a hung fleet server holds no setup start.
//
// Transitional: it goes when StartSession takes the setup terminal.
func SyncStation(ctx context.Context, h SessionHost) error {
	if t, ok := h.(*tmuxHost); ok {
		return t.host.Sync(ctx)
	}
	return h.Sync(ctx)
}

// StartSetup starts the setup terminal unless one is running. On tmux env is all it is given of Admiral's, and
// StartSession would refuse its name; a session host takes the whole environment with env over it.
//
// Transitional: it goes when StartSession takes the setup terminal.
func StartSetup(ctx context.Context, h SessionHost, env, argv []string) error {
	t, ok := h.(*tmuxHost)
	if !ok {
		return startSetupSession(ctx, h, env, argv)
	}
	srv := NewServer(t.tmux, socketIn(t.home)).withoutUTF8().keepingTMUXEnv()
	if err := t.stalls.err(socketIn(t.home)); err != nil {
		return err
	}
	if srv.HasSession(ctx, SetupName) {
		return nil
	}
	return srv.StartDetached(SetupName, 100, 30, env, argv)
}

func startSetupSession(ctx context.Context, h SessionHost, env, argv []string) error {
	if err := h.EnsureFleet(ctx, ""); err != nil {
		return err
	}
	if has, err := h.HasSession(ctx, SetupName); has || err != nil {
		return err
	}
	vars := map[string]string{}
	for _, list := range [][]string{childenv.Base(), env} {
		for _, kv := range list {
			// An empty value would hide the one the pane has, and Windows keeps names that start with "=".
			if name, value, _ := strings.Cut(kv, "="); name != "" && value != "" {
				childenv.Set(vars, name, value)
			}
		}
	}
	_, err := h.StartSession(ctx, SessionSpec{Name: SetupName, Argv: argv, Env: vars})
	return err
}
