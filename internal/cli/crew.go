package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/hostpipe"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/keymap"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/pathid"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
	"github.com/jbuffin/admiral/internal/ships"
)

const (
	crewExitTaken    = 5 // the crew name is in use in this ship
	crewExitAnchored = 4 // send to a crew boat whose process ended
)

// codexEnterPause is how long send waits between the paste and Enter on Codex,
// which drops an Enter that arrives with the paste (research: crew-boats).
const codexEnterPause = 300 * time.Millisecond

// pipeHosted is true where ships run on a session host; a var so a test can take that path.
var pipeHosted = runtime.GOOS == "windows"

// Crew talks to the ship's session host directly and needs no Admiral server; close asks a running one first.
func Crew(args []string, std IO) error {
	if len(args) == 0 {
		return usagef("%s", Usage("crew"))
	}
	switch args[0] {
	case "launch":
		return crewLaunch(args[1:], std)
	case "send":
		return crewSend(args[1:], std)
	case "list":
		return crewList(args[1:], std)
	case "close":
		return crewClose(args[1:], std)
	}
	return usagef("%s", Usage("crew"))
}

type crewShip struct {
	session string
	tmux    string
	sock    string
	ops     sessionhost.Ops
	l       *launcher.Launcher
}

// boats is the crew of the ship.
func (c *crewShip) boats() ([]sessionhost.Crew, error) {
	if !c.l.Pipe {
		return sessionhost.ReadCrew(c.tmux, c.sock, c.session)
	}
	s, err := c.ops.ReadSession(context.Background(), c.session)
	return s.Crew, err
}

// server names what a failed call reached.
func (c *crewShip) server() string {
	if c.l.Pipe {
		return "the session host"
	}
	return "tmux"
}

// crewHost reaches the session host of the pane this runs in, else the home's at dir.
func crewHost(dir string) (sessionhost.Ops, error) {
	open := func(pipe string) (sessionhost.Ops, error) {
		return sessionhost.NewPipeHost(func(ctx context.Context) (net.Conn, error) {
			ctx, cancel := hostBound(ctx, hostConnect)
			defer cancel()
			return dialPipe(ctx, pipe)
		}, Version)
	}
	if sessionhost.InPipePane() {
		ops, _, err := sessionhost.OpenFromEnv(func(pipe string) (sessionhost.Ops, error) {
			if err := ownHome(pipe); err != nil {
				return nil, err
			}
			return open(pipe)
		})
		return ops, err
	}
	return open(hostpipe.PipeName(dir))
}

// ownHome refuses a pane whose config would come from another home than the one whose host holds it.
func ownHome(pipe string) error {
	// A pane started before its host set this may have none, or one spelled from another folder.
	dir := os.Getenv("ADMIRAL_HOME")
	if !filepath.IsAbs(dir) {
		return nil
	}
	if _, err := pathid.Resolve(dir); err != nil {
		return nil
	}
	if hostpipe.PipeName(dir) != pipe {
		return fmt.Errorf("ADMIRAL_HOME is %s, but this pane runs on another home's session host; set it to the home of the server that started the pane", dir)
	}
	return nil
}

// crewTarget finds the home as the guard does: ADMIRAL_HOME, or the one
// ADMIRAL_REPORT lies in.
func crewTarget(ship string) (*crewShip, error) { return crewTargetWarning(ship, io.Discard) }

func crewTargetWarning(ship string, warn io.Writer) (*crewShip, error) {
	env := os.Getenv("ADMIRAL_SHIP")
	if ship == "" && env == "" {
		return nil, usagef("not inside an Admiral ship (ADMIRAL_SHIP is not set); pass --ship <name> to name one")
	}
	if os.Getenv("ADMIRAL_HOME") == "" {
		if report := os.Getenv("ADMIRAL_REPORT"); report != "" {
			_ = os.Setenv("ADMIRAL_HOME", filepath.Dir(filepath.Dir(report)))
		}
	}
	dir, err := home.Resolve()
	if err != nil {
		return nil, err
	}
	pipe := pipeHosted || sessionhost.InPipePane()
	var host sessionhost.Ops
	var tmux string
	sock := filepath.Join(dir, "tmux.sock")
	if pipe {
		host, err = crewHost(dir)
		sock = pipeproto.Socket
	} else {
		// The pane's own tmux, which a new boat's pane then carries.
		host, tmux, err = sessionhost.OpenHomeFromEnv(dir)
	}
	if err != nil {
		return nil, err
	}
	session := env
	// The ship's own server holds its crew: the home's station socket, or a Fleet tmux server.
	sessions, rerr := host.ReadSessions(context.Background())
	if lerr := launcher.OutdatedRefusal(rerr); lerr != nil {
		return nil, lerr
	}
	if len(sessions) > 0 {
		warnUnread(warn, rerr)
	}
	if ship != "" {
		session = ""
		if rerr != nil && len(sessions) == 0 {
			return nil, rerr
		}
		for _, s := range sessions {
			if s.IsShip() && (s.Name == ship || s.Options["name"] == ship) {
				session = s.Name
				break
			}
		}
		if session == "" {
			return nil, fmt.Errorf("no ship called %q (admiral ships lists them)", ship)
		}
		// An autopilot ship must not reach the crew of another ship, whose guard
		// rules and credentials differ. With no ADMIRAL_SHIP (a crew boat's) it
		// reaches none by --ship: fail closed.
		if (os.Getenv("ADMIRAL_AUTOPILOT") == "1" || os.Getenv(launcher.ScoutEnv) != "") && session != env {
			return nil, fmt.Errorf("an autopilot ship cannot reach crew of another ship (--ship %s is not this ship)", ship)
		}
	}
	if found, err := sessionhost.SocketOfShip(sessions, session); err == nil {
		sock = found
	} else if ship != "" || len(sessions) > 0 {
		return nil, err
	}
	// The one server, whose pane ids are tmux's own, as ReadCrew spells them.
	ops := host
	if !pipe {
		ops = sessionhost.OpenAt(tmux, sock)
	}
	l := &launcher.Launcher{Tmux: tmux, Pipe: pipe, Socket: sock, Home: dir, Ops: ops,
		AutopilotGate: func(fleet config.Fleet, harness string) error {
			return autopilotgate.Check(dir, fleet, harness)
		},
		ScoutGate: func(fleet config.Fleet, harness string) error {
			return autopilotgate.CheckScout(dir, fleet, harness)
		}}
	if l.Config, err = crewConfig(); err != nil {
		return nil, err
	}
	return &crewShip{session: session, tmux: tmux, sock: sock, ops: ops, l: l}, nil
}

func crewConfig() (func() *config.Config, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	return func() *config.Config { return cfg }, nil
}

func (c *crewShip) find(name string) (sessionhost.Crew, error) {
	boats, err := c.boats()
	if err != nil {
		return sessionhost.Crew{}, fmt.Errorf("could not read the crew of %s: %w", c.session, err)
	}
	for _, b := range boats {
		if b.Name == name {
			return b, nil
		}
	}
	return sessionhost.Crew{}, fmt.Errorf("no crew boat called %q in %s (admiral crew list shows them)", name, c.session)
}

func crewLaunch(args []string, std IO) error {
	var prompt []string
	var hasPrompt bool
	for i, a := range args {
		if a == "--" {
			args, prompt, hasPrompt = args[:i], args[i+1:], true
			break
		}
	}
	fs := newFlags("crew launch")
	name := fs.String("name", "", "the crew boat's name (default: the member's)")
	dir := fs.String("dir", "", "the directory it works in")
	harness := fs.String("harness", "", "the harness (default: the ship's)")
	ship := fs.String("ship", "", "the ship (default: the one this runs in)")
	role := fs.String("role", "", "the crew boat's role, lowercase letters, digits and - (default: the member's)")
	member := fs.String("member", "", "launch as this crew member: its harness, model, instructions and notes")
	var extra list
	fs.Var(&extra, "arg", "an argument for the harness, repeatable")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *role != "" && !sessionhost.CrewName.MatchString(*role) {
		return usagef("crew launch: --role %q must be lowercase letters, digits and -", *role)
	}
	if *name == "" {
		*name = *member
	}
	if fs.NArg() > 0 || *name == "" || *dir == "" || !hasPrompt || len(prompt) == 0 {
		return usagef("%s", Usage("crew"))
	}
	c, err := crewTargetWarning(*ship, std.Err)
	if err != nil {
		return err
	}
	c.l.Warn = func(msg string) { fmt.Fprintln(std.Err, "warning: "+msg) }
	err = c.l.LaunchCrew(launcher.CrewRequest{Session: c.session, Name: *name, Harness: *harness, Dir: *dir, Prompt: strings.Join(prompt, " "), Args: extra, Role: *role, Member: *member, Autopilot: os.Getenv("ADMIRAL_AUTOPILOT") == "1", Scout: os.Getenv(launcher.ScoutEnv) != ""})
	if errors.Is(err, launcher.ErrCrewNameTaken) {
		return &ExitError{Code: crewExitTaken, Msg: err.Error()}
	}
	if perr := publishBoatRefusal(c.l.Home, err); perr != nil {
		// The refusal stands whether or not the item lands.
		c.l.Warn("could not post the risk acceptance item: " + perr.Error())
	}
	return err
}

// publishBoatRefusal posts the Inbox item that offers Accept for a boat refused for a missing acceptance.
// The refused boat is not held, so accepting launches nothing.
func publishBoatRefusal(home string, err error) error {
	r := inbox.RiskUnaccepted{What: "a crew boat", At: time.Now()}
	var gate *autopilotgate.AcceptanceRefusal
	var scout *autopilotgate.ScoutRefusal
	var said error
	switch {
	case errors.As(err, &gate):
		r.Fleet, r.Harness, r.Platform, said = gate.Fleet, gate.Harness, gate.Platform, gate
	case errors.As(err, &scout) && scout.MissingAcceptance():
		r.Fleet, r.Harness, r.Platform, said = scout.Fleet, scout.Harness, scout.Platform, scout
	default:
		return nil
	}
	_, perr := inbox.PublishRiskUnaccepted(home, r, said.Error()+". Accepting doesn't launch the refused boat again.")
	return perr
}

// parseInterleaved accepts flags after the positionals (`crew send <name> --ship x`).
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var rest []string
	for len(args) > 0 {
		if err := parseFlags(fs, args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			break
		}
		rest, args = append(rest, fs.Arg(0)), fs.Args()[1:]
	}
	return rest, nil
}

func crewSend(args []string, std IO) error {
	fs := newFlags("crew send")
	ship := fs.String("ship", "", "the ship (default: the one this runs in)")
	rest, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 || len(rest) > 2 {
		return usagef("%s", Usage("crew"))
	}
	c, err := crewTargetWarning(*ship, std.Err)
	if err != nil {
		return err
	}
	boat, err := c.find(rest[0])
	if err != nil {
		return err
	}
	if boat.State == sessionhost.CrewAnchored {
		return &ExitError{Code: crewExitAnchored, Msg: fmt.Sprintf("crew boat %q is anchored, so it cannot take text", boat.Name)}
	}
	var text string
	if len(rest) == 2 {
		text = rest[1]
	} else {
		b, err := io.ReadAll(std.In)
		if err != nil {
			return err
		}
		text = strings.TrimRight(string(b), "\r\n")
	}
	if text == "" {
		return usagef("crew send: no text")
	}
	if i := strings.IndexFunc(text, func(r rune) bool { return (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f }); i >= 0 {
		return fmt.Errorf("the text holds a control character (byte %d); only newline and tab are sent", i)
	}
	return c.submit(boat, text)
}

func (c *crewShip) submit(boat sessionhost.Crew, text string) error {
	ctx := context.Background()
	ops := c.ops
	pane := sessionhost.PaneID(boat.PaneID)
	if boat.Harness == "copilot" {
		// No server here to ask about open prompts, so the screen alone says.
		typed, err := ships.TypeIntoCopilot(ctx, ops, pane, text, true, func(ctx context.Context) (string, bool) {
			screen, err := ops.Capture(ctx, pane)
			if err != nil {
				return "", false
			}
			return screen, true
		})
		if err != nil && !typed && !errors.Is(err, keymap.ErrHeld) {
			return fmt.Errorf("%s could not paste into %s: %s", c.server(), boat.Name, tmuxSaid(err))
		}
		return err
	}
	if err := ops.Paste(ctx, pane, text, false); err != nil {
		said := tmuxSaid(err)
		if errors.Is(err, sessionhost.ErrTextNotLoaded) {
			return fmt.Errorf("%s could not load the text: %s", c.server(), said)
		}
		return fmt.Errorf("%s could not paste into %s: %s", c.server(), boat.Name, said)
	}
	if boat.Harness == "codex" {
		time.Sleep(codexEnterPause)
	}
	if err := ops.SendKey(ctx, pane, sessionhost.KeyEnter); err != nil {
		return fmt.Errorf("%s could not press Enter in %s: %s", c.server(), boat.Name, tmuxSaid(err))
	}
	return nil
}

// tmuxSaid is tmux's own words for a failed call, without the command and exit status.
func tmuxSaid(err error) string {
	var failed *sessionhost.CallError
	if errors.As(err, &failed) {
		return strings.TrimSpace(failed.Output)
	}
	return err.Error()
}

type crewRow struct {
	Name         string  `json:"name"`
	Harness      string  `json:"harness"`
	Dir          string  `json:"dir"`
	State        string  `json:"state"`
	Launched     string  `json:"launched"`
	LastActivity *string `json:"last_activity"`
	Role         *string `json:"role"`
	Access       string  `json:"access"`
	Transcript   *string `json:"transcript"`
}

func crewList(args []string, std IO) error {
	fs := newFlags("crew list")
	asJSON := fs.Bool("json", false, "print JSON")
	ship := fs.String("ship", "", "the ship (default: the one this runs in)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return usagef("%s", Usage("crew"))
	}
	c, err := crewTargetWarning(*ship, std.Err)
	if err != nil {
		return err
	}
	boats, err := c.boats()
	if err != nil {
		return fmt.Errorf("could not read the crew of %s: %w", c.session, err)
	}
	rows := make([]crewRow, 0, len(boats))
	for _, b := range boats {
		r := crewRow{Name: b.Name, Harness: b.Harness, Dir: b.Dir, State: crewState(b), Launched: b.Launched, Access: b.Access}
		if b.Role != "" {
			role := b.Role
			r.Role = &role
		}
		if b.Transcript != "" {
			tr := b.Transcript
			r.Transcript = &tr
		}
		if !b.LastActivity.IsZero() {
			t := b.LastActivity.UTC().Format(time.RFC3339)
			r.LastActivity = &t
		}
		rows = append(rows, r)
	}
	if *asJSON {
		return json.NewEncoder(std.Out).Encode(rows)
	}
	fmt.Fprintln(std.Out, "NAME\tHARNESS\tSTATE\tDIR")
	for _, r := range rows {
		fmt.Fprintf(std.Out, "%s\t%s\t%s\t%s\n", r.Name, r.Harness, r.State, r.Dir)
	}
	return nil
}

func crewClose(args []string, std IO) error {
	fs := newFlags("crew close")
	ship := fs.String("ship", "", "the ship (default: the one this runs in)")
	rest, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usagef("%s", Usage("crew"))
	}
	c, err := crewTargetWarning(*ship, std.Err)
	if err != nil {
		return err
	}
	boat, err := c.find(rest[0])
	if err != nil {
		return err
	}
	// A running Admiral stops pushing the boat's conversation only when it does the close itself.
	base, _, err := serverFor(defaultPort(), c.l.Home)
	if err == nil {
		_, err = sendJSON("POST", base, "/api/ships/"+url.PathEscape(c.session)+"/crew/"+url.PathEscape(boat.Name)+"/close", nil)
		return err
	}
	if errors.Is(err, errRefused) {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.l.CloseCrew(ctx, boat); err != nil {
		return fmt.Errorf("%s could not close %s: %s", c.server(), boat.Name, err)
	}
	return nil
}

func crewState(b sessionhost.Crew) string {
	st, _ := ships.CrewStatus(b, time.Now())
	return st
}
