package standing

// RestrictedGap is why a station on goos can never run a restricted ship, "" when its platform is no obstacle.
func RestrictedGap(goos string) string {
	// Claude Code has no sandbox on native Windows, so the restricted profile can't fail closed.
	if goos == "windows" {
		return "Claude Code has no sandbox on Windows, so this station runs no restricted ships."
	}
	return ""
}
