package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/riskaccept"
)

// seedScoutGuard stores a passed scout guard probe for claude in each fleet, beside proveGuard's autopilot proof.
func (w *world) seedScoutGuard(fleets ...string) {
	w.t.Helper()
	store, now := capabilities.Open(w.home), time.Now()
	for _, f := range fleets {
		if err := store.RecordVersion(f, "claude", fakeVersion, now); err != nil {
			w.t.Fatal(err)
		}
		res := capabilities.Result{Passed: true, At: now, Detail: "seeded by the test"}
		if err := store.Record(f, "claude", fakeVersion, capabilities.ScoutGuard, res); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w *world) scoutLaunch(harness, repo string) map[string]any {
	return w.autopilotLaunch(harness, repo, map[string]any{"scout": true})
}

func preToolUseCue(tool string, input map[string]any) string {
	b, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "tool_input": input})
	return "event PreToolUse " + string(b)
}

// A scout launched through the API runs the real guard from its PreToolUse hooks: each change it tries is refused with
// the scout rule, its stop ends the ship, and the ship never shows as anchored or moored.
func TestAScoutLaunchedThroughTheAPIIsGuardedAndSailsAtItsStop(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.proveGuard()
	w.seedScoutGuard(defaultFleets...)
	checkout := w.checkout("scoutrepo")
	w.writeCue(
		preToolUseCue("Bash", map[string]any{"command": "git commit -m x"}),
		preToolUseCue("Bash", map[string]any{"command": "git push origin main"}),
		preToolUseCue("Bash", map[string]any{"command": "gh pr create --title x --body y"}),
		preToolUseCue("Write", map[string]any{"file_path": filepath.Join(checkout, "found.txt"), "content": "x"}),
		`event Stop {"background_tasks":[]}`,
	)
	w.start()
	ship := w.launch(w.scoutLaunch("claude", "scoutrepo"))
	r := w.record(ship.Session)
	if r.env["ADMIRAL_AUTOPILOT"] != "1" || r.env["ADMIRAL_SCOUT"] == "" {
		t.Fatalf("scout env: ADMIRAL_AUTOPILOT=%q ADMIRAL_SCOUT=%q, want 1 and the checkout", r.env["ADMIRAL_AUTOPILOT"], r.env["ADMIRAL_SCOUT"])
	}
	if got, _ := filepath.EvalSymlinks(checkout); r.env["ADMIRAL_SCOUT"] != got {
		t.Errorf("ADMIRAL_SCOUT = %q, want the resolved checkout %q", r.env["ADMIRAL_SCOUT"], got)
	}

	denied := w.waitEvent(ship.Session, "guard_denied", 4)
	var rules []string
	for _, m := range denied {
		if m["event"] == "guard_denied" {
			rule, _ := m["rule"].(string)
			rules = append(rules, rule)
		}
	}
	for _, rule := range rules {
		if !strings.HasPrefix(rule, "scout_") {
			t.Errorf("guard_denied rules = %v, want every one a scout rule", rules)
			break
		}
	}
	// A handler's line is appended only after it exits, so the last guard exit can trail its guard_denied record.
	var handlers [][3]string
	eventually(t, "four guard handlers that exited 2: commit, push, PR create and the Write", func() (bool, string) {
		handlers, _ = handlersOf(t, r.dir)
		exit2 := countExit2(handlers)
		return exit2 >= 4, fmt.Sprintf("%d exited 2 in %q", exit2, handlers)
	})
	if exit2 := countExit2(handlers); exit2 != 4 {
		t.Errorf("guard exited 2 %d times in %q, want 4: commit, push, PR create and the Write", exit2, handlers)
	}

	seen := map[string]bool{}
	eventually(t, "the scout leaving the ship list after its stop", func() (bool, string) {
		code, body := send(t, http.MethodGet, w.in.LocalURL+"/api/ships", nil)
		var list struct {
			Ships []struct{ Session, Status string } `json:"ships"`
		}
		if code != http.StatusOK || json.Unmarshal([]byte(body), &list) != nil {
			return false, fmt.Sprintf("GET /api/ships = %d %s", code, body)
		}
		gone := true
		for _, s := range list.Ships {
			if s.Session == ship.Session {
				seen[s.Status] = true
				gone = false
			}
		}
		return gone, fmt.Sprintf("still listed with statuses %v", seen)
	})
	if seen["anchored"] || seen["moored"] {
		t.Errorf("the scout showed statuses %v, want it never anchored or moored", seen)
	}
	// The outcome writer is asynchronous: the ship can leave the list before its stopped record is written.
	log := w.waitEvent(ship.Session, "stopped", 1)
	stopped := lastOf(log, "stopped")
	if stopped == nil || stopped["scout"] != true {
		t.Errorf("stopped record = %v, want one marked as a scout's end", stopped)
	}
	if names := eventsOf(log); slices.Contains(names, "moored") {
		t.Errorf("records = %v, want no moored", names)
	}
}

// Codex has no scout guard proof, so only the fleet's acceptance of its risks lets a scout launch on it.
func TestAScoutOnACodexDockNeedsCodexsRisksAccepted(t *testing.T) {
	t.Parallel()
	if len(riskaccept.Risks("codex", runtime.GOOS)) == 0 {
		t.Skipf("codex has no risks to accept on %s, so no acceptance can stand in for its scout guard", runtime.GOOS)
	}
	w := newWorld(t)
	w.proveGuard()
	w.seedScoutGuard(defaultFleets...)
	w.writeCue("hook working")
	w.start()
	w.withdrawRisks("work", "codex")
	code, body := w.post(w.scoutLaunch("codex", "scoutrepo"))
	if code != http.StatusConflict || !strings.Contains(strings.ToLower(body), "codex") {
		t.Errorf("POST /api/ships scout on codex = %d %s, want 409 naming codex", code, body)
	}
	acceptRisks(t, w.home)
	if ship := w.launch(w.scoutLaunch("codex", "scoutrepo")); w.record(ship.Session).env["ADMIRAL_SCOUT"] == "" {
		t.Error("the accepted codex scout has no ADMIRAL_SCOUT")
	}
}

// admiral crew launch reads ADMIRAL_SCOUT from the scout ship's environment: a codex boat, with no proven scout guard, needs
// the fleet's acceptance of codex's risks, and a claude boat does not.
func TestACrewBoatFromAScoutNeedsTheScoutGuardOrAcceptedRisks(t *testing.T) {
	t.Parallel()
	if len(riskaccept.Risks("codex", runtime.GOOS)) == 0 {
		t.Skipf("codex has no risks to accept on %s, so no acceptance can stand in for its scout guard", runtime.GOOS)
	}
	w := newWorld(t)
	w.proveGuard()
	w.seedScoutGuard(defaultFleets...)
	w.writeCue("hook working")
	w.start()
	ship := w.launch(w.scoutLaunch("claude", "scoutrepo"))
	w.waitFile(ship.Session, "cues-done")
	scoutDir := w.record(ship.Session).env["ADMIRAL_SCOUT"]
	if scoutDir == "" {
		t.Fatal("the scout ship has no ADMIRAL_SCOUT, so the boat below would not be a scout's")
	}
	dir := w.checkout("boatdir")
	env := []string{"ADMIRAL_SHIP=" + ship.Session, "ADMIRAL_AUTOPILOT=1", "ADMIRAL_SCOUT=" + scoutDir}

	w.withdrawRisks("work", "codex")
	codex := []string{"crew", "launch", "--dir", dir, "--name", "other", "--harness", "codex", "--", "hi"}
	r := w.admiralWith(cliOpts{env: env}, codex...)
	w.expectExit(r, 1, "a scout's crew boat on codex")
	if msg := strings.ToLower(r.stderr); !strings.Contains(msg, "scout") || !strings.Contains(msg, "codex") {
		t.Errorf("stderr = %q, want it to refuse the scout's codex boat", r.stderr)
	}
	acceptRisks(t, w.home)
	w.expectExit(w.admiralWith(cliOpts{env: env}, codex...), 0, "a scout's crew boat on an accepted codex")
	w.expectExit(w.admiralWith(cliOpts{env: env}, "crew", "launch", "--dir", dir, "--name", "mate", "--", "hi"), 0, "a scout's crew boat on claude")
}

func countExit2(handlers [][3]string) int {
	n := 0
	for _, h := range handlers {
		if h[2] == "admiral guard pretooluse" && h[1] == "2" {
			n++
		}
	}
	return n
}
