package probes

// SetCopilotGOOS makes the Copilot probes take the path of another platform, and returns the undo.
func SetCopilotGOOS(goos string) (restore func()) {
	prev := copilotGOOS
	copilotGOOS = goos
	return func() { copilotGOOS = prev }
}
