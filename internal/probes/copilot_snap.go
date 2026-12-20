package probes

import (
	"path/filepath"
	"strings"
)

// SnapRoot is where snapd keeps its programs; /snap/bin/copilot is a symlink to /usr/bin/snap.
const SnapRoot = "/snap/"

// CopilotSnapWarningFor is what to tell the engineer when the copilot on PATH is a snap, or "" on a Mac or when it is not.
// A strict snap has a private /tmp and cannot run admiral or write to ~/.admiral, so it cannot run Admiral's hooks or tools.
func CopilotSnapWarningFor(goos string, lookPath func(string) (string, error), snapRoot string) string {
	if goos != "linux" {
		return ""
	}
	path, err := lookPath("copilot")
	if err != nil {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		resolved = path
	}
	if !strings.HasPrefix(path, snapRoot) && !strings.HasPrefix(resolved, snapRoot) {
		return ""
	}
	return "copilot is installed as a snap (" + path + "), which can't run Admiral's hooks or tools. " +
		"Install GitHub's Copilot CLI instead: npm install -g @github/copilot, " +
		"or see https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/install-copilot-cli"
}
