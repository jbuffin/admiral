// A moored ship's "Ready to merge" entry, marked seen over HTTP and served back as ready_seen.
package ships

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
)

// restarted is a second service on f's home, as Admiral is after a restart.
func (f *mooredFixture) restarted(t *testing.T, g *pollGitHub) *mooredFixture {
	t.Helper()
	next := mooredService(t, map[string]*pollGitHub{"work": g})
	st, err := state.Open(f.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	next.home, next.s.State, next.s.Launcher.Home = f.home, st, f.home
	next.s.Host = sessionhost.New("no-such-tmux", filepath.Join(f.home, "tmux.sock"))
	return next
}

func (f *mooredFixture) readySeen(session, mooredAt string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/ships/"+session+"/ready-seen", strings.NewReader(`{"moored_at":"`+mooredAt+`"}`))
	req.Header.Set("Content-Type", "application/json")
	f.mux.ServeHTTP(rec, req)
	return rec
}

func (f *mooredFixture) mooredAt(t *testing.T, name string) string {
	t.Helper()
	at, _ := f.listed(t)[name]["moored_at"].(string)
	if at == "" {
		t.Fatalf("%s serves no moored_at", name)
	}
	return at
}

func (f *mooredFixture) wantReadySeen(t *testing.T, name string, want bool, when string) {
	t.Helper()
	sh, ok := f.listed(t)[name]
	if !ok {
		t.Fatalf("%s: %s is not listed", when, name)
	}
	if got, _ := sh["ready_seen"].(bool); got != want {
		t.Fatalf("%s: %s ready_seen = %v, want %v (ship %v)", when, name, got, want, sh)
	}
}

// seenReadyShip is a polled, ready moored ship whose entry has just been marked seen.
func seenReadyShip(t *testing.T) (*mooredFixture, *pollGitHub, string) {
	t.Helper()
	g := &pollGitHub{}
	g.set(prSeven, readyStatus())
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	session := f.moor(t, "Saltpaw", "work", prSeven)
	f.s.PollMoored(context.Background())
	if rec := f.readySeen(session, f.mooredAt(t, "Saltpaw")); rec.Code != http.StatusNoContent {
		t.Fatalf("ready-seen of a ready moored ship = %d %s, want 204", rec.Code, rec.Body)
	}
	f.wantReadySeen(t, "Saltpaw", true, "right after marking")
	return f, g, session
}

func TestReadySeenMarksOnlyTheShipItNames(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{}
	g.set(prSeven, readyStatus())
	g.set(prNine, readyStatus())
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	session := f.moor(t, "Saltpaw", "work", prSeven)
	f.moor(t, "Nelson", "work", prNine)
	f.s.PollMoored(context.Background())
	f.wantReadySeen(t, "Saltpaw", false, "before marking")

	if rec := f.readySeen(session, f.mooredAt(t, "Saltpaw")); rec.Code != http.StatusNoContent {
		t.Fatalf("ready-seen = %d %s, want 204", rec.Code, rec.Body)
	}
	f.wantReadySeen(t, "Saltpaw", true, "after marking")
	f.wantReadySeen(t, "Nelson", false, "after marking the other ship")
	if got := f.listed(t)["Saltpaw"]; got["status"] != "moored" || got["stack_ready"] != true {
		t.Errorf("a seen ship = status %v stack_ready %v, want still moored and ready", got["status"], got["stack_ready"])
	}
}

func TestReadySeenIsRefusedForAnythingButTheCurrentReadyMooring(t *testing.T) {
	t.Parallel()
	notReady := readyStatus()
	notReady.Checks, notReady.MergeState = "PENDING", "BLOCKED"
	for _, c := range []struct {
		name     string
		status   moor.Status
		review   bool
		mooredAt string // empty sends the served one
	}{
		{"a stale moored_at", readyStatus(), false, "2020-01-01T00:00:00Z"},
		{"a ship that is not ready", notReady, false, ""},
		{"a reviewing ship", readyStatus(), true, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			g := &pollGitHub{}
			g.set(prSeven, c.status)
			f := mooredService(t, map[string]*pollGitHub{"work": g})
			session := "saltpaw"
			if c.review {
				f.moorReviewing(t, "Saltpaw", "work", []string{prSeven}, prSeven)
			} else {
				f.moor(t, "Saltpaw", "work", prSeven)
			}
			f.s.PollMoored(context.Background())
			at := c.mooredAt
			if at == "" {
				at = f.mooredAt(t, "Saltpaw")
			}
			if rec := f.readySeen(session, at); rec.Code != http.StatusConflict {
				t.Errorf("ready-seen of %s = %d %s, want 409", c.name, rec.Code, rec.Body)
			}
			f.wantReadySeen(t, "Saltpaw", false, "after a refused mark")
		})
	}
}

func TestReadySeenOfAnUnknownShipAnswers404NamingIt(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	rec := f.readySeen("no-such-ship", "2026-12-01T10:00:00Z")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no-such-ship") || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Errorf("ready-seen of an unknown ship = %d %s, want 404 with a JSON error naming it", rec.Code, rec.Body)
	}
}

func TestReadySeenSurvivesARestartThroughTheWindowBeforeTheFirstPoll(t *testing.T) {
	t.Parallel()
	f, g, _ := seenReadyShip(t)

	after := f.restarted(t, g)
	// Reading the list before the poll gives any clean-up its chance to drop the mark too early.
	if got := after.listed(t)["Saltpaw"]; got["polled_at"] != nil && got["polled_at"] != "" {
		t.Fatalf("polled_at = %v before the first poll, want empty", got["polled_at"])
	}
	after.listed(t)
	after.s.PollMoored(context.Background())
	after.wantReadySeen(t, "Saltpaw", true, "after a restart and the first poll")

	again := after.restarted(t, g)
	again.s.PollMoored(context.Background())
	again.wantReadySeen(t, "Saltpaw", true, "after a second restart")
}

func TestReadySeenIsForgottenOnceTheShipIsPolledNotReady(t *testing.T) {
	t.Parallel()
	f, g, _ := seenReadyShip(t)
	blocked := readyStatus()
	blocked.Checks, blocked.MergeState = "PENDING", "BLOCKED"
	g.set(prSeven, blocked)
	f.s.PollMoored(context.Background())
	f.wantReadySeen(t, "Saltpaw", false, "polled not ready")

	g.set(prSeven, readyStatus())
	f.s.PollMoored(context.Background())
	f.wantReadySeen(t, "Saltpaw", false, "ready again")

	after := f.restarted(t, g)
	after.s.PollMoored(context.Background())
	after.wantReadySeen(t, "Saltpaw", false, "ready again, after a restart")
}

func TestReadySeenHoldsWhileGitHubHasNotSaidWhetherTheStackMerges(t *testing.T) {
	t.Parallel()
	f, g, _ := seenReadyShip(t)
	unknown := readyStatus()
	unknown.Mergeable, unknown.MergeState = "UNKNOWN", "UNKNOWN"
	g.set(prSeven, unknown)
	f.s.PollMoored(context.Background())
	f.wantReadySeen(t, "Saltpaw", true, "polled with mergeability unknown")

	g.set(prSeven, readyStatus())
	f.s.PollMoored(context.Background())
	f.wantReadySeen(t, "Saltpaw", true, "ready again after unknown")
	if got := f.listed(t)["Saltpaw"]; got["stack_ready"] != true {
		t.Errorf("stack_ready = %v, want true", got["stack_ready"])
	}

	// A failing check the base does not require leaves a PR ready, so it is no refusal while the rest is unknown.
	optional := unknown
	optional.Checks = "FAILURE"
	g.set(prSeven, optional)
	f.s.PollMoored(context.Background())
	f.wantReadySeen(t, "Saltpaw", true, "unknown with a failing check")

	// An unknown answer that also names a real refusal is a definite not-ready.
	unknown.Review = "CHANGES_REQUESTED"
	g.set(prSeven, unknown)
	f.s.PollMoored(context.Background())
	f.wantReadySeen(t, "Saltpaw", false, "unknown with changes requested")
}

func TestReadySeenStaysAsStoredWhenItCannotBeCleared(t *testing.T) {
	t.Parallel()
	f, g, _ := seenReadyShip(t)
	if err := os.Chmod(f.home, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.home, 0o700) })
	blocked := readyStatus()
	blocked.Checks, blocked.MergeState = "PENDING", "BLOCKED"
	g.set(prSeven, blocked)
	f.s.PollMoored(context.Background())
	f.wantReadySeen(t, "Saltpaw", true, "the store could not be written")

	if err := os.Chmod(f.home, 0o700); err != nil {
		t.Fatal(err)
	}
	f.restarted(t, g).wantReadySeen(t, "Saltpaw", true, "after a restart, as stored")
}

func TestReadySeenDoesNotWriteThroughAPlantedLink(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{}
	g.set(prSeven, readyStatus())
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	session := f.moor(t, "Saltpaw", "work", prSeven)
	f.s.PollMoored(context.Background())
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(f.home, "ready-seen.json.tmp")); err != nil {
		t.Fatal(err)
	}

	if rec := f.readySeen(session, f.mooredAt(t, "Saltpaw")); rec.Code != http.StatusNoContent {
		t.Fatalf("ready-seen = %d %s, want 204", rec.Code, rec.Body)
	}
	if got, err := os.ReadFile(victim); err != nil || string(got) != "untouched" {
		t.Errorf("the linked file = %q (%v), want untouched", got, err)
	}
	f.restarted(t, g).wantReadySeen(t, "Saltpaw", true, "after a restart")
}

func TestReadySeenBelongsToOneMooring(t *testing.T) {
	t.Parallel()
	f, g, session := seenReadyShip(t)
	old := f.mooredAt(t, "Saltpaw")
	rec := moor.Record{Name: "Saltpaw", Session: session, Fleet: "work", Harness: "claude", Checkout: "/src/widgets",
		PRs: []string{prSeven}, Resume: resumeText, MooredAt: time.Now().Add(time.Hour).UTC().Truncate(time.Second)}
	if err := moor.Write(f.home, rec); err != nil {
		t.Fatal(err)
	}

	after := f.restarted(t, g)
	after.s.PollMoored(context.Background())
	if at := after.mooredAt(t, "Saltpaw"); at == old {
		t.Fatalf("moored_at = %s, want the new mooring's", at)
	}
	after.wantReadySeen(t, "Saltpaw", false, "moored again")
	if res := after.readySeen(session, old); res.Code != http.StatusConflict {
		t.Errorf("ready-seen with the earlier mooring's moored_at = %d %s, want 409", res.Code, res.Body)
	}
}

func TestReadySeenLeavesNothingBehindForAShipThatLeftTheList(t *testing.T) {
	t.Parallel()
	f, g, session := seenReadyShip(t)
	at := f.mooredAt(t, "Saltpaw")
	if rec := f.post("/api/ships/" + session + "/stop"); rec.Code != http.StatusOK {
		t.Fatalf("stop = %d %s", rec.Code, rec.Body)
	}
	f.listed(t)
	f.s.PollMoored(context.Background())

	// The same name moored at the same second: only a leftover mark could make it read as seen.
	when, err := time.Parse(time.RFC3339, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := moor.Write(f.home, moor.Record{Name: "Saltpaw", Session: session, Fleet: "work", Harness: "claude",
		Checkout: "/src/widgets", PRs: []string{prSeven}, Resume: resumeText, MooredAt: when}); err != nil {
		t.Fatal(err)
	}
	after := f.restarted(t, g)
	after.s.PollMoored(context.Background())
	after.wantReadySeen(t, "Saltpaw", false, "a ship gone and back")
}
