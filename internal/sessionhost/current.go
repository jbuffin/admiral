package sessionhost

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// The hooks reach the ship's tmux server through $ADMIRAL_TMUX_SOCKET (the path in $TMUX for an older ship), so they need no running Admiral.

// CurrentDeadline bounds each read on the current server, so a stuck server
// can't stall a hook (the final write has no deadline).
const CurrentDeadline = 2 * time.Second

// The pane options only the hooks write.
const (
	HarnessOption = Prefix + "harness"
	// LaunchedOption is RFC 3339.
	LaunchedOption = Prefix + "launched"
	// CrewHeldOption marks a lead pane whose Stop waits on working crew.
	CrewHeldOption = Prefix + "crew-held"
	// MonitorsOption holds the space-separated task ids of the Monitors a Claude session
	// armed that may still run.
	MonitorsOption = Prefix + "monitors"
	// StatuslineOption holds the compact JSON `admiral statusline` keeps from Claude's status line.
	StatuslineOption = Prefix + "statusline"
)

// Join skips an empty call.
func Join(calls ...[]string) []string {
	var out []string
	for _, c := range calls {
		if len(c) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, ";")
		}
		out = append(out, c...)
	}
	return out
}

func SetPaneCall(pane, option, value string) []string {
	return []string{"set", "-p", "-t", pane, option, value}
}

func UnsetPaneCall(pane, option string) []string {
	return []string{"set", "-p", "-u", "-q", "-t", pane, option}
}

// NewStopID is the id of one needs-you prompt, minted by whoever writes the state.
func NewStopID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ValidStopID is true only for an id NewStopID could have made: a pane option anyone can set is not a stop id until it has this shape.
func ValidStopID(s string) bool {
	if len(s) != 16 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// StateCall is StateOptions as one tmux call on the pane.
func StateCall(pane, reason string, ifUnset bool, state string) []string {
	calls := make([][]string, 0, 3)
	for _, o := range StateOptions(reason, ifUnset, state) {
		calls = append(calls, setOptionArgs("set", true, pane, o))
	}
	return Join(calls...)
}

// CrewTranscriptCall sets the option only where the pane's window has a crew name, so a
// ship's pane and the chat never get it. ValidCrewTranscriptPath leaves nothing to escape.
func CrewTranscriptCall(pane, path string) []string {
	return []string{"if", "-F", "-t", pane, CrewGateFormat,
		"set -p -t " + pane + " " + CrewTranscriptOption + " '" + path + "'"}
}

func CurrentHarnessCall(pane string) []string {
	return []string{"display", "-p", "-t", pane, "#{" + HarnessOption + "}"}
}

// BoatCall reads the pane's harness, crew name and session name, separated by RowSeparator.
func BoatCall(pane string) []string {
	return []string{"display", "-p", "-t", pane, "#{" + HarnessOption + "}" + sep + CrewNameFormat + sep + "#{session_name}"}
}

// PaneOptionCall does not fall back to the window's and the session's option.
func PaneOptionCall(pane, option string) []string {
	return []string{"show-options", "-pqv", "-t", pane, option}
}

// SessionPanesCall rows: pane id, pane_dead, crew name, launched, activity, crew-held.
func SessionPanesCall(pane string) []string {
	return []string{"list-panes", "-s", "-t", pane, "-F", strings.Join([]string{"#{pane_id}", "#{pane_dead}", CrewNameFormat,
		"#{" + LaunchedOption + "}", "#{" + ActivityOption + "}", "#{" + CrewHeldOption + "}"}, RowSeparator)}
}

const RowSeparator = sep

// withServer names the server by -S, and by nothing else: no socket means no call, never tmux's default server.
func withServer(args []string) ([]string, error) {
	sock := CurrentSocket()
	if sock == "" {
		return nil, errNoServer
	}
	return append([]string{"-S", sock}, args...), nil
}

var errNoServer = errors.New("no tmux server named: ADMIRAL_TMUX_SOCKET and TMUX are unset")

// -u keeps the unit separator in a format intact.
func ReadCurrent(args ...string) (string, error) {
	full, err := withServer(append([]string{"-u"}, args...))
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), CurrentDeadline)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", full...).Output()
	return strings.TrimRight(string(out), "\n"), err
}

// WriteCurrentWithin is WriteCurrent with a deadline, for a caller that must not wait on a hung server.
func WriteCurrentWithin(args []string, d time.Duration) error {
	full, err := withServer(args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return exec.CommandContext(ctx, "tmux", full...).Run()
}

func WriteCurrent(args []string) error {
	full, err := withServer(args)
	if err != nil {
		return err
	}
	return exec.Command("tmux", full...).Run()
}
