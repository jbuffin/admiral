package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/probes"
)

// probeFleets runs every probe of every harness of every fleet in the saved config and
// prints one line per capability. A failed probe is a result, not an error.
func probeFleets(dir string, std IO) error {
	data, err := config.ReadConfig(dir)
	if err != nil {
		return err
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return err
	}
	runner := probes.NewDefault(dir)
	sandboxNoted := false
	for _, fleet := range cfg.Fleets {
		for _, h := range fleet.Harnesses {
			fmt.Fprintf(std.Out, "\nProbing %s in fleet %s\n", h.Name, fleet.Name)
			fmt.Fprint(std.Out, copilotSnapNote(h))
			if h.Name == "claude" && h.Found && !sandboxNoted {
				sandboxNoted = true
				fault := probes.SandboxFaultFor(hostGOOS, doctorLookPath, hostRun, hostReadFile)
				// Once for the run: the probes reuse this answer instead of starting bwrap again.
				runner.SetSandboxFault(fault)
				if w := fault.Warning(); w != "" {
					fmt.Fprintln(std.Out, "  warning: "+w)
				}
			}
			rep, err := runner.Run(context.Background(), fleet, h.Name)
			if err != nil {
				fmt.Fprintf(std.Out, "  not probed: %v\n", err)
				continue
			}
			fmt.Fprintf(std.Out, "  version %s\n", rep.Version)
			for _, l := range rep.Lines {
				if l.ID == capabilities.AutopilotAdvisor {
					continue // printed once per fleet below, as the API and the gate compute it
				}
				fmt.Fprintf(std.Out, "  %s: %s\n", l.Label, probeText(l))
			}
			fmt.Fprint(std.Out, loginHint(h, rep.Lines))
		}
		printAdvisor(std, fleet, capabilities.Open(dir))
	}
	return nil
}

// copilotSnapNote warns before a Copilot dock's probe results when the copilot it runs is a snap, so the failures below have a cause.
func copilotSnapNote(h config.Harness) string {
	if h.Name != "copilot" || !h.Found {
		return ""
	}
	w := probes.CopilotSnapWarningFor(hostGOOS, func(string) (string, error) { return h.Executable, nil }, hostSnapRoot)
	if w == "" {
		return ""
	}
	return "  warning: " + w + "\n"
}

// loginHint names the command that signs claude in as the dock does when a probe found
// it signed out. Claude Code keys its macOS Keychain login to an explicit
// CLAUDE_CONFIG_DIR, so ~/.claude set on purpose is not the login of a bare claude, and
// the hint decides from whether the variable is set, not from the directory it resolves to.
// loginGOOS is runtime.GOOS; a test sets it to read the hint of another platform.
var loginGOOS = runtime.GOOS

func loginHint(h config.Harness, lines []probes.Line) string {
	if h.Name != "claude" {
		return ""
	}
	signedOut := false
	for _, l := range lines {
		if l.Status == capabilities.Failed && strings.Contains(l.Detail, "Not logged in") {
			signedOut = true
			break
		}
	}
	if !signedOut {
		return ""
	}
	// The probe runs claude with h.Environ(): the dock's own env over Admiral's.
	home := dockEnv(h, "HOME")
	dockHome := home != "" && home != os.Getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	var cmd []string
	if dockHome {
		cmd = append(cmd, "HOME="+home)
	}
	explicitDefault := false
	if dockEnv(h, "CLAUDE_CONFIG_DIR") != "" {
		dir := config.IdentityDir("claude", h.Env)
		shown := dir
		// The engineer's shell expands ~ under its own HOME, so a dock's HOME is spelled out.
		if rel, err := filepath.Rel(home, dir); !dockHome && home != "" && err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			shown = filepath.Join("~", rel)
		}
		cmd = append(cmd, "CLAUDE_CONFIG_DIR="+shown)
		explicitDefault = home != "" && dir == filepath.Join(home, ".claude")
	}
	cmd = append(cmd, "claude")
	hint := fmt.Sprintf("\n  Claude Code is not logged in for this fleet. Run `%s`, type /login, then run admiral setup again.\n", strings.Join(cmd, " "))
	// Only the Mac keys its login to the variable; on Linux the login is the .credentials.json in the directory itself.
	if explicitDefault && loginGOOS == "darwin" {
		hint += "  CLAUDE_CONFIG_DIR set to ~/.claude has its own login, apart from the one claude uses when the variable is unset.\n"
	}
	return hint
}

// dockEnv is the value name has in the environment the harness runs with.
func dockEnv(h config.Harness, name string) string {
	if v, ok := childenv.Get(h.Env, name); ok {
		return v
	}
	return os.Getenv(name)
}

func probeText(l probes.Line) string {
	word := "not checked"
	switch l.Status {
	case capabilities.Passed:
		word = "passed"
	case capabilities.Failed:
		word = "failed"
	}
	if l.Detail == "" {
		return word
	}
	return word + ": " + l.Detail
}

// printAdvisor reads the advisor as the API and the gate do, so it runs after every
// harness of the fleet is probed.
func printAdvisor(std IO, fleet config.Fleet, store *capabilities.Store) {
	status, detail := autopilotgate.AdvisorStatus(fleet, store)
	fmt.Fprintf(std.Out, "\nAdvisor in fleet %s: %s\n", fleet.Name, probeText(probes.Line{Status: status, Detail: detail}))
}
