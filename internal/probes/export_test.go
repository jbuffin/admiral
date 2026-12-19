package probes

import "os/exec"

// SetCopilotGOOS makes the Copilot probes take the path of another platform, and returns the undo.
func SetCopilotGOOS(goos string) (restore func()) {
	prev := copilotGOOS
	copilotGOOS = goos
	return func() { copilotGOOS = prev }
}

// SetSandboxHost makes the bubblewrap checks see another platform and PATH, and returns the undo.
func SetSandboxHost(goos string, bwrapOnPath bool) (restore func()) {
	pg, pl := sandboxGOOS, sandboxLookPath
	sandboxGOOS = goos
	sandboxLookPath = func(string) (string, error) {
		if bwrapOnPath {
			return "/usr/bin/bwrap", nil
		}
		return "", exec.ErrNotFound
	}
	return func() { sandboxGOOS, sandboxLookPath = pg, pl }
}
