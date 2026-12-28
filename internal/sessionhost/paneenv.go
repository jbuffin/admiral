package sessionhost

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/jbuffin/admiral/internal/sessionhost/procexit"
)

// Environment variables that name the session host's tmux server and the pane inside it.
// Admiral's in-pane commands read them in place of $TMUX and $TMUX_PANE, which a pane's process no longer sees.
const (
	SocketEnv = "ADMIRAL_TMUX_SOCKET"
	PaneEnv   = "ADMIRAL_PANE"
	// SessionHostEnv holds the locator of the host that started the pane, so an in-pane command runs its tmux, not the first on the pane's PATH.
	SessionHostEnv = "ADMIRAL_SESSION_HOST"
)

const (
	locatorScheme = "tmux:"
	pipeScheme    = "pipe:"
)

// PipeLocator is SessionHostEnv's value in a pane of the host that serves pipe.
func PipeLocator(pipe string) string { return pipeScheme + locatorEscaper.Replace(pipe) }

// Only a local pipe named as hostpipe.PipeName names a home's: dialing \\server\pipe\ sends that server the user's credentials.
var homePipe = regexp.MustCompile(`^\\\\\.\\pipe\\admiral-[0-9a-f]{16}$`)

func parsePipeLocator(body string) (string, error) {
	pipe, ok := unescapeLocator(body)
	if !ok || !homePipe.MatchString(pipe) {
		return "", fmt.Errorf("%w: not a session host's pipe", ErrLocator)
	}
	return pipe, nil
}

// ':' separates the locator's two fields, so both escape it, and '%' with it.
var locatorEscaper = strings.NewReplacer("%", "%25", ":", "%3A")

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

// locatorFor is "tmux:<binary>:<socket>".
func locatorFor(tmux, socket string) string {
	return locatorScheme + locatorEscaper.Replace(tmux) + ":" + locatorEscaper.Replace(socket)
}

// ErrLocator is a SessionHostEnv value an in-pane command refuses. Its text leaves the value out, so no path in it reads as one that ran.
var ErrLocator = errors.New(SessionHostEnv + " refused")

func parseLocator(s string) (tmux, socket string, err error) {
	bad := fmt.Errorf("%w: malformed tmux locator", ErrLocator)
	body, ok := strings.CutPrefix(s, locatorScheme)
	if !ok {
		return "", "", fmt.Errorf("%w: not a tmux locator", ErrLocator)
	}
	fields := strings.Split(body, ":")
	if len(fields) != 2 {
		return "", "", bad
	}
	for i, f := range fields {
		plain, ok := unescapeLocator(f)
		if !ok || !filepath.IsAbs(plain) {
			return "", "", bad
		}
		fields[i] = plain
	}
	return fields[0], fields[1], nil
}

// unescapeLocator takes only the two escapes locatorFor writes; url.PathUnescape would accept more.
func unescapeLocator(s string) (string, bool) {
	var b strings.Builder
	for {
		head, rest, found := strings.Cut(s, "%")
		b.WriteString(head)
		if !found {
			return b.String(), true
		}
		switch {
		case strings.HasPrefix(rest, "25"):
			b.WriteByte('%')
		case strings.HasPrefix(rest, "3A"):
			b.WriteByte(':')
		default:
			return "", false
		}
		s = rest[2:]
	}
}

// privateTmpDir is the TMUX_TMPDIR of a session and its crew boats: short (macOS caps a socket path at 104 bytes), never Admiral's own.
func (s Server) privateTmpDir(session string) (string, error) {
	sum := sha256.Sum256([]byte(session))
	dir := filepath.Join(filepath.Dir(s.socket), "tp", hex.EncodeToString(sum[:4]))
	return dir, os.MkdirAll(dir, 0o700)
}

// isolated unsets TMUX and TMUX_PANE on the exec side (tmux sets them after -e); sh, not env -u, which reads an argv[0] holding "=" as an assignment.
func isolated(cdir string, argv []string) []string {
	if cdir == "" {
		return append([]string{"/bin/sh", "-c", `unset TMUX TMUX_PANE; exec "$0" "$@"`}, argv...)
	}
	// tmux's -c can leave a pane in the server's deleted cwd, so enter the directory in the shell too.
	args := append([]string{argv[0], cdir}, argv[1:]...)
	return append([]string{"/bin/sh", "-c", `unset TMUX TMUX_PANE; cd "$1" || exit 1; shift; exec "$0" "$@"`}, args...)
}

// endedPane is a pane whose first program has exited, the only target respawnIsolated takes.
type endedPane struct{ target string }

// endPane ends the pane's first program before its respawn: macOS can hang tmux opening a pty while another process closes one.
func (s Server) endPane(target string) (endedPane, error) {
	out, err := s.run(call{args: []string{"display-message", "-p", "-t", target, "#{pane_dead} #{pane_pid}"}})
	if err != nil {
		return endedPane{}, err
	}
	dead, pid, _ := strings.Cut(strings.TrimSpace(out), " ")
	switch dead {
	case "1": // never signaled, as the pid may have been reused
	case "0":
		n, err := strconv.Atoi(pid)
		if err != nil {
			return endedPane{}, fmt.Errorf("pane %s has pid %q", target, pid)
		}
		if err := procexit.End(n, s.answerWithin); err != nil {
			return endedPane{}, fmt.Errorf("could not end the first program of pane %s: %w", target, err)
		}
	default:
		return endedPane{}, fmt.Errorf("tmux did not say whether pane %s is dead: %q", target, out)
	}
	return endedPane{target}, nil
}

// respawnIsolated puts the pane env after env: tmux keeps the last -e for a key, and a dock's env must not undo isolation.
func respawnIsolated(p endedPane, cdir, dir string, env, paneEnv, argv []string) []string {
	// -k still: tmux may not have noticed the exit yet.
	args := []string{"respawn-pane", "-k", "-t", p.target}
	if cdir != "" {
		args = append(args, "-c", cdir)
	}
	for _, kv := range env {
		args = append(args, "-e", kv)
	}
	return append(append(append(args, paneEnv...), "--"), isolated(dir, argv)...)
}

// paneEnvArgs are the respawn-pane -e values that let a pane's process name the server and the pane explicitly.
func (s Server) paneEnvArgs(session, pane string) ([]string, error) {
	dir, err := s.privateTmpDir(session)
	if err != nil {
		return nil, err
	}
	args := []string{"-e", SocketEnv + "=" + s.socket, "-e", PaneEnv + "=" + pane, "-e", "TMUX_TMPDIR=" + dir}
	// A relative path would mean something else in the pane's directory; the empty value then hides an inherited locator.
	locator := ""
	if filepath.IsAbs(s.tmux) && filepath.IsAbs(s.socket) {
		locator = locatorFor(s.tmux, s.socket)
	}
	return append(args, "-e", SessionHostEnv+"="+locator), nil
}
