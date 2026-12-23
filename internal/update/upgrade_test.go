// Tests for the Homebrew upgrade job, the restart and the stable-path lookup.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jbuffin/admiral/internal/computer"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

const fakeBrew = "/fake/bin/brew"

// upRig is an Upgrader whose brew, command runner, --version probe and restart are fakes; Go runs a job on a goroutine the test can wait for.
type upRig struct {
	u   *Upgrader
	mux *http.ServeMux
	wg  sync.WaitGroup

	mu        sync.Mutex
	runs      []runCall
	probed    []string
	restarted []string
	events    []string
	ctxErr    error

	started   chan struct{} // one per `brew upgrade`, as it starts
	gate      chan struct{} // when set, `brew upgrade` blocks until it is closed
	updateOut []byte        // what `brew update` prints and returns
	updateErr error
	out       []byte // what `brew upgrade` prints and returns
	runErr    error
	installed string // the version the binary at Stable reports
	probe     error
	onProbe   func()
}

type runCall struct {
	name string
	args []string
}

func newUpRig(t *testing.T) *upRig {
	t.Helper()
	r := &upRig{started: make(chan struct{}, 8), installed: "0.9.2"}
	r.u = &Upgrader{
		Method:  "homebrew",
		Version: "0.9.1",
		Stable:  "/opt/homebrew/bin/admiral",
		Brew:    func() (string, bool) { return fakeBrew, true },
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			r.mu.Lock()
			r.runs = append(r.runs, runCall{name, args})
			if args[0] == "update" {
				defer r.mu.Unlock()
				return r.updateOut, r.updateErr
			}
			gate := r.gate
			r.mu.Unlock()
			r.started <- struct{}{}
			if gate != nil {
				<-gate
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			r.ctxErr = ctx.Err()
			return r.out, r.runErr
		},
		Probe: func(_ context.Context, path string) (string, error) {
			r.mu.Lock()
			r.probed = append(r.probed, path)
			version, err, then := r.installed, r.probe, r.onProbe
			r.mu.Unlock()
			if then != nil {
				then()
			}
			return version, err
		},
		Go: func(f func()) {
			r.wg.Add(1)
			go func() {
				defer r.wg.Done()
				f()
			}()
		},
		Restart: func(path string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.restarted = append(r.restarted, path)
			r.events = append(r.events, "restart")
		},
		MergeGuard: func(next http.Handler) http.Handler { return next },
	}
	r.mux = http.NewServeMux()
	r.u.Routes(r.mux)
	return r
}

// orderWriter logs when the response header is written, so a test can tell it came before the restart.
type orderWriter struct {
	*httptest.ResponseRecorder
	r    *upRig
	sent bool
}

func (w *orderWriter) mark(code int) {
	if w.sent {
		return
	}
	w.sent = true
	w.r.mu.Lock()
	w.r.events = append(w.r.events, fmt.Sprintf("header:%d", code))
	w.r.mu.Unlock()
}

func (w *orderWriter) WriteHeader(code int) {
	w.mark(code)
	w.ResponseRecorder.WriteHeader(code)
}

func (w *orderWriter) Write(b []byte) (int, error) {
	w.mark(http.StatusOK)
	return w.ResponseRecorder.Write(b)
}

type answer struct {
	code int
	body map[string]any
}

func (a answer) str(key string) string {
	s, _ := a.body[key].(string)
	return s
}

func (r *upRig) serve(w http.ResponseWriter, rec *httptest.ResponseRecorder, req *http.Request) answer {
	r.mux.ServeHTTP(w, req)
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return answer{rec.Code, body}
}

func (r *upRig) do(method, path, body string) answer {
	rec := httptest.NewRecorder()
	return r.serve(rec, rec, httptest.NewRequest(method, path, strings.NewReader(body)))
}

func (r *upRig) status() answer { return r.do(http.MethodGet, "/api/update/upgrade", "") }
func (r *upRig) start() answer  { return r.do(http.MethodPost, "/api/update/upgrade", "") }
func (r *upRig) restart() answer {
	return r.do(http.MethodPost, "/api/update/restart", "")
}

func (r *upRig) runCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.runs)
}

func (r *upRig) restartCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.restarted)
}

func (r *upRig) probeCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.probed)
}

// ran is the brew arguments of each run, in order.
func (r *upRig) ran() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, c := range r.runs {
		out = append(out, strings.Join(c.args, " "))
	}
	return out
}

// succeed runs one upgrade to success, then forgets what it ran and probed so a test counts only what follows.
func (r *upRig) succeed(t *testing.T) {
	t.Helper()
	r.start()
	r.wg.Wait()
	wantState(t, r.status(), StateSucceeded)
	<-r.started
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs, r.probed = nil, nil
}

func wantState(t *testing.T, got answer, state string) {
	t.Helper()
	if got.code != http.StatusOK || got.str("state") != state {
		t.Fatalf("status = %d %v, want 200 with state %q", got.code, got.body, state)
	}
}

func TestStatusIsIdleBeforeAnyUpgradeAndRunsNothing(t *testing.T) {
	r := newUpRig(t)
	wantState(t, r.status(), StateIdle)
	if n := r.runCount(); n != 0 {
		t.Fatalf("a status read ran brew %d times", n)
	}
}

func TestStartRunsBrewUpdateThenUpgradeAdmiralAndReportsEachState(t *testing.T) {
	r := newUpRig(t)
	r.gate = make(chan struct{})
	// The request carries input; none of it reaches the command.
	got := r.do(http.MethodPost, "/api/update/upgrade", `{"args":["--force"],"formula":"evil","path":"/bin/sh","version":"9.9.9","url":"https://example.invalid/a.tgz","command":"sh"}`)
	if got.code != http.StatusAccepted || got.str("state") != StateRunning {
		t.Fatalf("start = %d %v, want 202 with state running", got.code, got.body)
	}
	<-r.started
	wantState(t, r.status(), StateRunning)
	close(r.gate)
	r.wg.Wait()
	wantState(t, r.status(), StateSucceeded)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.runs) != 2 || r.runs[0].name != fakeBrew || strings.Join(r.runs[0].args, " ") != "update" ||
		r.runs[1].name != fakeBrew || strings.Join(r.runs[1].args, " ") != "upgrade admiral" {
		t.Fatalf("ran %+v, want exactly [%[2]s update] then [%[2]s upgrade admiral]", r.runs, fakeBrew)
	}
}

func TestAStartWhileOneRunsAnswersTheRunningJobAndNeverStartsAnother(t *testing.T) {
	r := newUpRig(t)
	r.gate = make(chan struct{})
	if first := r.start(); first.code != http.StatusAccepted {
		t.Fatalf("start = %d %v, want 202", first.code, first.body)
	}
	<-r.started
	second := r.start()
	if second.code < 200 || second.code > 299 || second.str("state") != StateRunning {
		t.Fatalf("second start = %d %v, want a 2xx that reports the running job", second.code, second.body)
	}
	close(r.gate)
	r.wg.Wait()
	if n := r.runCount(); n != 2 {
		t.Fatalf("brew ran %d times, want 2 (one update, one upgrade)", n)
	}
}

func TestTheUpgradeOutlivesTheRequestThatStartedIt(t *testing.T) {
	r := newUpRig(t)
	r.gate = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	rec := httptest.NewRecorder()
	if got := r.serve(rec, rec, httptest.NewRequest(http.MethodPost, "/api/update/upgrade", nil).WithContext(ctx)); got.code != http.StatusAccepted {
		t.Fatalf("start = %d %v, want 202", got.code, got.body)
	}
	<-r.started
	cancel()
	close(r.gate)
	r.wg.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctxErr != nil {
		t.Fatalf("brew's context ended with the request: %v", r.ctxErr)
	}
}

func TestBrewNotFoundFailsTheJobWithoutRunningAnything(t *testing.T) {
	r := newUpRig(t)
	r.u.Brew = func() (string, bool) { return "", false }
	r.start()
	r.wg.Wait()
	got := r.status()
	if got.str("state") != StateFailed || got.str("kind") != KindBrewMissing || !strings.Contains(got.str("error"), "Homebrew wasn't found") {
		t.Fatalf("status = %v, want failed, brew_missing and %q", got.body, "Homebrew wasn't found")
	}
	if n := r.runCount(); n != 0 {
		t.Fatalf("ran %d commands with no brew", n)
	}
}

func TestAFailedUpgradeKeepsTheTailOfBrewsOutput(t *testing.T) {
	r := newUpRig(t)
	lines := []string{"FIRST-LINE-MARKER"}
	for i := 0; i < 200; i++ {
		lines = append(lines, fmt.Sprintf("filler %d", i))
	}
	lines = append(lines, "LAST-LINE-MARKER")
	r.out, r.runErr = []byte(strings.Join(lines, "\n")), errors.New("exit status 1")
	r.start()
	r.wg.Wait()
	got := r.status()
	if got.str("state") != StateFailed || got.str("kind") != KindUpgradeFailed || !strings.Contains(got.str("error"), "The upgrade failed") {
		t.Fatalf("status = %v, want failed, upgrade_failed and %q", got.body, "The upgrade failed")
	}
	if out := got.str("output"); !strings.Contains(out, "LAST-LINE-MARKER") || strings.Contains(out, "FIRST-LINE-MARKER") {
		t.Fatalf("output = %q, want the last lines and not the first", out)
	}
}

func TestAFailedBrewUpdateFailsTheJobWithItsOutputAndUpgradesNothing(t *testing.T) {
	r := newUpRig(t)
	r.updateOut, r.updateErr = []byte("Error: Fetching jbuffin/admiral failed"), errors.New("exit status 1")
	r.start()
	r.wg.Wait()
	got := r.status()
	if got.str("state") != StateFailed || got.str("kind") != KindUpgradeFailed || !strings.Contains(got.str("output"), "Fetching jbuffin/admiral failed") {
		t.Fatalf("status = %v, want failed, upgrade_failed and brew's output", got.body)
	}
	if ran := strings.Join(r.ran(), ","); ran != "update" {
		t.Fatalf("ran %q, want only the update", ran)
	}
}

func TestAnUpgradeThatLeavesNothingNewerFailsAsNotNewer(t *testing.T) {
	for _, installed := range []string{"0.9.1", "0.9.0"} {
		t.Run(installed, func(t *testing.T) {
			r := newUpRig(t)
			r.installed = installed
			r.out = []byte("Warning: admiral 0.9.1 already installed")
			r.start()
			r.wg.Wait()
			got := r.status()
			if got.str("state") != StateFailed || got.str("kind") != KindNotNewer || !strings.Contains(got.str("error"), "didn't install a newer Admiral") {
				t.Fatalf("status = %v, want failed and not_newer", got.body)
			}
			if !strings.Contains(got.str("output"), "already installed") {
				t.Fatalf("output = %q, want brew's output", got.str("output"))
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			if len(r.probed) != 1 || r.probed[0] != r.u.Stable {
				t.Fatalf("probed %v, want the stable path %s once", r.probed, r.u.Stable)
			}
		})
	}
}

// A new binary that can't be asked its version is the restart's to report: it probes again and keeps the old Admiral.
func TestAnUpgradeWhoseNewBinaryWillNotRunSucceedsAndTheRestartSaysWhy(t *testing.T) {
	r := newUpRig(t)
	r.probe = errors.New("exec format error")
	r.succeed(t)
	got := r.restart()
	r.wg.Wait()
	if got.str("kind") != KindRestartFailed || r.restartCount() != 0 {
		t.Fatalf("restart = %d %v, restarted %d, want restart_failed and no restart", got.code, got.body, r.restartCount())
	}
}

func TestStartingAgainAfterAFailureRunsASecondUpgrade(t *testing.T) {
	r := newUpRig(t)
	r.runErr = errors.New("exit status 1")
	r.start()
	r.wg.Wait()
	wantFailed := r.status()
	if wantFailed.str("state") != StateFailed {
		t.Fatalf("first run: %v, want failed", wantFailed.body)
	}
	r.mu.Lock()
	r.runErr = nil
	r.mu.Unlock()
	if got := r.start(); got.code != http.StatusAccepted {
		t.Fatalf("retry = %d %v, want 202", got.code, got.body)
	}
	r.wg.Wait()
	wantState(t, r.status(), StateSucceeded)
	if n := r.runCount(); n != 4 {
		t.Fatalf("brew ran %d times, want 4 (two updates, two upgrades)", n)
	}
}

func TestOnlyAHomebrewInstallMayUpgrade(t *testing.T) {
	for _, method := range []string{"script", "source", ""} {
		t.Run(method, func(t *testing.T) {
			r := newUpRig(t)
			r.u.Method = method
			brewAsked := false
			r.u.Brew = func() (string, bool) { brewAsked = true; return fakeBrew, true }
			got := r.start()
			r.wg.Wait()
			if got.code < 400 || got.code > 499 || got.str("kind") != KindNotHomebrew || !strings.Contains(got.str("error"), "not a Homebrew install") {
				t.Fatalf("start = %d %v, want a 4xx with not_homebrew and %q", got.code, got.body, "not a Homebrew install")
			}
			if r.runCount() != 0 || brewAsked {
				t.Fatalf("a non-Homebrew install looked for or ran brew")
			}
			wantState(t, r.status(), StateIdle)
		})
	}
}

func TestRestartVerifiesThenAnswers202BeforeTriggeringTheRestart(t *testing.T) {
	r := newUpRig(t)
	r.succeed(t)
	rec := &orderWriter{ResponseRecorder: httptest.NewRecorder(), r: r}
	r.serve(rec, rec.ResponseRecorder, httptest.NewRequest(http.MethodPost, "/api/update/restart", nil))
	r.wg.Wait()
	if rec.Code != http.StatusAccepted {
		t.Fatalf("restart = %d %s, want 202", rec.Code, rec.Body)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.probed) != 1 || r.probed[0] != r.u.Stable {
		t.Fatalf("probed %v, want the stable path %s once", r.probed, r.u.Stable)
	}
	if got := strings.Join(r.events, ","); got != "header:202,restart" {
		t.Fatalf("events = %s, want the 202 written before the restart", got)
	}
	if len(r.restarted) != 1 || r.restarted[0] != r.u.Stable {
		t.Fatalf("restarted %v, want the stable path %s", r.restarted, r.u.Stable)
	}
}

func TestRestartRefusesUnlessThisAdmiralsUpgradeSucceeded(t *testing.T) {
	for name, state := range map[string]string{"nothing upgraded": StateIdle, "upgrade failed": StateFailed} {
		t.Run(name, func(t *testing.T) {
			r := newUpRig(t)
			if state == StateFailed {
				r.runErr = errors.New("exit status 1")
				r.start()
				r.wg.Wait()
			}
			got := r.restart()
			r.wg.Wait()
			if got.code != http.StatusConflict || got.str("kind") != KindNoUpgrade || got.str("error") == "" {
				t.Fatalf("restart = %d %v, want 409 no_upgrade with a message", got.code, got.body)
			}
			if r.probeCount() != 0 || r.restartCount() != 0 {
				t.Fatalf("probed %d, restarted %d, want neither", r.probeCount(), r.restartCount())
			}
			wantState(t, r.status(), state)
		})
	}
}

func TestRestartWhileTheUpgradeRunsAnswers409(t *testing.T) {
	r := newUpRig(t)
	r.gate = make(chan struct{})
	r.start()
	<-r.started
	got := r.restart()
	if got.code != http.StatusConflict || got.str("kind") != KindRestartFailed || !strings.Contains(got.str("error"), "still running") {
		t.Fatalf("restart = %d %v, want 409 saying the upgrade is still running", got.code, got.body)
	}
	close(r.gate)
	r.wg.Wait()
	if r.restartCount() != 0 {
		t.Fatalf("restarted %d times", r.restartCount())
	}
}

func TestAStartWhileRestartingIsRefusedAndRunsNothing(t *testing.T) {
	r := newUpRig(t)
	r.succeed(t)
	r.restart()
	got := r.start()
	r.wg.Wait()
	if got.code != http.StatusConflict || got.str("kind") != KindRestarting {
		t.Fatalf("start = %d %v, want 409 restarting", got.code, got.body)
	}
	if n := r.runCount(); n != 0 {
		t.Fatalf("brew ran %d times during a restart", n)
	}
}

// The version check takes a while, and an upgrade can be started meanwhile.
func TestAnUpgradeStartedDuringTheRestartsVersionCheckStopsTheRestart(t *testing.T) {
	r := newUpRig(t)
	r.succeed(t)
	r.gate = make(chan struct{})
	r.onProbe = func() {
		r.mu.Lock()
		r.onProbe = nil
		r.mu.Unlock()
		r.start()
		<-r.started
	}
	got := r.restart()
	if got.code != http.StatusConflict {
		t.Fatalf("restart = %d %v, want 409 while the upgrade runs", got.code, got.body)
	}
	close(r.gate)
	r.wg.Wait()
	if n := r.restartCount(); n != 0 {
		t.Fatalf("restarted %d times under a running upgrade", n)
	}
}

func TestProbeVersionReadsWhatVersionPrints(t *testing.T) {
	script := func(body string) string {
		path := filepath.Join(t.TempDir(), "admiral")
		testexe.Write(t, path, "#!/bin/sh\n"+body+"\n")
		return path
	}
	// The line `admiral --version` prints, with a release's version stamp.
	got, err := ProbeVersion(context.Background(), script(`echo "admiral 1.2.3 (abc1234)"`))
	if err != nil || got != "1.2.3" || !Available("1.2.2", got) {
		t.Fatalf("ProbeVersion = %q, %v; want 1.2.3", got, err)
	}
	for name, body := range map[string]string{"exits 1": "exit 1", "no version": "echo hello"} {
		if got, err := ProbeVersion(context.Background(), script(body)); err == nil {
			t.Errorf("%s: ProbeVersion = %q, want an error", name, got)
		}
	}
}

func TestRestartIgnoresAnyPathTheRequestSupplies(t *testing.T) {
	r := newUpRig(t)
	r.succeed(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/update/restart?path=/tmp/evil&exe=/tmp/evil", strings.NewReader(`{"path":"/opt/homebrew/Cellar/admiral/9.9.9/bin/admiral","exe":"/tmp/evil","args":["--evil"]}`))
	req.Header.Set("X-Admiral-Exe", "/tmp/evil")
	r.serve(rec, rec, req)
	r.wg.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.probed) != 1 || r.probed[0] != r.u.Stable || len(r.restarted) != 1 || r.restarted[0] != r.u.Stable {
		t.Fatalf("probed %v and restarted %v, want only %s", r.probed, r.restarted, r.u.Stable)
	}
}

func TestARestartWhoseVersionCheckFailsKeepsTheOldAdmiralAndSaysWhy(t *testing.T) {
	r := newUpRig(t)
	r.succeed(t)
	r.probe = errors.New("exec format error")
	got := r.restart()
	r.wg.Wait()
	if got.code < 400 || got.str("kind") != KindRestartFailed || !strings.Contains(got.str("error"), "exec format error") {
		t.Fatalf("restart = %d %v, want an error with restart_failed naming the cause", got.code, got.body)
	}
	if n := r.restartCount(); n != 0 {
		t.Fatalf("restart was triggered %d times after a failed --version", n)
	}
	if after := r.status(); after.str("kind") != KindRestartFailed {
		t.Fatalf("status after = %v, want the restart_failed error kept for the page", after.body)
	}
}

func TestARestartWithNoStablePathRefusesWithoutProbingOrTriggering(t *testing.T) {
	r := newUpRig(t)
	r.u.Stable = ""
	// With no link there is nothing to ask, so the upgrade itself still succeeds.
	r.succeed(t)
	got := r.restart()
	r.wg.Wait()
	if got.code < 400 || got.str("kind") != KindRestartFailed || got.str("error") == "" {
		t.Fatalf("restart = %d %v, want an error with restart_failed and a message", got.code, got.body)
	}
	if r.probeCount() != 0 || r.restartCount() != 0 {
		t.Fatalf("probed %d, restarted %d, want neither without a stable path", r.probeCount(), r.restartCount())
	}
}

func TestBothPostRoutesRefuseWithoutTheShellTokenAndStatusStaysOpen(t *testing.T) {
	refuse := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	}
	station := func(*http.Request) string { return "station-a" }
	notAStation := func(*http.Request) string { return "" }
	for name, c := range map[string]struct {
		guard     func(http.Handler) http.Handler
		stationOf func(*http.Request) string
	}{
		"nil guard":                     {nil, nil},
		"refusing guard":                {refuse, nil},
		"nil guard, a paired station":   {nil, station},
		"refusing guard, not a station": {refuse, notAStation},
	} {
		t.Run(name, func(t *testing.T) {
			r := newUpRig(t)
			r.u.MergeGuard, r.u.StationOf = c.guard, c.stationOf
			r.mux = http.NewServeMux()
			r.u.Routes(r.mux)
			if got := r.start(); got.code != http.StatusForbidden {
				t.Fatalf("start = %d, want 403", got.code)
			}
			if got := r.restart(); got.code != http.StatusForbidden {
				t.Fatalf("restart = %d, want 403", got.code)
			}
			r.wg.Wait()
			if r.runCount() != 0 || r.probeCount() != 0 || r.restartCount() != 0 {
				t.Fatalf("a refused request ran brew %d, probed %d, restarted %d times", r.runCount(), r.probeCount(), r.restartCount())
			}
			wantState(t, r.status(), StateIdle)
		})
	}
}

func TestTheGuardIsWhatLetsAPostThrough(t *testing.T) {
	r := newUpRig(t)
	r.succeed(t)
	r.u.MergeGuard = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Header.Get("X-Admiral-Merge-Token") != "token" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, req)
		})
	}
	r.mux = http.NewServeMux()
	r.u.Routes(r.mux)
	if got := r.restart(); got.code != http.StatusForbidden {
		t.Fatalf("restart without the token = %d, want 403", got.code)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/update/restart", nil)
	req.Header.Set("X-Admiral-Merge-Token", "token")
	if got := r.serve(rec, rec, req); got.code != http.StatusAccepted {
		t.Fatalf("restart with the token = %d, want 202", got.code)
	}
	r.wg.Wait()
}

// pairedStationOnly makes a paired station the one caller that gets past the rig's routes without a page token.
func (r *upRig) pairedStationOnly() {
	r.u.MergeGuard = func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	}
	r.u.StationOf = func(*http.Request) string { return "station-a" }
	r.mux = http.NewServeMux()
	r.u.Routes(r.mux)
}

func TestAPairedStationStartsTheUpgradeWithoutThePageToken(t *testing.T) {
	r := newUpRig(t)
	r.pairedStationOnly()
	if got := r.start(); got.code != http.StatusAccepted {
		t.Fatalf("start = %d %v, want 202", got.code, got.body)
	}
	r.wg.Wait()
	if ran := strings.Join(r.ran(), ","); ran != "update,upgrade admiral" {
		t.Fatalf("ran %q, want the update then the upgrade", ran)
	}
}

func TestAPairedStationStartsTheRestartWithoutThePageToken(t *testing.T) {
	r := newUpRig(t)
	r.succeed(t)
	r.pairedStationOnly()
	if got := r.restart(); got.code != http.StatusAccepted {
		t.Fatalf("restart = %d %v, want 202", got.code, got.body)
	}
	r.wg.Wait()
	if n := r.restartCount(); n != 1 {
		t.Fatalf("restarted %d times, want once", n)
	}
}

func TestFindBrewTriesThePathThenOptHomebrewThenUsrLocalThenLinuxbrew(t *testing.T) {
	testexe.SetHome(t, "/home/sam")
	opt, usr := "/opt/homebrew/bin/brew", "/usr/local/bin/brew"
	linux, own := "/home/linuxbrew/.linuxbrew/bin/brew", "/home/sam/.linuxbrew/bin/brew"
	cases := []struct {
		name     string
		onPath   string
		exist    []string
		want     string
		wantOkay bool
	}{
		{"path wins", "/custom/bin/brew", []string{opt, usr}, "/custom/bin/brew", true},
		{"opt homebrew next", "", []string{opt, usr}, opt, true},
		{"usr local next", "", []string{usr}, usr, true},
		{"linuxbrew's shared prefix", "", []string{linux, own}, linux, true},
		{"linuxbrew in the home directory", "", []string{own}, own, true},
		{"none", "", nil, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			look := func(name string) (string, error) {
				if name != "brew" || c.onPath == "" {
					return "", errors.New("not found")
				}
				return c.onPath, nil
			}
			exists := func(p string) bool {
				for _, e := range c.exist {
					if e == p {
						return true
					}
				}
				return false
			}
			if runtime.GOOS == "windows" && strings.Contains(c.want, "/home/sam/") {
				t.Skip("Homebrew isn't looked for under a Windows home")
			}
			got, ok := FindBrew(look, exists)
			if got != c.want || ok != c.wantOkay {
				t.Fatalf("FindBrew = %q, %v; want %q, %v", got, ok, c.want, c.wantOkay)
			}
		})
	}
}

// keg lays out a Homebrew prefix: Cellar/admiral/<version>/bin/admiral as a regular file, and returns the prefix.
func keg(t *testing.T, versions ...string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range versions {
		dir := filepath.Join(root, "Cellar", "admiral", v, "bin")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		testexe.Write(t, filepath.Join(dir, "admiral"), v)
	}
	return root
}

func link(t *testing.T, target, at string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, at); err != nil {
		t.Fatal(err)
	}
}

func prefixIs(root string) func(args ...string) (string, error) {
	return func(args ...string) (string, error) { return root + "\n", nil }
}

func TestStablePathKeepsTheSymlinkAndNeverTheCellarPath(t *testing.T) {
	root := keg(t, "1.0.0")
	exe := filepath.Join(root, "Cellar", "admiral", "1.0.0", "bin", "admiral")
	link(t, exe, filepath.Join(root, "bin", "admiral"))
	got, ok := StablePath(exe, prefixIs(root), "")
	if want := filepath.Join(root, "bin", "admiral"); !ok || got != want {
		t.Fatalf("StablePath = %q, %v; want the symlink %q", got, ok, want)
	}
}

func TestStablePathFallsBackToTheOptLinkWhenThePrefixHasNone(t *testing.T) {
	root := keg(t, "1.0.0")
	exe := filepath.Join(root, "Cellar", "admiral", "1.0.0", "bin", "admiral")
	link(t, filepath.Join(root, "Cellar", "admiral", "1.0.0"), filepath.Join(root, "opt", "admiral"))
	// `brew --prefix` has no bin/admiral here; `brew --prefix admiral` answers the opt link, as brew does.
	prefix := func(args ...string) (string, error) {
		if len(args) == 1 {
			return root + "\n", nil
		}
		return filepath.Join(root, "opt", "admiral") + "\n", nil
	}
	got, ok := StablePath(exe, prefix, "")
	if opt := filepath.Join(root, "opt", "admiral", "bin", "admiral"); !ok || got != opt {
		t.Fatalf("StablePath = %q, %v; want %q", got, ok, opt)
	}
}

func TestStablePathUsesTheFixedPathWhenBrewCannotAnswer(t *testing.T) {
	root := keg(t, "1.0.0")
	exe := filepath.Join(root, "Cellar", "admiral", "1.0.0", "bin", "admiral")
	fixed := filepath.Join(root, "opt", "admiral", "bin", "admiral")
	link(t, filepath.Join(root, "Cellar", "admiral", "1.0.0"), filepath.Join(root, "opt", "admiral"))
	noBrew := func(...string) (string, error) { return "", errors.New("brew not found") }
	if got, ok := StablePath(exe, noBrew, fixed); !ok || got != fixed {
		t.Fatalf("StablePath = %q, %v; want %q", got, ok, fixed)
	}
}

func TestStablePathRejectsALinkToAnotherInstall(t *testing.T) {
	root := keg(t, "1.0.0", "2.0.0")
	exe := filepath.Join(root, "Cellar", "admiral", "1.0.0", "bin", "admiral")
	link(t, filepath.Join(root, "Cellar", "admiral", "2.0.0", "bin", "admiral"), filepath.Join(root, "bin", "admiral"))
	if got, ok := StablePath(exe, prefixIs(root), ""); ok {
		t.Fatalf("StablePath = %q, want none for a link that is a different binary", got)
	}
}

func TestStablePathIsNotFoundWhenNothingPointsAtTheRunningBinary(t *testing.T) {
	root := keg(t, "1.0.0")
	exe := filepath.Join(root, "Cellar", "admiral", "1.0.0", "bin", "admiral")
	noBrew := func(...string) (string, error) { return "", errors.New("brew not found") }
	if got, ok := StablePath(exe, noBrew, filepath.Join(root, "nope", "admiral")); ok {
		t.Fatalf("StablePath = %q, want none", got)
	}
}

func TestStablePathIsNotFoundOutsideACellar(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "bin", "admiral")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := StablePath(exe, prefixIs(dir), ""); ok {
		t.Fatalf("StablePath = %q, want none for a binary that is not a Homebrew keg's", got)
	}
}

func TestBrewNotFoundNamesTheComputerTheServerRunsOn(t *testing.T) {
	for goos, want := range map[string]string{"darwin": "Homebrew wasn't found on this Mac.", "linux": "Homebrew wasn't found on this computer."} {
		t.Cleanup(computer.SetGOOS(goos))
		r := newUpRig(t)
		r.u.Brew = func() (string, bool) { return "", false }
		r.start()
		r.wg.Wait()
		if got := r.status().str("error"); got != want {
			t.Errorf("%s: error = %q, want %q", goos, got, want)
		}
	}
}
