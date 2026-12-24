package probes

import (
	"os/exec"
	"slices"
	"time"
)

// SetCopilotGOOS makes the Copilot probes take the path of another platform, and returns the undo.
func SetCopilotGOOS(goos string) (restore func()) {
	prev := copilotGOOS
	copilotGOOS = goos
	return func() { copilotGOOS = prev }
}

// SetHostGOOS makes the Claude probes launch as on another platform, and returns the undo.
func SetHostGOOS(goos string) (restore func()) {
	prev := hostGOOS
	hostGOOS = goos
	return func() { hostGOOS = prev }
}

// SetSandboxHost makes the sandbox checks see another platform and a PATH holding only the named tools, and returns the undo.
func SetSandboxHost(goos string, onPath ...string) (restore func()) {
	pg, pl := sandboxGOOS, sandboxLookPath
	sandboxGOOS = goos
	sandboxLookPath = func(name string) (string, error) {
		if slices.Contains(onPath, name) {
			return "/usr/bin/" + name, nil
		}
		return "", exec.ErrNotFound
	}
	return func() { sandboxGOOS, sandboxLookPath = pg, pl }
}

// SetSandboxRunner makes the sandbox check run its commands through run, and returns the undo.
func SetSandboxRunner(run SandboxRun) (restore func()) {
	prev := sandboxRun
	sandboxRun = run
	return func() { sandboxRun = prev }
}

// SetSandboxTimeout caps each command of the sandbox check at d, and returns the undo.
func SetSandboxTimeout(d time.Duration) (restore func()) {
	prev := sandboxCheckTimeout
	sandboxCheckTimeout = d
	return func() { sandboxCheckTimeout = prev }
}

// RestrictedEnv is the env the probe gives Claude for a clone.
var RestrictedEnv = restrictedEnv
