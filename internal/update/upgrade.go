package update

import (
	"context"
	"net/http"
)

// Job states and error kinds the upgrade routes report.
const (
	StateIdle      = "idle"
	StateRunning   = "running"
	StateSucceeded = "succeeded"
	StateFailed    = "failed"

	KindBrewMissing   = "brew_missing"
	KindUpgradeFailed = "upgrade_failed"
	KindNotHomebrew   = "not_homebrew"
	KindRestartFailed = "restart_failed"
)

// Status is what GET /api/update/upgrade reports.
type Status struct {
	State  string `json:"state"`
	Kind   string `json:"kind,omitempty"`
	Error  string `json:"error,omitempty"`
	Output string `json:"output,omitempty"`
}

// Upgrader runs `brew upgrade admiral` as one background job and restarts Admiral onto the result.
type Upgrader struct {
	Method     string
	Stable     string
	Brew       func() (string, bool)
	Run        func(ctx context.Context, name string, args ...string) ([]byte, error)
	Probe      func(ctx context.Context, path string) error
	Go         func(func())
	Restart    func(path string)
	MergeGuard func(http.Handler) http.Handler
}

// Routes registers the upgrade and restart routes.
func (u *Upgrader) Routes(mux *http.ServeMux) {}

// FindBrew looks brew up on the path, then at /opt/homebrew/bin/brew, then at /usr/local/bin/brew.
func FindBrew(lookPath func(string) (string, error), exists func(string) bool) (string, bool) {
	return "", false
}

// StablePath is the prefix symlink that resolves to the running Cellar binary exe, and false when there is none.
func StablePath(exe string, prefix func(args ...string) (string, error), fixed string) (string, bool) {
	return "", false
}
