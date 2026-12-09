package sessionhost

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Environment variables that name the session host's tmux server and the pane inside it.
// Admiral's in-pane commands read them in place of $TMUX and $TMUX_PANE, which a pane's process no longer sees.
const (
	SocketEnv = "ADMIRAL_TMUX_SOCKET"
	PaneEnv   = "ADMIRAL_PANE"
)

var paneID = regexp.MustCompile(`^%[0-9]+$`)

// ValidPaneID is true for the form tmux gives a pane, the only one a nested command may take.
func ValidPaneID(s string) bool { return paneID.MatchString(s) }

// CurrentSocket is the server the process runs under: ADMIRAL_TMUX_SOCKET, else the path in $TMUX for a ship launched before it.
func CurrentSocket() string {
	if s := os.Getenv(SocketEnv); s != "" {
		return s
	}
	sock, _, _ := strings.Cut(os.Getenv("TMUX"), ",")
	return sock
}

// CurrentPane is the pane the process runs in: ADMIRAL_PANE, else $TMUX_PANE for a ship launched before it. It is "" unless it is a pane id.
func CurrentPane() string {
	p := os.Getenv(PaneEnv)
	if p == "" {
		p = os.Getenv("TMUX_PANE")
	}
	if !ValidPaneID(p) {
		return ""
	}
	return p
}

// privateTmpDir is the TMUX_TMPDIR of one tmux session and its crew boats: beside the server's socket, short because a
// socket path is limited to 104 bytes on macOS, and never the directory that holds Admiral's own socket.
func (s Server) privateTmpDir(session string) (string, error) {
	sum := sha256.Sum256([]byte(session))
	dir := filepath.Join(filepath.Dir(s.socket), "tp", hex.EncodeToString(sum[:4]))
	return dir, os.MkdirAll(dir, 0o700)
}

// isolated runs argv with the variables that reach Admiral's server removed. tmux sets TMUX and TMUX_PANE in the pane after
// it applies the session environment and -e, so only the exec side can drop them.
// It is sh, not env -u, because env reads a leading argument with an "=" (a home path can hold one) as an assignment;
// the fixed script takes argv as positional parameters, so nothing re-parses it.
func isolated(argv []string) []string {
	return append([]string{"/bin/sh", "-c", `unset TMUX TMUX_PANE; exec "$0" "$@"`}, argv...)
}

// paneEnvArgs are the respawn-pane -e values that let a pane's process name the server and the pane explicitly.
func (s Server) paneEnvArgs(session, pane string) ([]string, error) {
	dir, err := s.privateTmpDir(session)
	if err != nil {
		return nil, err
	}
	return []string{"-e", SocketEnv + "=" + s.socket, "-e", PaneEnv + "=" + pane, "-e", "TMUX_TMPDIR=" + dir}, nil
}
