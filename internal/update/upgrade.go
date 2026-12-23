package update

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/pathid"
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
	KindNotNewer      = "not_newer"
	KindNoUpgrade     = "no_upgrade"
	KindRestarting    = "restarting"
)

const (
	// A download that has stalled should not hold the one-at-a-time slot forever.
	upgradeTimeout = 30 * time.Minute
	versionTimeout = 10 * time.Second
	outputLines    = 20
)

// Status is what GET /api/update/upgrade reports.
type Status struct {
	State  string `json:"state"`
	Kind   string `json:"kind,omitempty"`
	Error  string `json:"error,omitempty"`
	Output string `json:"output,omitempty"`
}

// Upgrader updates and upgrades Admiral with brew as one background job, and restarts Admiral onto the result.
type Upgrader struct {
	Method     string
	Version    string // the running version, which an upgrade has to beat
	Stable     string // the prefix symlink found at startup, before any upgrade; never a Cellar path
	Brew       func() (string, bool)
	Run        func(ctx context.Context, name string, args ...string) ([]byte, error)
	Probe      func(ctx context.Context, path string) (string, error) // the version the binary at path reports
	Go         func(func())                                           // runs a job off the request; nil is a goroutine
	Restart    func(path string)
	MergeGuard func(http.Handler) http.Handler
	StationOf  func(*http.Request) string

	mu         sync.Mutex
	status     Status
	restarting bool
}

// Routes registers the upgrade and restart routes. A nil MergeGuard refuses both POSTs.
func (u *Upgrader) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/update/upgrade", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, u.snapshot())
	})
	mux.Handle("POST /api/update/upgrade", u.guarded(u.start))
	mux.Handle("POST /api/update/restart", u.guarded(u.restart))
}

// A paired station applied its own merge guard before forwarding, so it passes; everyone else needs this page's.
// The guard is looked up per request, since main wires it after the routes are registered.
func (u *Upgrader) guarded(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case u.MergeGuard == nil:
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "This request needs the page's token."})
		case u.StationOf != nil && u.StationOf(r) != "":
			h(w, r)
		default:
			u.MergeGuard(h).ServeHTTP(w, r)
		}
	})
}

func (u *Upgrader) snapshot() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.view()
}

// view is the status as reported; the caller holds u.mu.
func (u *Upgrader) view() Status {
	if u.status.State == "" {
		return Status{State: StateIdle}
	}
	return u.status
}

func (u *Upgrader) start(w http.ResponseWriter, r *http.Request) {
	if u.Method != "homebrew" {
		writeJSON(w, http.StatusConflict, Status{State: StateIdle, Kind: KindNotHomebrew, Error: "This is not a Homebrew install, so Admiral can't upgrade itself."})
		return
	}
	u.mu.Lock()
	if u.restarting {
		u.mu.Unlock()
		// The exec would take brew's output pipes with it, partway through a pour.
		writeJSON(w, http.StatusConflict, Status{State: StateSucceeded, Kind: KindRestarting, Error: "Admiral is restarting."})
		return
	}
	if u.status.State == StateRunning {
		s := u.status
		u.mu.Unlock()
		writeJSON(w, http.StatusAccepted, s)
		return
	}
	u.status = Status{State: StateRunning}
	u.mu.Unlock()
	// The upgrade finishes even if the page goes away; a half-poured keg helps no one.
	ctx := context.WithoutCancel(r.Context())
	u.spawn(func() { u.upgrade(ctx) })
	writeJSON(w, http.StatusAccepted, Status{State: StateRunning})
}

func (u *Upgrader) spawn(f func()) {
	if u.Go != nil {
		u.Go(f)
		return
	}
	go f()
}

func (u *Upgrader) upgrade(ctx context.Context) {
	finish := func(s Status) {
		u.mu.Lock()
		u.status = s
		u.mu.Unlock()
	}
	brew, ok := u.Brew()
	if !ok {
		finish(Status{State: StateFailed, Kind: KindBrewMissing, Error: "Homebrew wasn't found on " + computer.Here() + "."})
		return
	}
	ctx, cancel := context.WithTimeout(ctx, upgradeTimeout)
	defer cancel()
	// `brew upgrade` alone can miss a release: brew updates its taps at most once a day on its own.
	var tail string
	for _, args := range [][]string{{"update"}, {"upgrade", "admiral"}} {
		out, err := u.Run(ctx, brew, args...)
		tail = commodore.LastLines(string(out), outputLines)
		if err != nil {
			finish(Status{State: StateFailed, Kind: KindUpgradeFailed, Error: "The upgrade failed.", Output: tail})
			return
		}
	}
	if u.stale(ctx) {
		finish(Status{State: StateFailed, Kind: KindNotNewer, Error: "Homebrew didn't install a newer Admiral. Its tap may not have the new release yet.", Output: tail})
		return
	}
	finish(Status{State: StateSucceeded, Output: tail})
}

// stale is whether brew left a version no newer than the running one, which it does without failing.
// A binary that can't be asked is left to the restart, which asks again and says why.
func (u *Upgrader) stale(ctx context.Context) bool {
	if u.Stable == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	installed, err := u.Probe(ctx, u.Stable)
	return err == nil && !Available(u.Version, installed)
}

func (u *Upgrader) restart(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	if u.restarting {
		u.mu.Unlock()
		writeJSON(w, http.StatusAccepted, Status{State: StateSucceeded})
		return
	}
	if u.status.State == StateRunning {
		u.mu.Unlock()
		writeJSON(w, http.StatusConflict, Status{State: StateRunning, Kind: KindRestartFailed, Error: "The upgrade is still running."})
		return
	}
	if u.status.State != StateSucceeded {
		s := u.notUpgraded()
		u.mu.Unlock()
		writeJSON(w, http.StatusConflict, s)
		return
	}
	u.status.Kind, u.status.Error = "", ""
	stable := u.Stable
	u.mu.Unlock()

	fail := func(msg string) {
		u.mu.Lock()
		u.status.Kind, u.status.Error = KindRestartFailed, msg
		s := u.view()
		u.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, s)
	}
	if stable == "" {
		fail("Admiral couldn't find its Homebrew link, so it can't restart itself. Restart it the way you started it.")
		return
	}
	// The old Admiral keeps serving unless the new binary runs.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), versionTimeout)
	defer cancel()
	if _, err := u.Probe(ctx, stable); err != nil {
		fail(fmt.Sprintf("The new Admiral did not start, so this one is still running: %v", err))
		return
	}
	u.mu.Lock()
	// An upgrade may have started while the version check ran.
	if u.status.State != StateSucceeded {
		s := u.notUpgraded()
		u.mu.Unlock()
		writeJSON(w, http.StatusConflict, s)
		return
	}
	u.restarting = true
	u.mu.Unlock()
	writeJSON(w, http.StatusAccepted, Status{State: StateSucceeded})
	// The request must be answered before the shutdown starts, which waits for in-flight handlers.
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	u.spawn(func() { u.Restart(stable) })
}

// notUpgraded refuses a restart with no succeeded upgrade behind it; the caller holds u.mu.
func (u *Upgrader) notUpgraded() Status {
	return Status{State: u.view().State, Kind: KindNoUpgrade, Error: "There is no finished upgrade to restart into. Run Update first."}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// RunCommand runs name with args and returns its combined output.
func RunCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = childenv.Base()
	return cmd.CombinedOutput()
}

// ProbeVersion runs `<path> --version` and returns the version in its `admiral <version> (<commit>)` line.
func ProbeVersion(ctx context.Context, path string) (string, error) {
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Env = childenv.Base()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s --version: %w (%s)", path, err, strings.TrimSpace(commodore.LastLines(string(out), 3)))
	}
	for _, line := range strings.Split(string(out), "\n") {
		if rest, ok := strings.CutPrefix(line, "admiral "); ok {
			version, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
			return version, nil
		}
	}
	return "", fmt.Errorf("%s --version reported no version", path)
}

// FindBrew looks brew up on the path, then at the usual prefixes: Apple silicon, Intel, then Linuxbrew's shared and per-user ones.
func FindBrew(lookPath func(string) (string, error), exists func(string) bool) (string, bool) {
	if p, err := lookPath("brew"); err == nil && p != "" {
		return p, true
	}
	candidates := []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew", "/home/linuxbrew/.linuxbrew/bin/brew"}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".linuxbrew", "bin", "brew"))
	}
	for _, p := range candidates {
		if exists(p) {
			return p, true
		}
	}
	return "", false
}

// UsualStablePath is where the Homebrew prefix links the admiral formula on goos: Linuxbrew's
// prefix on Linux, Apple silicon's on a Mac.
func UsualStablePath(goos string) string {
	if goos == "linux" {
		return "/home/linuxbrew/.linuxbrew/opt/admiral/bin/admiral"
	}
	return "/opt/homebrew/opt/admiral/bin/admiral"
}

// StablePath is the prefix symlink that resolves to the running Cellar binary exe, and false when there is none.
// brew cleanup deletes old Cellar directories, so Homebrew installs get a link and never a Cellar path.
func StablePath(exe string, prefix func(args ...string) (string, error), fixed string) (string, bool) {
	if !strings.Contains(exe, "/Cellar/") {
		return "", false
	}
	for _, args := range [][]string{{"--prefix"}, {"--prefix", "admiral"}} {
		out, err := prefix(args...)
		if err != nil {
			continue
		}
		if cand := filepath.Join(strings.TrimSpace(out), "bin", "admiral"); resolvesTo(cand, exe) {
			return cand, true
		}
	}
	// brew isn't available: the usual prefix, if it points at this install.
	if fixed != "" && resolvesTo(fixed, exe) {
		return fixed, true
	}
	return "", false
}

func resolvesTo(path, exe string) bool {
	same, err := pathid.Same(path, exe)
	return err == nil && same
}

// Exists is whether a file is there, for FindBrew.
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
