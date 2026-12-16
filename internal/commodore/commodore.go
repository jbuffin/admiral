// Package commodore knows which Commodore a dock has and installs or updates it as a harness plugin.
package commodore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	toml "github.com/pelletier/go-toml/v2"

	"github.com/jbuffin/admiral/internal/childproc"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/skillindex"
)

// MinVersion is the oldest Commodore this Admiral needs.
const MinVersion = "3.5.0"

const (
	marketplaceRepo = "jbuffin/skills"
	marketplaceName = "jbuffinskills"
	pluginKey       = "jasonbuffin@jbuffinskills"
)

// InstallTimeout is how long one install or update may run; a Runner with no timeout fails every command at once.
const InstallTimeout = 5 * time.Minute

// The values of State.State.
const (
	StateMissing        = "missing"
	StateOK             = "ok"
	StateOutdated       = "outdated"
	StateUnknownVersion = "unknown-version"
	// StateUpdateAvailable is a plugin that is new enough and behind the latest version.
	StateUpdateAvailable = "update-available"
)

// ErrAutoUpdate wraps the failure to turn on auto-update after an install that otherwise worked.
var ErrAutoUpdate = errors.New("could not turn on auto-update")

// The values of RunError.Code: which way a run failed.
const (
	FailUnsupported  = "unsupported-harness" // the harness has no plugin commands Admiral knows
	FailNoExecutable = "no-executable"       // the dock's executable is not on this machine
	FailTimedOut     = "timed-out"           // a command ran past the Runner's Timeout and was killed
	FailCommand      = "command-failed"      // a command could not start or exited non-zero
)

// RunError is a failed run: its Code, and the command that failed when one did.
type RunError struct {
	Code    string
	Command string
	Err     error
}

func (e *RunError) Error() string {
	if e.Command == "" {
		return e.Err.Error()
	}
	return e.Command + ": " + e.Err.Error()
}

func (e *RunError) Unwrap() error { return e.Err }

// State is what the dock shows about Commodore.
type State struct {
	State     string `json:"state"`
	Installed string `json:"installed,omitempty"`
	Minimum   string `json:"minimum,omitempty"`
	Latest    string `json:"latest,omitempty"`
}

// StateOf classifies the Commodore a detected lookup found; detected is false when it found none.
// latest is the newest version known, or "" when none is.
func StateOf(c skillindex.Commodore, detected bool, latest string) State {
	s := State{State: StateOK, Latest: latest}
	switch {
	case !detected:
		s.State = StateMissing
	case c.Plugin == "" || c.Version == "":
		s.State = StateUnknownVersion
	case skillindex.VersionLess(c.Version, MinVersion):
		s.State, s.Installed, s.Minimum = StateOutdated, c.Version, MinVersion
	case behind(c.Version, latest):
		s.State, s.Installed = StateUpdateAvailable, c.Version
	}
	return s
}

// Detect reads the dock's identity with no checkout, so a project copy never counts.
func Detect(dock config.Harness) State {
	c, detected := skillindex.LookupCommodore(dock.Name, dock.Environ(), "")
	return StateOf(c, detected, "")
}

// Version is the version of the Commodore plugin in the dock's identity, or "" when there is none or it names none.
func Version(dock config.Harness) string {
	c, ok := detectedPlugin(dock)
	if !ok {
		return ""
	}
	return c.Version
}

type Action string

const (
	Install Action = "install"
	Update  Action = "update"
)

// argv returns each command's arguments after the harness executable; nil for an unknown harness or action.
func argv(harness string, a Action) [][]string {
	add := []string{"plugin", "marketplace", "add", marketplaceRepo}
	install := []string{"plugin", "install", pluginKey}
	// Update refreshes the marketplace first: a plugin update reads the harness's local copy of it.
	refresh := []string{"plugin", "marketplace", "update", marketplaceName}
	update := []string{"plugin", "update", pluginKey}
	switch harness {
	case "codex":
		install = []string{"plugin", "add", pluginKey}
		refresh = []string{"plugin", "marketplace", "upgrade", marketplaceName}
		// upgrade skips a stale installed plugin when the marketplace copy is current, so it is added again.
		update = install
	case "claude", "copilot":
	default:
		return nil
	}
	switch a {
	case Install:
		return [][]string{add, install}
	case Update:
		return [][]string{refresh, update}
	}
	return nil
}

// Commands are the exact commands to run by hand, in order.
func Commands(harness string, a Action) []string {
	var out []string
	for _, args := range argv(harness, a) {
		out = append(out, harness+" "+strings.Join(args, " "))
	}
	return out
}

// ByHand is Commands as typed in a plain terminal, which doesn't have the dock's configuration directory.
func ByHand(dock config.Harness, a Action) []string {
	var out []string
	for _, c := range Commands(dock.Name, a) {
		out = append(out, inDock(dock, c))
	}
	return out
}

// inDock points a harness command at the configuration directory the dock's env names, if it names one.
func inDock(dock config.Harness, command string) string {
	variable, _, ok := config.IdentityVar(dock.Name)
	if !ok || dock.Env[variable] == "" {
		return command
	}
	return variable + "=" + singleQuote(config.IdentityDir(dock.Name, dock.Env)) + " " + command
}

// LastLines keeps the last n lines of an installer's output.
func LastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// Installer runs the install or update and returns the combined output of the commands it ran.
type Installer interface {
	Run(ctx context.Context, dock config.Harness, a Action) (output string, err error)
}

// Runner runs the dock's own CLI with the dock's environment and the ships' PATH.
type Runner struct {
	Home    string // $ADMIRAL_HOME
	Timeout time.Duration
}

func (r *Runner) Run(ctx context.Context, dock config.Harness, a Action) (string, error) {
	cmds := argv(dock.Name, a)
	if cmds == nil {
		return "", &RunError{Code: FailUnsupported, Err: fmt.Errorf("cannot %s Commodore on %q", a, dock.Name)}
	}
	if !dock.Found {
		return "", &RunError{Code: FailNoExecutable, Err: fmt.Errorf("%s is not installed: no %s executable found", dock.Name, dock.Name)}
	}
	environ := dock.Environ()
	identity := Identity(dock)
	_, hadPlugin := detectedPlugin(dock)
	registered := hasMarketplace(dock.Name, identity)

	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	var out bytes.Buffer
	for i, args := range cmds {
		if a == Install && i == 0 && registered {
			continue
		}
		cmd := exec.CommandContext(ctx, dock.Executable, args...)
		cmd.Env = append(withShipPath(environ, filepath.Join(r.Home, "bin")), "GIT_TERMINAL_PROMPT=0")
		cmd.Stdout, cmd.Stderr = &out, &out
		// The CLI's own git and ssh children die with it, so a retry never races them.
		cmd.WaitDelay = 2 * time.Second
		if err := childproc.New(cmd).Run(); err != nil {
			command := Commands(dock.Name, a)[i]
			if ctx.Err() != nil {
				return out.String(), &RunError{Code: FailTimedOut, Command: command, Err: fmt.Errorf("timed out after %s", r.Timeout)}
			}
			return out.String(), &RunError{Code: FailCommand, Command: command, Err: err}
		}
	}
	if a == Install && !registered && !hadPlugin && dock.Name != "codex" {
		if err := setAutoUpdate(identity); err != nil {
			return out.String(), fmt.Errorf("%w: %v", ErrAutoUpdate, err)
		}
	}
	return out.String(), nil
}

// Identity is the dock's configuration directory, where its plugins and settings live.
func Identity(dock config.Harness) string {
	return config.IdentityDir(dock.Name, envMap(dock.Environ()))
}

func detectedPlugin(dock config.Harness) (skillindex.Commodore, bool) {
	c, ok := skillindex.LookupCommodore(dock.Name, dock.Environ(), "")
	return c, ok && c.Plugin != ""
}

func envMap(environ []string) map[string]string {
	m := map[string]string{}
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

// withShipPath puts $ADMIRAL_HOME/bin first on PATH, as a ship's pane has it.
func withShipPath(environ []string, bin string) []string {
	path := bin
	out := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			if p != "" {
				path += string(os.PathListSeparator) + p
			}
			continue
		}
		out = append(out, kv)
	}
	return append(out, "PATH="+path)
}

// hasMarketplace says whether the identity already registers the jbuffinskills marketplace.
func hasMarketplace(harness, identity string) bool {
	if harness == "codex" {
		data, err := os.ReadFile(filepath.Join(identity, "config.toml"))
		if err != nil {
			return false
		}
		var cfg struct {
			Marketplaces map[string]any `toml:"marketplaces"`
		}
		if toml.Unmarshal(data, &cfg) != nil {
			return false
		}
		_, ok := cfg.Marketplaces[marketplaceName]
		return ok
	}
	settings, _, err := readSettings(identity)
	if err != nil {
		return false
	}
	ms, _ := settings["extraKnownMarketplaces"].(map[string]any)
	_, ok := ms[marketplaceName]
	return ok
}

// readSettings returns settings.json and the leading // lines Copilot may put before its JSON.
func readSettings(identity string) (settings map[string]any, comments []byte, err error) {
	data, err := os.ReadFile(filepath.Join(identity, "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	body := skillindex.DropLeadingComments(data)
	comments = data[:len(data)-len(body)]
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&settings); err != nil {
		return nil, nil, err
	}
	if settings == nil {
		settings = map[string]any{}
	}
	return settings, comments, nil
}

// setAutoUpdate edits one key of settings.json and leaves the rest as it was. A symlinked
// file keeps its link and its target gets the change.
func setAutoUpdate(identity string) error {
	settings, comments, err := readSettings(identity)
	if err != nil {
		return err
	}
	ms, _ := settings["extraKnownMarketplaces"].(map[string]any)
	if ms == nil {
		ms = map[string]any{}
		settings["extraKnownMarketplaces"] = ms
	}
	mk, _ := ms[marketplaceName].(map[string]any)
	if mk == nil {
		mk = map[string]any{}
		ms[marketplaceName] = mk
	}
	mk["autoUpdate"] = true
	var buf bytes.Buffer
	buf.Write(comments)
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(settings); err != nil {
		return err
	}
	path := filepath.Join(identity, "settings.json")
	mode := os.FileMode(0o600)
	if _, err := os.Lstat(path); err == nil {
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return err
		}
	}
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
