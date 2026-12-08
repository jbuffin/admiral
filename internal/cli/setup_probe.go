package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/capabilities"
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
	for _, fleet := range cfg.Fleets {
		for _, h := range fleet.Harnesses {
			fmt.Fprintf(std.Out, "\nProbing %s in fleet %s\n", h.Name, fleet.Name)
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

// loginHint names the command that signs claude in for the fleet's identity directory
// when a probe found it signed out. Claude Code keys its macOS Keychain login to an
// explicit CLAUDE_CONFIG_DIR, so ~/.claude set on purpose is not the login of a bare claude.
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
	dir := config.IdentityDir("claude", h.Env)
	shown := dir
	home, err := os.UserHomeDir()
	if err == nil {
		if rel, err := filepath.Rel(home, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			shown = filepath.Join("~", rel)
		}
	}
	hint := fmt.Sprintf("\n  Claude Code is not logged in for this fleet. Run `CLAUDE_CONFIG_DIR=%s claude`, type /login, then run admiral setup again.\n", shown)
	if err == nil && dir == filepath.Join(home, ".claude") {
		hint += "  CLAUDE_CONFIG_DIR set to ~/.claude has its own login, apart from the one claude uses when the variable is unset.\n"
	}
	return hint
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
