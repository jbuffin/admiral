package sessionhost

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var CrewName = regexp.MustCompile(`^[a-z0-9-]+$`)

// crewLaunching is the crew-name of a window whose boat has not started; CrewName refuses it.
const crewLaunching = "_launching"

// ActivityOption is stamped (RFC 3339) on every hook event: a crew boat's last_activity.
const ActivityOption = Prefix + "activity"

// CrewTranscriptOption is set on crew boats only, never a ship or the chat.
const CrewTranscriptOption = Prefix + "crew-transcript"

// CrewGateFormat is for `if -F`: a bare name is no gate, since tmux reads "0", a valid
// crew name, as false.
const (
	CrewNameFormat = "#{" + Prefix + "crew-name}"
	CrewGateFormat = "#{!=:" + CrewNameFormat + ",}"
)

// A crew boat is never "working": underway covers it. Idle waits for its lead: it holds no
// lead's Stop and flags no ship.
const (
	CrewAnchored = "anchored"
	CrewIdle     = "idle"
	CrewNeedsYou = "needs_you"
	CrewUnderway = "underway"
)

const crewKeyMark = "/crew/"

// CrewKey names a ship's crew boat where ships are named too; an empty crew is the ship itself.
func CrewKey(session, crew string) string {
	if crew == "" {
		return session
	}
	return session + crewKeyMark + crew
}

// SplitCrewKey is the reverse of CrewKey.
func SplitCrewKey(key string) (session, crew string) {
	session, crew, _ = strings.Cut(key, crewKeyMark)
	return session, crew
}

type Crew struct {
	Session      string
	Name         string
	Harness      string
	Dir          string
	Launched     string
	State        string    // CrewAnchored, CrewIdle, CrewNeedsYou or CrewUnderway
	Reason       string    // only while needs_you: the pane's @admiral-reason if it is a safe token, else "unknown"
	LastActivity time.Time // zero before the boat's first hook
	Transcript   string    // the pane's @admiral-crew-transcript when valid (ADR 0021), else empty
	Role         string    // the @admiral-role the launcher gave it, empty when none or not a valid role
	Access       string    // what it may write, one of the Access values; AccessUnknown when none was recorded
	LaunchArgs   []string  // the dock's and the caller's flags it launched with
	PaneID       string
	WindowID     string
	ExitStatus   int    // valid when State is CrewAnchored and Signal is empty
	Signal       string // the signal that killed the pane, e.g. "kill"; then there is no exit status
}

// What a crew boat may write, as the launcher read it from the boat's flags.
const (
	AccessReadonlySandbox = "readonly-sandbox"
	AccessReadonlyTools   = "readonly-tools"
	AccessWriter          = "writer"
	AccessUnknown         = "unknown"
)

// CrewAccessValue is a recorded access as read back: option text is untrusted.
func CrewAccessValue(recorded string) string {
	switch recorded {
	case AccessReadonlySandbox, AccessReadonlyTools, AccessWriter:
		return recorded
	}
	return AccessUnknown
}

// EncodeLaunchArgs is JSON, which holds no tab or newline to split a row; "" when there are none.
func EncodeLaunchArgs(args []string) string {
	if len(args) == 0 {
		return ""
	}
	b, _ := json.Marshal(args) // a string slice always marshals
	return string(b)
}

// DecodeLaunchArgs is nil for anything EncodeLaunchArgs did not write.
func DecodeLaunchArgs(recorded string) []string {
	var args []string
	if json.Unmarshal([]byte(recorded), &args) != nil {
		return nil
	}
	return args
}

// LaunchArgsFit says whether one tmux command can record args on a boat.
func LaunchArgsFit(args []string) bool {
	return CommandSize(windowOption("@4294967295", launchArgsOption, EncodeLaunchArgs(args))) <= maxCommand
}

func windowOption(window, option, value string) []string {
	return []string{"set-option", "-w", "-t", window, option, value}
}

const (
	accessOption     = Prefix + "access"
	launchArgsOption = Prefix + "launch-args"
)

func CrewState(paneDead bool, paneState string) string {
	switch {
	case paneDead:
		return CrewAnchored
	case paneState == "needs_you":
		return CrewNeedsYou
	case paneState == CrewIdle:
		return CrewIdle
	}
	return CrewUnderway
}

// parseCrew is the one crew rule: parseRows and ReadCrew both use it.
func parseCrew(rows []string, known map[string]bool) map[string][]Crew {
	out, _ := readCrew(rows, known)
	return out
}

func crewClashes(rows []string, known map[string]bool) []string {
	_, clashes := readCrew(rows, known)
	return clashes
}

// A name two windows of one session claim is read for neither: a boat can rewrite its own
// @admiral-crew-name, and must not win a name from the boat that launched with it.
func readCrew(rows []string, known map[string]bool) (map[string][]Crew, []string) {
	out := map[string][]Crew{}
	seen := map[string]string{} // session NUL name -> the window that claimed it
	clash := map[string]bool{}
	for _, row := range rows {
		f := strings.Split(row, sep)
		if len(f) != fixedFields+len(optionNames)+tailFields || !known[f[0]] || f[0] == Internal {
			continue
		}
		tail := f[fixedFields+len(optionNames):]
		key := f[0] + "\x00" + tail[0]
		if !CrewName.MatchString(tail[0]) {
			continue
		}
		if win, dup := seen[key]; dup {
			if win != tail[2] { // another window; a second pane of the same window is the same boat
				clash[key] = true
			}
			continue
		}
		seen[key] = tail[2]
		opt := map[string]string{}
		for i, n := range optionNames {
			opt[n] = f[fixedFields+i]
		}
		c := Crew{Session: f[0], Name: tail[0], Harness: opt["harness"], Dir: opt["dir"], Launched: opt["launched"],
			State: CrewState(paneEnded(f), f[6]), PaneID: tail[1], WindowID: tail[2]}
		if CrewName.MatchString(tail[4]) { // option text is untrusted
			c.Role = tail[4]
		}
		if ValidCrewTranscriptPath(tail[5]) { // option text is untrusted
			c.Transcript = tail[5]
		}
		c.Access, c.LaunchArgs = CrewAccessValue(tail[8]), DecodeLaunchArgs(tail[9])
		if c.State == CrewNeedsYou {
			c.Reason = "unknown"
			if SafeToken.MatchString(f[7]) {
				c.Reason = f[7]
			}
		}
		if c.State == CrewAnchored {
			c.Signal = signalName(f[3])
			c.ExitStatus, _ = strconv.Atoi(f[2])
		}
		if t, err := time.Parse(time.RFC3339, tail[3]); err == nil {
			c.LastActivity = t
		}
		out[f[0]] = append(out[f[0]], c)
	}
	var clashes []string
	for key := range clash {
		session, name, _ := strings.Cut(key, "\x00")
		clashes = append(clashes, session+"/"+name)
		kept := out[session][:0]
		for _, c := range out[session] {
			if c.Name != name {
				kept = append(kept, c)
			}
		}
		out[session] = kept
	}
	sort.Strings(clashes)
	for _, l := range out {
		sort.Slice(l, func(i, j int) bool { return l[i].Name < l[j].Name })
	}
	return out, clashes
}

// The server and `admiral crew list` both read crew here, so they compute the same state.
func ReadCrew(tmux, sock, session string) ([]Crew, error) {
	ctx, cancel := context.WithTimeout(context.Background(), answerWithin)
	defer cancel()
	return readCrewWithin(time.Second)(ctx, tmux, sock, session)
}

// readCrewWithin is ReadCrew under ctx, with its own wait for a child that keeps the pipe open.
func readCrewWithin(waitDelay time.Duration) func(ctx context.Context, tmux, sock, session string) ([]Crew, error) {
	return func(ctx context.Context, tmux, sock, session string) ([]Crew, error) {
		run := func(args ...string) ([]string, error) {
			cmd := exec.CommandContext(ctx, tmux, append([]string{"-f", "/dev/null", "-S", sock, "-u"}, args...)...)
			cmd.WaitDelay = waitDelay
			out, err := cmd.Output()
			if err != nil {
				return nil, err
			}
			return strings.Split(strings.TrimRight(readBack(tmux, string(out)), "\n"), "\n"), nil
		}
		crew, err := crewFrom(run, session, reapServer)
		// A killed call reads like any other failure, so the deadline is reported here.
		if cerr := ctx.Err(); cerr != nil {
			return nil, fmt.Errorf("the tmux server did not answer: %w", cerr)
		}
		return crew, err
	}
}

func crewFrom(run func(args ...string) ([]string, error), session string, reap func(pid int) error) ([]Crew, error) {
	rows, _, _, err := readRows(func(nonce string) ([]string, error) { // a boat still cut is left out
		return run("list-panes", "-s", "-t", "="+session+":", "-F", rowFormat(nonce))
	}, reap)
	if err != nil {
		return nil, err
	}
	return parseCrew(rows, map[string]bool{session: true})[session], nil
}

// The server's bell handling only flags ships, so a Codex crew boat that rang is marked
// needs you on its own pane here, unless a hook or observer says it already asks or rests. The script's first argument is the socket and its third the window.
func crewBell(tmux string) string {
	t := shQuote(tmux) + ` -S "$1"`
	return `crew=$(` + t + ` show-options -wqv -t "$3" @admiral-crew-name)` + "\n" +
		`harness=$(` + t + ` show-options -wqv -t "$3" @admiral-harness)` + "\n" +
		`state=$(` + t + ` show-options -pqv -t "$3" @admiral-state)` + "\n" +
		`if [ -n "$crew" ] && [ "$harness" = codex ] && [ "$state" != needs_you ] && [ "$state" != ` + CrewIdle + ` ]; then ` + t + ` set-option -p -t "$3" @admiral-reason bell \; set-option -p -t "$3" @admiral-state needs_you; fi` + "\n"
}
