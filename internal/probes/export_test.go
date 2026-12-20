package probes

import (
	"os/exec"
	"slices"
)

// SetCopilotGOOS makes the Copilot probes take the path of another platform, and returns the undo.
func SetCopilotGOOS(goos string) (restore func()) {
	prev := copilotGOOS
	copilotGOOS = goos
	return func() { copilotGOOS = prev }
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
