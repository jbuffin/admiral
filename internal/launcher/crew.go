package launcher

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conpty"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

var ErrCrewNameTaken = errors.New("crew name taken")

// Harness is the ship's own when empty.
type CrewRequest struct {
	Session string
	Name    string
	Harness string
	Dir     string
	Prompt  string
	Args    []string // pass-through harness args (--arg), after the hook flags and before the prompt
	Role    string   // optional @admiral-role; the caller has checked its shape
	Member  string   // launch as this crew member: its harness lock, model, instructions and notes
	// Autopilot is a caller with ADMIRAL_AUTOPILOT=1: only a harness whose guard probe
	// passed in the fleet launches, and Args must fit the autopilot args allowlist.
	Autopilot bool
	// Scout is a caller with ADMIRAL_SCOUT set: only a harness whose scout guard is proven launches.
	Scout bool
}

// A teammate writes neither the ship's report nor its inbox, so it gets none of these.
var shipEnvNames = []string{"ADMIRAL_SHIP", "ADMIRAL_REPORT", "ADMIRAL_FINDINGS", "ADMIRAL_CONTEXT", "ADMIRAL_INBOX"}

// boatKeeps are the variables a crew boat keeps from its ship, whatever the docks set.
var boatKeeps = []string{"PATH", "ADMIRAL_CREW_DIR", "ADMIRAL_MISSIONS_DIR", "ADMIRAL_RUN_CREW", SearchRootsEnv, CloneRootEnv, ScoutEnv}

// LaunchCrew keeps the ship as the current and first window. Unlike Launch, it never touches
// the ship's report or inbox, and the directory is any existing one.
func (l *Launcher) LaunchCrew(req CrewRequest) error {
	if !l.HasHost() {
		return l.NoHost("crew cannot be launched")
	}
	if !sessionhost.CrewName.MatchString(req.Name) {
		return fmt.Errorf("crew name %q must be lowercase letters, digits and -", req.Name)
	}
	if req.Role != "" && !sessionhost.CrewName.MatchString(req.Role) {
		return fmt.Errorf("crew role %q must be lowercase letters, digits and -", req.Role)
	}
	st, err := os.Stat(req.Dir)
	switch {
	case err != nil:
		return fmt.Errorf("directory %s not found", req.Dir)
	case !st.IsDir():
		return fmt.Errorf("%s is not a directory", req.Dir)
	case hasControl(req.Dir):
		return errors.New("directory contains a control character")
	}
	dir, err := filepath.Abs(req.Dir)
	if err != nil {
		return err
	}
	ctx := context.Background()
	ops := l.Ops
	shipOpt := func(name string) (string, error) {
		v, err := ops.ReadSessionOption(ctx, req.Session, name)
		if err != nil {
			// Nothing was asked of an outdated host, so the ship may well be there.
			if lerr := OutdatedRefusal(err); lerr != nil {
				return "", lerr
			}
			return "", fmt.Errorf("no ship session %s: %w", req.Session, err)
		}
		return v, nil
	}
	fleetKey, err := shipOpt("fleet")
	if err != nil {
		return err
	}
	shipHarness, err := shipOpt("harness")
	if err != nil {
		return err
	}
	fleet, ok := l.Config().Fleet(fleetKey)
	if !ok {
		return fmt.Errorf("fleet %q of the ship not found", fleetKey)
	}
	explicit := req.Harness
	if req.Harness == "" {
		req.Harness = shipHarness
	}
	if req.Member != "" {
		home, err := filepath.Abs(l.Home)
		if err != nil {
			return err
		}
		runDir, _ := RunCrewDir(home, req.Session)
		got, lerr := l.resolveMember(memberAsk{Name: req.Member, Fleet: fleet, Explicit: explicit, Default: shipHarness,
			Dir: dir, RunDir: runDir, Prompt: req.Prompt, Args: req.Args})
		if lerr != nil {
			return lerr
		}
		req.Harness, req.Prompt = got.Harness, got.Prompt
		req.Args = append(req.Args, got.ModelArgs...)
		if req.Role == "" {
			req.Role = got.Role
		}
		l.warn(got.Warnings)
	}
	dock, ok := fleet.Harness(req.Harness)
	if !ok {
		return fmt.Errorf("fleet %s has no %s dock", fleet.Name, req.Harness)
	}
	if _, known := l.hookFlags(req.Harness); !known {
		return fmt.Errorf("unknown harness %q", req.Harness)
	}
	// The ship's checkout names the repo, not the boat's directory, which may be its worktree.
	shipDir, err := shipOpt("dir")
	if err != nil {
		return err
	}
	bash, err := dock.GitBash(l.hostOS(), l.isFile)
	if err != nil {
		return err
	}
	flags := l.ruledFlags(fleet, req.Harness, shipDir)
	if err := RefuseHookArgs(req.Harness, req.Args); err != nil {
		return err
	}
	if err := refuseCopilotServer(l.hostOS(), req.Harness, dock.Args, req.Args); err != nil {
		return err
	}
	// The session's own mark decides, not the caller's environment, which a shell can change in too many ways.
	sessionScout, err := shipOpt("scout")
	if err != nil {
		return err
	}
	var scoutDir string
	if sessionScout != "" {
		req.Scout, req.Autopilot = true, true
		recorded, err := shipOpt("dir")
		if err != nil {
			return err
		}
		if scoutDir, err = resolveScoutDir(recorded); err != nil {
			return fmt.Errorf("the scout's checkout cannot be resolved: %w", err)
		}
	}
	if req.Scout {
		if l.ScoutGate == nil {
			return errors.New("a scout cannot launch crew: no scout gate is configured")
		}
		if err := l.ScoutGate(fleet, req.Harness); err != nil {
			return crewRefusal("a caller with ADMIRAL_SCOUT set can launch only on a harness whose scout guard is proven", err)
		}
	}
	if req.Autopilot {
		if err := l.autopilotGate(fleet, req.Harness); err != nil {
			return crewRefusal("a caller with ADMIRAL_AUTOPILOT=1 can launch only on a harness whose guard and advisor are proven", err)
		}
		if err := AutopilotArgs(ArgsContextFor(l.Home, l.Config().Fleets, fleet, req.Harness), req.Harness, dock.Args, req.Args); err != nil {
			return err
		}
	}
	exe, found := dock.Resolve()
	if !found {
		return errors.New(dock.NotStarted(fmt.Sprintf("%s executable %s not found for fleet %s", req.Harness, dock.Executable, fleet.Name)))
	}
	if req.Harness == "codex" {
		if err := codexDockRefusal(fleet, dock); err != nil {
			return err
		}
		profile, _ := userProfile()
		if err := codexProfileRefusal(l.hostOS(), profile, dir, slices.Concat(dock.Args, req.Args)); err != nil {
			return err
		}
	}
	// Read from the boat's own flags, never Admiral's, and before Codex is wrapped.
	actx := ArgsContextFor(l.Home, l.Config().Fleets, fleet, req.Harness)
	actx.GOOS = l.hostOS()
	access := CrewAccess(actx, req.Harness, dir, dock.Args, req.Args)
	// Redacted apart, as Admiral's flags keep a dock's last flag from taking the caller's args.
	launchArgs := boatFlags(RedactLaunchArgs(req.Harness, dock.Args), RedactLaunchArgs(req.Harness, req.Args))
	if !l.Pipe && !sessionhost.LaunchArgsFit(launchArgs) {
		return errors.New("the launch flags, from the dock's args and --arg, are too long to record on the crew boat")
	}
	argv := append(append([]string{exe}, dock.Args...), flags...)
	argv = append(argv, req.Args...)
	// What the session holds that this boat must not have: the ship's own
	// variables, and the keys the ship's dock sets that this dock doesn't. env -u
	// clears them for this process without touching the ship's session.
	clear := append([]string(nil), shipEnvNames...)
	if shipDock, ok := fleet.Harness(shipHarness); ok {
		for k := range shipDock.Env {
			if !childenv.Has(dock.Env, k) && !childenv.Listed(boatKeeps, k) && !childenv.Listed(clear, k) {
				clear = append(clear, k)
			}
		}
	}
	sort.Strings(clear)

	var paneOpts [][2]string
	if req.Harness == "copilot" {
		// A Request of the boat's own harness and args, so a ship's rules decide what Admiral adds.
		own := Request{Harness: req.Harness, Dir: dir, ExtraArgs: req.Args}
		boat, err := copilotBoatDock(ctx, ops, req.Session, dock, clear, l.hostOS())
		if err != nil {
			return err
		}
		sessionFlags, opts, lerr := anchorLaunch(own, boat, time.Now())
		if lerr != nil {
			return lerr
		}
		argv = append(argv, sessionFlags...)
		if len(sessionFlags) > 0 {
			argv = append(argv, uiServerLaunchFlags(own, dock, exe, l.hostOS())...)
		}
		paneOpts = opts
		if req.Prompt != "" {
			argv = append(argv, "--interactive="+req.Prompt)
		}
	} else {
		argv = appendPrompt(argv, req.Prompt, true)
	}
	if req.Harness == "codex" {
		wrapped, opt, err := l.wrapCodex(argv)
		if err != nil {
			return err
		}
		argv, paneOpts = wrapped, [][2]string{opt}
	}

	// The window inherits the ship's session environment, so -e carries only what
	// this dock sets itself; the caller's own environment (the ship harness's tool
	// shell, or another fleet's credentials under --ship) never goes in. PATH
	// is the spawning client's, built as a ship's is.
	env := map[string]string{}
	for k, v := range dock.Env {
		env[k] = v
	}
	// The ship's own variables and Admiral's, which only the session sets, so a
	// crew boat of an autopilot ship stays under `admiral guard`.
	childenv.Delete(env, append([]string{"ADMIRAL_AUTOPILOT", "ADMIRAL_LOW_STAKES", "ADMIRAL_AUTO_MERGE", "ADMIRAL_PROBE_NONCE", "ADMIRAL_PROBE_DIR", ScoutEnv}, shipEnvNames...)...)
	// The ship's session holds the fleet's crew and missions directories and its run layer, which the boat keeps.
	childenv.Delete(env, "ADMIRAL_CREW_DIR", "ADMIRAL_MISSIONS_DIR", "ADMIRAL_RUN_CREW", SearchRootsEnv, CloneRootEnv)
	if sessionScout != "" {
		// Passed with -e so a `tmux set-environment -u` on the session cannot strip them.
		env[ScoutEnv], env["ADMIRAL_AUTOPILOT"], env["ADMIRAL_LOW_STAKES"] = scoutDir, "1", "advisor"
	}
	if bash != "" {
		env[config.GitBashEnv] = bash
	}
	// StartPane takes the spawning client's PATH from the env, so the boat's hooks find what a ship's do first.
	env["PATH"] = l.shipEnv(dock)["PATH"]
	// A session host unsets them itself; tmux cannot, so env(1) does.
	command, unset := argv, clear
	if l.Pipe {
		if n, over := l.pipeLine(command); over {
			return fmt.Errorf("the prompt is too long to launch: its command line is %d characters and Windows takes at most %d", n, conpty.MaxLine)
		}
	} else {
		command, unset = []string{"env"}, nil
		for _, k := range clear {
			command = append(command, "-u", k)
		}
		command = append(command, argv...)
		if n := sessionhost.CommandSize(command); n > sessionhost.MaxMessage {
			return fmt.Errorf("the prompt is too long to launch: its command line is %d bytes and tmux carries at most %d", n, sessionhost.MaxMessage)
		}
	}

	mu := l.crewLock()
	mu.Lock()
	defer mu.Unlock()
	ship, err := ops.ReadSession(ctx, req.Session)
	if err != nil {
		return fmt.Errorf("could not list the windows of %s: %w", req.Session, err)
	}
	if slices.Contains(ship.ClashedCrew, req.Name) || slices.ContainsFunc(ship.Crew, func(c sessionhost.Crew) bool { return c.Name == req.Name }) {
		return fmt.Errorf("%w: %q is already a crew boat of this ship", ErrCrewNameTaken, req.Name)
	}
	_, err = ops.StartPane(ctx, req.Session, sessionhost.PaneSpec{Name: req.Name, Harness: req.Harness, Dir: dir,
		Role: req.Role, Access: access, LaunchArgs: launchArgs, Env: env, Unset: unset, Command: command, PaneOptions: paneOpts})
	return err
}

// copilotBoatDock is dock with the Copilot home the boat's window will have: a launch runs in the
// caller's process, whose environment the boat never gets.
func copilotBoatDock(ctx context.Context, ops sessionhost.Ops, session string, dock config.Harness, cleared []string, goos string) (config.Harness, error) {
	env := map[string]string{}
	maps.Copy(env, dock.Env)
	for _, k := range []string{"HOME", "COPILOT_HOME"} {
		if childenv.Has(env, k) || childenv.Listed(cleared, k) {
			continue
		}
		v, err := ops.ReadSessionEnv(ctx, session, k)
		if err != nil {
			return dock, err
		}
		env[k] = v
	}
	// Windows names the home in USERPROFILE and leaves HOME unset, and Copilot reads it there over a session's HOME.
	if !childenv.Has(dock.Env, "HOME") {
		home, _ := childenv.Get(env, "HOME")
		own, _ := childenv.Get(dock.Env, "USERPROFILE")
		switch {
		case goos == "windows" && own != "":
			childenv.Set(env, "HOME", own)
		case home == "" && own == "" && !childenv.Listed(cleared, "USERPROFILE"):
			profile, err := ops.ReadSessionEnv(ctx, session, "USERPROFILE")
			if err != nil {
				return dock, err
			}
			if profile != "" {
				childenv.Set(env, "HOME", profile)
			}
		}
	}
	// config.IdentityDir takes an empty value from what a child of this process starts with.
	if dir, _ := childenv.Get(env, "COPILOT_HOME"); dir == "" {
		childenv.Set(env, "COPILOT_HOME", "~/.copilot")
	}
	dock.Env = env
	return dock, nil
}

// crewRefusal tells a lead refused for a missing acceptance to stop, and any other what the gate asks of it.
func crewRefusal(asks string, err error) error {
	// The gate package imports this one, so its refusal is told apart by method.
	var missing interface{ MissingAcceptance() bool }
	if errors.As(err, &missing) && missing.MissingAcceptance() {
		return fmt.Errorf("%w. Stop your run and say why; don't relaunch on another harness or without autopilot", err)
	}
	return fmt.Errorf("%s: %w", asks, err)
}

// CloseCrew keeps the boat's transcript paths on its ship's session before the window goes, so the ship's
// exit still counts what the boat used. Keeping them is best effort: a failure never keeps the boat open.
func (l *Launcher) CloseCrew(ctx context.Context, boat sessionhost.Crew) error {
	ops := l.Ops
	mu := l.crewLock()
	mu.Lock()
	defer mu.Unlock()
	var paths []string
	if boat.Harness == "codex" && boat.PaneID != "" {
		if raw, err := ops.ReadOption(ctx, sessionhost.PaneTarget(sessionhost.PaneID(boat.PaneID)), "rollouts"); err == nil {
			paths = sessionhost.ParseRollouts(raw)
		}
	}
	if sessionhost.RolloutPathOK(boat.Transcript) && !slices.Contains(paths, boat.Transcript) {
		paths = append(paths, boat.Transcript)
	}
	var add []sessionhost.ClosedBoat
	for _, p := range paths {
		add = append(add, sessionhost.ClosedBoat{Name: boat.Name, Harness: boat.Harness, Path: p})
	}
	if len(add) > 0 && boat.Session != "" {
		// The boat's pane id names its ship's server, so a lost server elsewhere does not refuse the write.
		ship := sessionhost.Target{Session: boat.Session, Socket: sessionhost.PaneSocket(boat.PaneID)}
		if cur, err := ops.ReadOption(ctx, ship, sessionhost.OptClosedCrew); err == nil {
			_ = ops.SetOptions(ctx, ship, []sessionhost.Option{{Name: sessionhost.OptClosedCrew, Value: sessionhost.AppendClosed(cur, add)}})
		}
	}
	if boat.PaneID == "" {
		return fmt.Errorf("%w: the boat has no pane id", sessionhost.ErrPaneGone)
	}
	return ops.KillPane(ctx, sessionhost.PaneID(boat.PaneID))
}

// autopilotGate refuses when no gate is set: autopilot is never allowed unchecked.
func (l *Launcher) autopilotGate(fleet config.Fleet, harness string) error {
	if l.AutopilotGate == nil {
		return errors.New("no autopilot gate is configured")
	}
	return l.AutopilotGate(fleet, harness)
}

// On is a copy of the launcher that reaches the server on socket, so a crew window opens and closes
// on its ship's own server. It shares the original's locks and held names, and starts no server.
func (l *Launcher) On(socket string) *Launcher {
	return &Launcher{Tmux: l.Tmux, Pipe: l.Pipe, Unavailable: l.Unavailable, LineLength: l.LineLength, Socket: socket, Home: l.Home, Port: l.Port, Build: l.Build, Ops: l.Ops,
		BeforeChat: l.BeforeChat, Config: l.Config, Kept: l.Kept, Elsewhere: l.Elsewhere,
		AutopilotGate: l.AutopilotGate, ScoutGate: l.ScoutGate, Warn: l.Warn, Guidance: l.Guidance,
		Checkouts: l.Checkouts, Worktrees: l.Worktrees, Fleets: l.Fleets, EnsureTimeout: l.EnsureTimeout, GOOS: l.GOOS, shared: l.state()}
}
