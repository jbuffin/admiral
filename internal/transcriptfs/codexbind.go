package transcriptfs

import "time"

// CodexShip is what Admiral knows of a Codex ship when it binds a rollout to it.
type CodexShip struct {
	Thread   string // the ship's Codex thread, "" when none was recorded
	Dir      string // the ship's directory, "" when a record was made without it
	Launched time.Time
	Rollouts []string       // the ship's rollouts list, oldest first
	Zone     *time.Location // whose dates name the rollout folders; nil means local
}

// BindCodex is the rollout under codexHome that is this ship's conversation, and its thread id.
func BindCodex(codexHome, hookPath string, sh CodexShip) (path, id string, ok bool) {
	return "", "", false
}
