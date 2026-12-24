// Auto-merge: the engineer's flag on a ship, and the poll landing a ready pull request for it.
package ships

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/testexe"
)

const autoControl = "https://github.com/acme/gadgets/pull/1"

func (f *mooredFixture) moorAuto(t *testing.T, name, fleet string, prs ...string) string {
	t.Helper()
	session := strings.ToLower(name)
	rec := moor.Record{Name: name, Session: session, Fleet: fleet, Harness: "claude", Checkout: "/src/widgets", PRs: prs,
		AutoMerge: true, MooredAt: time.Now().UTC().Truncate(time.Second)}
	if err := moor.Write(f.home, rec); err != nil {
		t.Fatal(err)
	}
	f.launched(t, session)
	return session
}

// launched is the server's own note of the ship's first launch, which a real launch makes.
func (f *mooredFixture) launched(t *testing.T, session string) {
	t.Helper()
	if err := f.s.State.SetFirstLaunch(session, firstLaunch); err != nil {
		t.Fatal(err)
	}
}

var firstLaunch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// ownStatus is a ready PR the ship opened: the fleet's gh user wrote it after the first launch.
func ownStatus() moor.Status {
	st := readyStatus()
	st.Author, st.Viewer, st.CreatedAt = viewer, viewer, firstLaunch.Add(time.Hour)
	return st
}

// autoRig has a flagged, ready control ship in its own fleet: once it lands, the same poll has decided about the others.
func autoRig(t *testing.T, details map[string]moor.Detail) (*mooredFixture, *pollGitHub, *pollGitHub) {
	t.Helper()
	g := &pollGitHub{detail: details, method: "squash"}
	control := &pollGitHub{}
	control.set(autoControl, ownStatus())
	f := mooredService(t, map[string]*pollGitHub{"work": g, "home": control})
	f.moorAuto(t, "Control", "home", autoControl)
	t.Cleanup(f.s.landings.Wait)
	return f, g, control
}

func pollAndAwaitControl(t *testing.T, f *mooredFixture, control *pollGitHub) {
	t.Helper()
	f.s.PollMoored(context.Background())
	waitUntil(t, "the flagged, ready control ship to be merged by the poll", func() bool { return len(control.mergeLog()) > 0 })
	f.s.landings.Wait()
}

func wantMerges(t *testing.T, g *pollGitHub, want ...string) {
	t.Helper()
	got := g.mergeLog()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("merges = %q, want %q", got, want)
	}
}

func pendingStatus() moor.Status {
	st := ownStatus()
	st.Checks, st.MergeState = "PENDING", "BLOCKED"
	return st
}

func TestAutoMergePollLandsAReadyPRWithTheRepoDefaultMethod(t *testing.T) {
	t.Parallel()
	f, g, _ := autoRig(t, nil)
	g.set(prSeven, ownStatus())
	session := f.moorAuto(t, "Nelson", "work", prSeven)

	f.s.PollMoored(context.Background())

	waitUntil(t, "the poll's merge", func() bool { return len(g.mergeLog()) > 0 })
	waitUntil(t, "the merge to finish", func() bool {
		if !f.s.startMerge(session) {
			return false
		}
		f.s.endMerge(session)
		return true
	})
	wantMerges(t, g, "pr "+prSeven+" squash")
	got := f.events(t, session, "merged")
	if len(got) != 1 || got[0]["auto"] != true {
		t.Errorf("merged records = %v, want one marked auto", got)
	}
}

func TestAutoMergePollLandsOnlyWhatIsReady(t *testing.T) {
	t.Parallel()
	seven, nine := layerURL(7), layerURL(9)
	conflicting := ownStatus()
	conflicting.ConflictsWithBase = "main"
	for name, c := range map[string]struct {
		details map[string]moor.Detail
		layers  []moor.Status
		want    []string
	}{
		"a ready stack lands whole":                   {stackedDetails(2), []moor.Status{ownStatus(), ownStatus()}, []string{"stack 4 squash"}},
		"a stack with an unready layer waits":         {stackedDetails(2), []moor.Status{ownStatus(), pendingStatus()}, nil},
		"a stack with a failing optional check waits": {stackedDetails(2), []moor.Status{ownStatus(), withChecks("FAILURE", "UNSTABLE")}, nil},
		"a stack conflicting with its base waits":     {stackedDetails(2), []moor.Status{ownStatus(), conflicting}, nil},
		"independent PRs land only the ready one":     {independentDetails(2), []moor.Status{pendingStatus(), ownStatus()}, []string{"pr " + nine + " squash"}},
		"chained PRs wait":                            {chainedDetails(2), []moor.Status{ownStatus(), ownStatus()}, nil},
		"an unreadable shape waits":                   {nil, []moor.Status{ownStatus(), ownStatus()}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f, g, control := autoRig(t, c.details)
			g.set(seven, c.layers[0])
			g.set(nine, c.layers[1])
			if c.details == nil {
				g.detailErr = errors.New("the query failed")
			}
			f.moorAuto(t, "Nelson", "work", seven, nine)

			pollAndAwaitControl(t, f, control)

			if len(c.want) > 0 {
				waitUntil(t, "the merge", func() bool { return len(g.mergeLog()) >= len(c.want) })
			}
			wantMerges(t, g, c.want...)
		})
	}
}

func TestAutoMergePollLeavesAShipWithTheFlagOffOrReviewing(t *testing.T) {
	t.Parallel()
	f, g, control := autoRig(t, nil)
	g.set(prSeven, ownStatus())
	g.set(prNine, ownStatus())
	f.launched(t, f.moor(t, "Nelson", "work", prSeven))
	f.launched(t, "drake")
	if err := moor.Write(f.home, moor.Record{Name: "Drake", Session: "drake", Fleet: "work", Harness: "claude", Checkout: "/src/widgets",
		PRs: []string{prNine}, Reviewing: []string{prNine}, AutoMerge: true, MooredAt: time.Now().UTC().Truncate(time.Second)}); err != nil {
		t.Fatal(err)
	}

	pollAndAwaitControl(t, f, control)

	wantMerges(t, g)
}

func TestAutoMergePollSkipsAShipWhoseMergeSlotIsBusy(t *testing.T) {
	t.Parallel()
	f, g, control := autoRig(t, nil)
	g.set(prSeven, ownStatus())
	session := f.moorAuto(t, "Nelson", "work", prSeven)
	if !f.s.startMerge(session) {
		t.Fatal("the slot was already taken")
	}

	pollAndAwaitControl(t, f, control)
	wantMerges(t, g)

	f.s.endMerge(session)
	f.s.PollMoored(context.Background())
	waitUntil(t, "the merge once the slot is free", func() bool { return len(g.mergeLog()) == 1 })
}

func TestAutoMergePollDoesNotRetryAFailedMergeUntilTheStatusChanges(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{mergeErr: errors.New("base branch policy prohibits it")}
	g.set(prSeven, ownStatus())
	control := &pollGitHub{}
	control.set(autoControl, pendingStatus())
	f := mooredService(t, map[string]*pollGitHub{"work": g, "home": control})
	f.moorAuto(t, "Control", "home", autoControl)
	session := f.moorAuto(t, "Nelson", "work", prSeven)
	t.Cleanup(f.s.landings.Wait)

	f.s.PollMoored(context.Background())
	waitUntil(t, "the first attempt", func() bool { return len(g.mergeLog()) == 1 })
	waitUntil(t, "the attempt to finish", func() bool {
		if !f.s.startMerge(session) {
			return false
		}
		f.s.endMerge(session)
		return true
	})

	control.set(autoControl, ownStatus())
	pollAndAwaitControl(t, f, control)
	if n := len(g.mergeLog()); n != 1 {
		t.Errorf("attempts with an unchanged status = %d, want 1", n)
	}
	if _, ok := f.ship(t, "Nelson"); !ok {
		t.Fatal("the ship is gone after a failed merge, want it still moored")
	}

	changed := ownStatus()
	changed.MergeState = "HAS_HOOKS"
	g.set(prSeven, changed)
	f.s.PollMoored(context.Background())
	waitUntil(t, "a second attempt once the status changed", func() bool { return len(g.mergeLog()) == 2 })
}

func ownAt(head string) moor.Status {
	st := ownStatus()
	st.Head = head
	return st
}

// mergeTokenOnly stands in for the server's guard: the engineer's request carries the token.
func mergeTokenOnly(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Admiral-Merge-Token") != "fake-token-merge" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func guardedMux(s *Service) *http.ServeMux {
	s.MergeGuard = mergeTokenOnly
	mux := http.NewServeMux()
	s.Routes(mux)
	return mux
}

func serveWithToken(mux *http.ServeMux, method, path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("X-Admiral-Merge-Token", token)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func toggle(mux *http.ServeMux, session, body string) *httptest.ResponseRecorder {
	return serveWithToken(mux, "PUT", "/api/ships/"+session+"/auto-merge", body, "fake-token-merge")
}

// listedAutoMerge is each listed ship's auto_merge by session, failing on a ship that does not carry the field.
func listedAutoMerge(t *testing.T, mux *http.ServeMux) map[string]bool {
	t.Helper()
	rec := serveWithToken(mux, "GET", "/api/ships", "", "")
	var body struct {
		Ships []map[string]any `json:"ships"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("GET /api/ships = %d %s", rec.Code, rec.Body)
	}
	out := map[string]bool{}
	for _, sh := range body.Ships {
		on, ok := sh["auto_merge"].(bool)
		if !ok {
			t.Fatalf("ship %v carries no boolean auto_merge: %v", sh["session"], sh)
		}
		out[sh["session"].(string)] = on
	}
	return out
}

func wantToggled(t *testing.T, rec *httptest.ResponseRecorder, on bool) {
	t.Helper()
	var got struct {
		AutoMerge *bool `json:"auto_merge"`
	}
	if rec.Code != http.StatusOK && rec.Code != http.StatusAccepted {
		t.Fatalf("PUT auto-merge = %d %s, want success", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.AutoMerge == nil || *got.AutoMerge != on {
		t.Fatalf("PUT auto-merge answered %s, want auto_merge %v", rec.Body, on)
	}
}

func TestAutoMergeToggleOnAMooredShipIsStoredAndAsksForAPoll(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	session := f.moor(t, "Nelson", "work", prSeven)
	mux := guardedMux(f.s)
	if got := listedAutoMerge(t, mux); got[session] {
		t.Fatalf("a ship nobody turned on lists auto_merge true")
	}

	wantToggled(t, toggle(mux, session, `{"on":true}`), true)

	if !listedAutoMerge(t, mux)[session] || !f.records(t)[0].AutoMerge {
		t.Errorf("after turning on: listed %v, record %+v; want both on", listedAutoMerge(t, mux)[session], f.records(t)[0])
	}
	select {
	case <-f.s.kickChan():
	default:
		t.Errorf("turning auto-merge on asked for no poll")
	}

	wantToggled(t, toggle(mux, session, `{"on":false}`), false)
	if listedAutoMerge(t, mux)[session] || f.records(t)[0].AutoMerge {
		t.Errorf("after turning off the flag is still on")
	}
}

func TestAutoMergeToggleRefusals(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	session := f.moor(t, "Nelson", "work", prSeven)
	reviewing := f.moorReviewing(t, "Drake", "work", []string{prNine}, prNine)
	mux := guardedMux(f.s)
	for name, c := range map[string]struct {
		session, body, token string
		status               int
	}{
		"without the merge token":   {session, `{"on":true}`, "", http.StatusForbidden},
		"an unknown ship":           {"nosuchship", `{"on":true}`, "fake-token-merge", http.StatusNotFound},
		"a review-only moored ship": {reviewing, `{"on":true}`, "fake-token-merge", http.StatusConflict},
		"a body that is not JSON":   {session, `on`, "fake-token-merge", http.StatusBadRequest},
	} {
		rec := serveWithToken(mux, "PUT", "/api/ships/"+c.session+"/auto-merge", c.body, c.token)
		// the mux's own 404 is plain text: the route's refusals are JSON or the guard's
		if rec.Code != c.status || (c.status == http.StatusNotFound && !json.Valid(rec.Body.Bytes())) {
			t.Errorf("%s: PUT = %d %s, want %d", name, rec.Code, rec.Body, c.status)
		}
	}
	for s, on := range listedAutoMerge(t, mux) {
		if on {
			t.Errorf("ship %s was turned on by a refused request", s)
		}
	}
}

func TestAutoMergeLaunchNeedsTheMergeTokenAndAutopilot(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 3)
	mux := guardedMux(r.s)
	body := func(autopilot bool) string {
		b, _ := json.Marshal(map[string]any{"fleet": "work", "harness": "claude", "dir": r.checkout, "model": "opus",
			"skill": map[string]any{"kind": "none"}, "text": "go", "autopilot": autopilot, "auto_merge": true})
		return string(b)
	}

	if rec := serveWithToken(mux, "POST", "/api/ships", body(true), ""); rec.Code != http.StatusForbidden {
		t.Errorf("launch without the merge token = %d %s, want 403", rec.Code, rec.Body)
	}
	if rec := serveWithToken(mux, "POST", "/api/ships", body(false), "fake-token-merge"); rec.Code != http.StatusBadRequest {
		t.Errorf("auto_merge without autopilot = %d %s, want 400", rec.Code, rec.Body)
	}
	if got := listedAutoMerge(t, mux); len(got) != 0 {
		t.Fatalf("ships after the refused launches = %v, want none", got)
	}

	rec := serveWithToken(mux, "POST", "/api/ships", body(true), "fake-token-merge")
	if rec.Code != http.StatusCreated {
		t.Fatalf("launch with the token and autopilot = %d %s, want 201", rec.Code, rec.Body)
	}
	waitUntil(t, "the launched ship listed with auto_merge", func() bool {
		_ = r.s.Host.Sync(context.Background())
		got := listedAutoMerge(t, mux)
		for _, on := range got {
			return on
		}
		return false
	})
}

func TestAutoMergeSurvivesAWakeAndTheNextMooring(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.moored(t, 0)
	mux := guardedMux(r.s)
	wantToggled(t, toggle(mux, "saltpaw", `{"on":true}`), true)

	if _, lerr := r.s.Wake(context.Background(), "saltpaw", "also check the docs"); lerr != nil {
		t.Fatalf("Wake = %v", lerr)
	}
	r.started(t, 1)
	waitUntil(t, "the woken ship listed with auto_merge", func() bool {
		_ = r.s.Host.Sync(context.Background())
		return listedAutoMerge(t, mux)["saltpaw"]
	})

	r.exitAndMoor(t)

	waitUntil(t, "the ship moored again with auto_merge", func() bool {
		_ = r.s.Host.Sync(context.Background())
		recs, err := moor.List(r.home)
		return err == nil && len(recs) == 1 && recs[0].AutoMerge && listedAutoMerge(t, mux)["saltpaw"]
	})
}

func TestAutoMergeOnALiveShipSurvivesTheHandToCommodore(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	r.mux = guardedMux(r.s)
	wantToggled(t, toggle(r.mux, "saltpaw", `{"on":true}`), true)
	waitUntil(t, "the live ship listed with auto_merge", func() bool {
		_ = r.s.Host.Sync(context.Background())
		return listedAutoMerge(t, r.mux)["saltpaw"]
	})

	// The rig names its session as only a relaunch does, so its launch leaves no stamp.
	first := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	if err := r.s.State.SetFirstLaunch("saltpaw", first); err != nil {
		t.Fatal(err)
	}
	ref := r.queue(t, `{"kind":"issue"}`)
	writeRef(t, ref, "https://github.com/Acme/Widgets/issues/9\n")
	r.endTurn(t)
	r.started(t, 2)

	waitUntil(t, "the relaunched ship", func() bool { return r.options(t, "saltpaw")["skill-kind"] == "commodore" })
	if !listedAutoMerge(t, r.mux)["saltpaw"] {
		t.Errorf("the relaunched ship lost auto_merge")
	}
	if got, ok := r.s.State.FirstLaunch("saltpaw"); !ok || !got.Equal(first) {
		t.Errorf("the relaunched ship's first launch = %v, %v; want %v", got, ok, first)
	}
}

func TestAutoMergeEntriesLastOnlyAsLongAsTheShip(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	moored := f.moorAuto(t, "Nelson", "work", prSeven)
	for _, session := range []string{moored, "gone"} {
		f.launched(t, session)
		if err := f.s.State.SetAutoMerge(session, true); err != nil {
			t.Fatal(err)
		}
		if err := f.s.State.SetCommitmentKey(session, "commitment:c1"); err != nil {
			t.Fatal(err)
		}
	}
	// A ship launched with the switch off may hold a commitment key and nothing else.
	if err := f.s.State.SetCommitmentKey("keyonly", "commitment:c1"); err != nil {
		t.Fatal(err)
	}
	has := func(session string) (autoMerge, firstLaunched bool, key string) {
		_, firstLaunched = f.s.State.FirstLaunch(session)
		return f.s.State.AutoMerge(session), firstLaunched, f.s.State.CommitmentKey(session)
	}

	f.s.keep()

	for _, session := range []string{"gone", "keyonly"} {
		if on, first, key := has(session); on || first || key != "" {
			t.Errorf("gone ship %s keeps auto-merge %v, first launch %v, commitment key %q; want none", session, on, first, key)
		}
	}
	if on, first, key := has(moored); !on || !first || key != "commitment:c1" {
		t.Errorf("a moored ship has auto-merge %v, first launch %v, commitment key %q; want all", on, first, key)
	}

	if ended, err := f.s.endMoored(moored, "dismissed"); !ended || err != nil {
		t.Fatalf("endMoored = %v, %v", ended, err)
	}
	if on, first, key := has(moored); on || first || key != "" {
		t.Errorf("an unmoored ship keeps auto-merge %v, first launch %v, commitment key %q; want none", on, first, key)
	}
}

func TestAutoMergeEntriesStayForALaunchTmuxDoesNotListYet(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	f.launched(t, "new")
	f.s.unseen = map[string]time.Time{"new": time.Now()}

	f.s.keep()

	if _, ok := f.s.State.FirstLaunch("new"); !ok {
		t.Error("a launched ship not yet listed lost its first launch")
	}
}

// A ship can run tmux set-option on itself, so no option may turn auto-merge on.
func TestAutoMergeIgnoresATmuxOptionTheShipSetOnItself(t *testing.T) {
	t.Parallel()
	f, g, control := autoRig(t, nil)
	g.set(prSeven, ownStatus())
	f.launched(t, "nelson")
	f.s.moor(context.Background(), sessionhost.Session{Name: "nelson", Options: map[string]string{
		"name": "Nelson", "fleet": "work", "harness": "claude", "dir": "/src/widgets", "auto-merge": "1"}}, []string{prSeven})

	pollAndAwaitControl(t, f, control)

	wantMerges(t, g)
	if listedAutoMerge(t, guardedMux(f.s))["nelson"] {
		t.Errorf("the ship lists auto_merge true from its own tmux option")
	}
}

func TestAutoMergePollNeverTouchesAMixedShipsReviewedPRs(t *testing.T) {
	t.Parallel()
	seven, nine := layerURL(7), layerURL(9)
	for name, c := range map[string]struct {
		details map[string]moor.Detail
		want    []string
	}{
		"its independent own PR lands":                 {independentDetails(2), []string{"pr " + nine + " squash"}},
		"its own PR stacked on a reviewed one waits":   {stackedDetails(2), nil},
		"its own PR chained onto a reviewed one waits": {chainedDetails(2), nil},
	} {
		t.Run(name, func(t *testing.T) {
			f, g, control := autoRig(t, c.details)
			g.set(seven, ownStatus())
			g.set(nine, ownStatus())
			f.launched(t, "drake")
			if err := moor.Write(f.home, moor.Record{Name: "Drake", Session: "drake", Fleet: "work", Harness: "claude", Checkout: "/src/widgets",
				PRs: []string{seven, nine}, Reviewing: []string{seven}, AutoMerge: true, MooredAt: time.Now().UTC().Truncate(time.Second)}); err != nil {
				t.Fatal(err)
			}

			pollAndAwaitControl(t, f, control)

			wantMerges(t, g, c.want...)
		})
	}
}

// A ship names its own PR list and can clear what it reviews, so only GitHub's answer says a PR is its own.
func TestAutoMergePollLandsOnlyPRsTheShipOpened(t *testing.T) {
	t.Parallel()
	theirs := ownStatus()
	theirs.Author = author
	older := ownStatus()
	older.CreatedAt = firstLaunch.Add(-time.Hour)
	nobody := ownStatus()
	nobody.Author, nobody.Viewer = "", ""
	seven, nine := layerURL(7), layerURL(9)
	for name, c := range map[string]struct {
		details map[string]moor.Detail
		prs     []string
		first   moor.Status
		want    []string
	}{
		"another author's PR":                 {nil, []string{seven}, theirs, nil},
		"a PR opened before the first launch": {nil, []string{seven}, older, nil},
		"a PR with no known author":           {nil, []string{seven}, nobody, nil},
		"a reviewed PR no longer marked so":   {independentDetails(2), []string{seven, nine}, theirs, []string{"pr " + nine + " squash"}},
		"a stack holding another's layer":     {stackedDetails(2), []string{seven, nine}, theirs, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f, g, control := autoRig(t, c.details)
			g.set(seven, c.first)
			g.set(nine, ownStatus())
			f.moorAuto(t, "Nelson", "work", c.prs...)

			pollAndAwaitControl(t, f, control)

			wantMerges(t, g, c.want...)
		})
	}
}

func TestAutoMergePollLeavesAShipTheServerNeverSawLaunch(t *testing.T) {
	t.Parallel()
	f, g, control := autoRig(t, nil)
	g.set(prSeven, ownStatus())
	if err := moor.Write(f.home, moor.Record{Name: "Nelson", Session: "nelson", Fleet: "work", Harness: "claude", Checkout: "/src/widgets",
		PRs: []string{prSeven}, AutoMerge: true, FirstLaunched: "1970-01-01T00:00:00Z", MooredAt: time.Now().UTC().Truncate(time.Second)}); err != nil {
		t.Fatal(err)
	}

	pollAndAwaitControl(t, f, control)

	wantMerges(t, g)
}

// The poll's answer may be old by the time of the merge, so the fresh one is checked too.
func TestAutoMergeRefusesAPRThatIsNotTheShipsOwnOnTheFreshRead(t *testing.T) {
	t.Parallel()
	theirs := ownStatus()
	theirs.Author = author
	g := &pollGitHub{method: "squash"}
	g.set(prSeven, theirs)
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	session := f.moorAuto(t, "Nelson", "work", prSeven)

	_, _, refused := f.s.merge(context.Background(), session, mergeTarget{auto: true})

	if refused == nil || refused.status != http.StatusConflict {
		t.Errorf("refusal = %+v, want 409", refused)
	}
	wantMerges(t, g)
}

func TestAutoMergeLogsARefusalOnce(t *testing.T) {
	t.Parallel()
	f, g, control := autoRig(t, nil)
	log := &lockedLog{}
	f.s.Log = log
	g.set(prSeven, ownStatus())
	g.set(prNine, ownStatus())
	g.detailErr = errors.New("the query failed")
	f.moorAuto(t, "Nelson", "work", prSeven, prNine)

	pollAndAwaitControl(t, f, control)
	control.set(autoControl, ownAt("again"))
	f.s.PollMoored(context.Background())
	f.s.landings.Wait()

	if n := strings.Count(log.String(), "auto-merge"); n != 1 {
		t.Errorf("auto-merge log lines = %d, want 1:\n%s", n, log.String())
	}
}

func TestAutoMergeToggleOffLeavesTheSwitchOnWhenItCannotBeStored(t *testing.T) {
	testexe.NeedFileModes(t)
	t.Parallel()
	f := mooredService(t, nil)
	session := f.moor(t, "Nelson", "work", prSeven)
	mux := guardedMux(f.s)
	wantToggled(t, toggle(mux, session, `{"on":true}`), true)
	dir := filepath.Join(f.home, "moored")
	if err := testexe.ChmodDir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testexe.ChmodDir(dir, 0o700) })

	rec := toggle(mux, session, `{"on":false}`)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("PUT = %d %s, want 500", rec.Code, rec.Body)
	}
	if !listedAutoMerge(t, mux)[session] || !f.records(t)[0].AutoMerge || !f.s.State.AutoMerge(session) {
		t.Errorf("after a failed write the switch is half off: listed %v, record %v, state %v",
			listedAutoMerge(t, mux)[session], f.records(t)[0].AutoMerge, f.s.State.AutoMerge(session))
	}
}

func TestAutoMergeToggleAcceptsAMooredShipThatAlsoReviews(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	session := f.moorReviewing(t, "Drake", "work", []string{prNine}, prSeven, prNine)
	mux := guardedMux(f.s)

	wantToggled(t, toggle(mux, session, `{"on":true}`), true)
}

func TestAutoMergeToggleRefusesALiveReviewOnlyShip(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	mux := guardedMux(r.s)
	if err := r.s.setSessionOptions(context.Background(), "saltpaw", map[string]string{"reviewing": wakePR, "prs": wakePR}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.Host.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	if rec := toggle(mux, "saltpaw", `{"on":true}`); rec.Code != http.StatusConflict {
		t.Errorf("PUT = %d %s, want 409", rec.Code, rec.Body)
	}
	if listedAutoMerge(t, mux)["saltpaw"] {
		t.Errorf("a refused ship lists auto_merge true")
	}
}

func TestMergeLandsOnlyAMixedShipsOwnPR(t *testing.T) {
	t.Parallel()
	seven, nine := layerURL(7), layerURL(9)
	g := &pollGitHub{detail: independentDetails(2), method: "squash"}
	g.set(seven, ownStatus())
	g.set(nine, ownStatus())
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	session := f.moorReviewing(t, "Drake", "work", []string{seven}, seven, nine)
	mux := guardedMux(f.s)
	path := "/api/ships/" + session + "/merge"

	if rec := serveWithToken(mux, "POST", path, `{"pr":"`+seven+`"}`, "fake-token-merge"); rec.Code != http.StatusBadRequest {
		t.Errorf("merge of the reviewed PR = %d %s, want 400", rec.Code, rec.Body)
	}
	if rec := serveWithToken(mux, "POST", path, `{}`, "fake-token-merge"); rec.Code != http.StatusAccepted {
		t.Fatalf("merge = %d %s, want 202", rec.Code, rec.Body)
	}
	wantMerges(t, g, "pr "+nine+" squash")
}

func TestAMixedShipsOwnStackThatConflictsWithItsBaseIsNotMerged(t *testing.T) {
	t.Parallel()
	own, top, theirs := layerURL(7), layerURL(9), layerURL(11)
	details := stackedDetails(2)
	details[theirs] = independentDetails(3)[theirs]
	g := &pollGitHub{detail: details, method: "squash"}
	g.set(own, ownAt("h7"))
	g.set(top, ownAt("top-1"))
	g.set(theirs, ownStatus())
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	ck := &fakeStackChecker{conflicts: true}
	f.s.StackChecker = ck
	session := f.moorReviewing(t, "Drake", "work", []string{theirs}, own, top, theirs)

	rec := serveWithToken(guardedMux(f.s), "POST", "/api/ships/"+session+"/merge", `{}`, "fake-token-merge")

	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "short of Admiral's merge bar") {
		t.Errorf("merge = %d %s, want 409 short of the merge bar", rec.Code, rec.Body)
	}
	if len(ck.requests()) != 1 {
		t.Errorf("base checks = %+v, want one of the own stack", ck.requests())
	}
	wantMerges(t, g)
}
