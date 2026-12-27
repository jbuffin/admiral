package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

type shipsBody struct {
	Ships []ships.Ship `json:"ships"`
	Home  string       `json:"home"`
}

// probe checks the server's `home` field because another Admiral may hold the port.
func probe(port, dir string) (shipsBody, error) {
	none := fmt.Errorf("no running Admiral for this home on port %s", port)
	base, err := loopbackURL(port)
	if err != nil {
		return shipsBody{}, none
	}
	client := &http.Client{Timeout: time.Second}
	resp, err := client.Get(base + "/api/ships")
	if err != nil {
		return shipsBody{}, none
	}
	defer resp.Body.Close()
	// A 401 names no home, so this can't say whose Admiral it is.
	if serverRefuses && resp.StatusCode == http.StatusUnauthorized {
		return shipsBody{}, fmt.Errorf("the Admiral on port %s likely doesn't trust this program (%w), as it does one that runs sandboxed or as another user. Try again. In a Codex ship, approve the command to run it outside the sandbox", port, errRefused)
	}
	var body shipsBody
	ok := resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&body) == nil && body.Home == home.ID(dir)
	if !ok {
		return body, none
	}
	return body, nil
}

// readShips prefers the running server so the status matches the dashboard, and
// falls back to tmux with the server down.
func readShips(port, dir string, warn io.Writer) (list []ships.Ship, running bool, err error) {
	body, err := probe(port, dir)
	if err == nil {
		return body.Ships, true, nil
	}
	// A refused program is not to get the same list another way.
	if errors.Is(err, errRefused) {
		return nil, false, err
	}
	list, err = shipsFromTmux(dir, warn)
	return list, false, err
}

func shipsFromTmux(dir string, warn io.Writer) ([]ships.Ship, error) {
	sessions, err := shipSessionsWarning(dir, warn)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	list := []ships.Ship{}
	for _, s := range sessions {
		sh := ships.FromSession(s, now)
		if ships.StandsBy(sh.Status, sh.Reason, "", sh.Crew) {
			sh.Status = ships.StatusStandingBy
		}
		list = append(list, sh)
	}
	return list, nil
}

func shipSessions(dir string) ([]sessionhost.Session, error) {
	return shipSessionsWarning(dir, io.Discard)
}

// shipOps reads the ships with the server down: from the session host where ships run on one, else from tmux.
func shipOps(dir string) (sessionhost.Ops, error) {
	if pipeHosted || sessionhost.InPipePane() {
		return crewHost(dir)
	}
	return sessionhost.Open(dir, nil), nil
}

// shipSessionsWarning is shipSessions that says which servers it could not read, when the others answered.
func shipSessionsWarning(dir string, warn io.Writer) ([]sessionhost.Session, error) {
	ops, err := shipOps(dir)
	if err != nil {
		return nil, err
	}
	sessions, err := ops.ReadSessions(context.Background())
	if !pipeHosted && errors.Is(err, sessionhost.ErrHostUnavailable) && len(sessions) == 0 {
		return nil, fmt.Errorf("tmux not found on PATH")
	}
	if err != nil && len(sessions) == 0 {
		return nil, err
	}
	warnUnread(warn, err)
	var out []sessionhost.Session
	for _, s := range sessions {
		if s.IsShip() {
			out = append(out, s)
		}
	}
	return out, nil
}

func warnUnread(w io.Writer, err error) {
	if err != nil {
		fmt.Fprintln(w, "warning: some ships may be missing:", printable(err.Error()))
	}
}

// The fields come from option text an agent can write, so none reaches the
// terminal with a control character in it.
func row(out io.Writer, fields ...string) {
	for i, f := range fields {
		fields[i] = printable(f)
	}
	fmt.Fprintln(out, strings.Join(fields, "\t"))
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return ' '
		}
		return r
	}, s)
}

func statusText(s ships.Ship) string { return exitText(s.Status, s.ExitCode, s.ExitSignal) }

func exitText(status string, code *int, signal *string) string {
	switch {
	case status != ships.StatusAnchored:
		return status
	case signal != nil:
		return "anchored (" + *signal + ")"
	case code != nil:
		return fmt.Sprintf("anchored (exit %d)", *code)
	}
	return status
}

func Ships(args []string, std IO) error {
	fs := newFlags("ships")
	port := fs.String("port", defaultPort(), "the port Admiral listens on")
	names := fs.Bool("names", false, "print display names only, one per line")
	offered := fs.String("for", "", "with --names, only the ships that resume, relaunch or dismiss can act on")
	all := fs.Bool("all", false, "with resume, every lost ship that can resume")
	var words []string
	for {
		if err := parseFlags(fs, args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		words = append(words, fs.Arg(0))
		args = fs.Args()[1:]
	}
	var verb, name string
	if len(words) > 0 {
		verb, name = words[0], strings.Join(words[1:], " ")
		if shipActs[verb] == "" || (*all && (verb != "resume" || name != "")) || (!*all && name == "") {
			return usagef("%s", usages["ships"])
		}
	} else if *all {
		return usagef("%s", usages["ships"])
	}
	if *offered != "" && (shipActs[*offered] == "" || !*names) {
		return usagef("%s", usages["ships"])
	}
	dir, err := admiralHome()
	if err != nil {
		return err
	}
	switch {
	case *all:
		return resumeAll(*port, dir, std)
	case verb != "":
		return shipAct(*port, dir, verb, name, std)
	}
	list, running, err := readShips(*port, dir, std.Err)
	if err != nil {
		return err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Session < list[j].Session })
	from := "tmux"
	if pipeHosted {
		from = "the session host"
	}
	notice := "Admiral is not running for this home; these ships are read from " + from + " directly."
	if *names {
		if !running {
			fmt.Fprintln(std.Err, notice)
		}
		for _, s := range list {
			if *offered != "" && !actsOn(*offered, s.Status) {
				continue
			}
			fmt.Fprintln(std.Out, printable(s.Name))
		}
		return nil
	}
	if !running {
		fmt.Fprintln(std.Out, notice)
	}
	fmt.Fprintln(std.Out, "NAME\tSESSION\tFLEET\tHARNESS\tSTATUS\tREPO")
	for _, s := range list {
		row(std.Out, s.Name, s.Session, s.Fleet, s.Harness, statusText(s), s.Repo)
		// Only teammates are crew boats here; subagents have no window.
		crew := append([]ships.CrewBoat(nil), s.Crew...)
		sort.Slice(crew, func(i, j int) bool { return crew[i].Name < crew[j].Name })
		for _, c := range crew {
			repo := ""
			if c.Dir != "" {
				repo = filepath.Base(c.Dir)
			}
			row(std.Out, "  "+c.Name, "", "", c.Harness, exitText(c.Status, c.ExitCode, c.ExitSignal), repo)
		}
	}
	return nil
}

// actsOn reports a status the server takes the act for.
func actsOn(verb, status string) bool {
	if verb == "dismiss" && (status == ships.StatusMoored || status == ships.StatusAnchored) {
		return true
	}
	return status == ships.StatusLost
}

// Attach tries the whole argument list as a ship first (Saltpaw II, unquoted);
// failing that the last argument is the crew boat's name, which holds no space.
func Attach(args []string, std IO) error {
	if len(args) == 0 {
		return usagef("usage: admiral attach <ship> [<crew>]")
	}
	refuse := func(name string) error {
		for _, hidden := range []string{sessionhost.Internal, sessionhost.SetupName} {
			if name == hidden {
				return fmt.Errorf("%s is Admiral's own session, not a ship", hidden)
			}
		}
		if sessionhost.IsChatSession(name) {
			return fmt.Errorf("%s is Admiral's own session, not a ship", name)
		}
		return nil
	}
	name := strings.Join(args, " ")
	if err := refuse(name); err != nil {
		return err
	}
	if computer.GOOS() == "windows" {
		return errors.New("admiral attach has no Windows form yet: ships there run in Admiral's own host. Open the ship in the dashboard")
	}
	dir, err := admiralHome()
	if err != nil {
		return err
	}
	tmux, err := sessionhost.FindTmux()
	if err != nil {
		return fmt.Errorf("tmux not found on PATH")
	}
	sessions, err := shipSessions(dir)
	if err != nil {
		return err
	}
	ship, crewName, err := attachShip(sessions, args, refuse)
	if err != nil {
		return err
	}
	// The ship's own window, never "=session": that is whichever window is current.
	where, readOnly := sessionhost.ShipTarget(ship.Name), false
	if crewName == "" {
		st := ships.FromSession(*ship, time.Now()).Status
		readOnly = !ships.IsLive(st)
	} else {
		var boat *sessionhost.Crew
		for i, c := range ship.Crew {
			if c.Name == crewName {
				boat = &ship.Crew[i]
			}
		}
		if boat == nil {
			return fmt.Errorf("no crew boat called %q on ship %q (admiral ships lists them)", crewName, ship.Options["name"])
		}
		// The crew boat's own status decides, not the ship's.
		readOnly = boat.State == sessionhost.CrewAnchored
		where = sessionhost.CrewTarget(ship.Name, boat.WindowID)
	}
	fmt.Fprintln(std.Out, "Ctrl-b d to detach")
	return sessionhost.ExecAttach(tmux, ship.Socket, where, readOnly)
}

// attachShip is the ship, and the crew boat when one is named, that attach's arguments mean among sessions.
// A ship name on two tmux servers is refused: attaching to either would be a guess.
func attachShip(sessions []sessionhost.Session, args []string, refuse func(name string) error) (*sessionhost.Session, string, error) {
	name := strings.Join(args, " ")
	find := func(name string) *sessionhost.Session {
		for i, s := range sessions {
			if s.Name == name || s.Options["name"] == name {
				return &sessions[i]
			}
		}
		return nil
	}
	ship, crewName := find(name), ""
	if ship == nil && len(args) > 1 {
		shipName := strings.Join(args[:len(args)-1], " ")
		if err := refuse(shipName); err != nil {
			return nil, "", err
		}
		if ship = find(shipName); ship != nil {
			crewName = args[len(args)-1]
		}
	}
	if ship == nil {
		return nil, "", fmt.Errorf("no ship called %q (admiral ships lists them)", name)
	}
	if _, err := sessionhost.SocketOfShip(sessions, ship.Name); err != nil {
		return nil, "", err
	}
	return ship, crewName, nil
}

func Completion(args []string, std IO) error {
	if len(args) != 1 {
		return usagef("usage: admiral completion zsh|bash")
	}
	switch args[0] {
	case "zsh":
		_, _ = io.WriteString(std.Out, zshCompletion)
	case "bash":
		_, _ = io.WriteString(std.Out, bashCompletion)
	default:
		return usagef("completion: want zsh or bash, got %q", args[0])
	}
	return nil
}

// The ship names may hold spaces ("Saltpaw II"), so each is quoted for the shell.
const zshCompletion = `#compdef admiral
# Put this on your fpath, or run: source <(admiral completion zsh)
_admiral() {
  local -a commands ship_names
  commands=(setup fleet config ships attach completion)
  if (( CURRENT == 2 )); then
    compadd -a commands
  elif [[ ${words[2]} == ships ]] && (( CURRENT == 3 )); then
    compadd resume relaunch dismiss
  elif [[ ${words[2]} == attach ]]; then
    ship_names=("${(@f)$(admiral ships --names 2>/dev/null)}")
    compadd -Q -- ${(q)ship_names}
  elif [[ ${words[2]} == ships && ${words[3]} == (resume|relaunch|dismiss) ]]; then
    ship_names=("${(@f)$(admiral ships --names --for ${words[3]} 2>/dev/null)}")
    compadd -Q -- ${(q)ship_names}
  fi
}
compdef _admiral admiral
`

const bashCompletion = `# Run: source <(admiral completion bash)
_admiral() {
  local cur=${COMP_WORDS[COMP_CWORD]}
  if [ "$COMP_CWORD" -eq 1 ]; then
    COMPREPLY=($(compgen -W "setup fleet config ships attach completion" -- "$cur"))
  elif [ "${COMP_WORDS[1]}" = ships ] && [ "$COMP_CWORD" -eq 2 ]; then
    COMPREPLY=($(compgen -W "resume relaunch dismiss" -- "$cur"))
  elif [[ ${COMP_WORDS[1]} == attach || "${COMP_WORDS[1]} ${COMP_WORDS[2]}" =~ ^ships\ (resume|relaunch|dismiss)$ ]]; then
    local IFS=$'\n' name
    local -a of=()
    [ "${COMP_WORDS[1]}" = ships ] && of=(--for "${COMP_WORDS[2]}")
    COMPREPLY=()
    for name in $(admiral ships --names ${of[@]+"${of[@]}"} 2>/dev/null); do
      case "$name" in "$cur"*) COMPREPLY+=("$(printf '%q' "$name")");; esac
    done
  fi
}
complete -F _admiral admiral
`
