package attention_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/attention"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/ships"
)

// viewWithToken posts the way the native app does, through /api/v1 with a bearer token (the rig fakes the token check with a header).
func (v *viewRig) viewWithToken() {
	v.t.Helper()
	req, err := http.NewRequest(http.MethodPost, v.http+"/api/v1/inbox/viewed", nil)
	if err != nil {
		v.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer fake-token-1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		v.t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		v.t.Fatalf("POST /api/v1/inbox/viewed = %d, want 204", res.StatusCode)
	}
}

func TestViewingWithABearerTokenClearsTheBadgeOfTheWindowAndTheAppAndAnItemRaisesBoth(t *testing.T) {
	v := newViewRig(t, t.TempDir(), nil, []inbox.Item{question("1")})
	app, _ := v.connect(true)
	window := v.window()
	wantCounts(t, app, 1, 1, "app on connect")
	wantCounts(t, window, 1, 1, "window on connect")
	v.viewWithToken()
	wantCounts(t, app, 1, 0, "app after the app viewed")
	wantCounts(t, window, 1, 0, "window after the app viewed")
	v.setItems([]inbox.Item{question("1"), question("2")})
	wantCounts(t, app, 2, 1, "app after a new item")
	wantCounts(t, window, 2, 1, "window after a new item")
	v.view()
	wantCounts(t, app, 2, 0, "app after the window viewed")
}

func TestABearerClientOnTheUnversionedSocketGetsThisAdmiralsBadge(t *testing.T) {
	g := newGroupRig(t, t.TempDir(), []ships.Ship{unknownStop("a")}, []inbox.Item{question("1")}, aID)
	g.remote = nil
	g.connected(station(aID, theirs))
	srv := httptest.NewServer((&server.Server{Hub: g.hub, Modules: []server.Module{g.svc},
		Bearer: func(r *http.Request) bool { return r.Header.Get("Authorization") != "" },
	}).Handler())
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer fake-token-1"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	wantCounts(t, conn, 2, 1, "a bearer client on /ws, the station's entry left out")
}

func TestBadgeIsTheEntriesNotYetViewedOfTheListsItIsGivenAndReadsTheStationsLive(t *testing.T) {
	g := newGroupRig(t, t.TempDir(), nil, []inbox.Item{question("1")}, aID)
	g.connected(station(aID, theirs))
	ships0, items := []ships.Ship{unknownStop("a"), stoppedAt("b", polledAt)}, []inbox.Item{question("1"), question("2")}
	if got := g.svc.Badge(ships0, items); got != 4 {
		t.Errorf("before viewing, Badge = %d, want 4: two items, the stop with a time (not the one without) and the station's entry", got)
	}
	g.view()
	if got := g.svc.Badge(ships0, items); got != 2 {
		t.Errorf("after viewing, Badge = %d, want 2: the second item and the stop with a time, which the rig's lists did not hold", got)
	}
	// Asking about other lists forgets nothing.
	if got := g.svc.Badge(nil, nil); got != 0 {
		t.Errorf("with empty lists Badge = %d, want 0", got)
	}
	if got := g.svc.Badge(ships0, items); got != 2 {
		t.Errorf("after asking about empty lists, Badge = %d, want 2: asking marked or forgot nothing", got)
	}
	g.pair()
	g.connected()
	if got := g.svc.Badge(nil, []inbox.Item{question("1")}); got != 0 {
		t.Errorf("once the station left, Badge of the viewed item = %d, want 0", got)
	}
	g.pair(aID)
	g.connected(station(aID, theirs))
	if got := g.svc.Badge(nil, []inbox.Item{question("1")}); got != 1 {
		t.Errorf("once the station is back, Badge = %d, want 1: its entry left the count, so it is new again", got)
	}
}

func TestTheViewedPostCallsTheMovedHookAfterMarkingAndALocalChangeDoesNot(t *testing.T) {
	v := newViewRig(t, t.TempDir(), nil, []inbox.Item{question("1")})
	var calls atomic.Int32
	badges := make(chan int, 4)
	v.svc.Moved = func() {
		calls.Add(1)
		// Read the badge from the hook: it runs with no lock held and after the marks.
		badges <- v.svc.Badge(nil, []inbox.Item{question("1")})
	}
	v.setItems([]inbox.Item{question("1"), question("2")})
	v.setShips([]ships.Ship{stoppedAt("a", polledAt)})
	if got := calls.Load(); got != 0 {
		t.Fatalf("a ships or inbox change called the hook %d times, want 0", got)
	}
	v.setKnown(false)
	v.view()
	if got := calls.Load(); got != 0 {
		t.Fatalf("a viewed POST before the lists are known called the hook %d times, want 0", got)
	}
	v.setKnown(true)
	done := make(chan struct{})
	go func() { v.view(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the viewed POST never returned: the hook ran under the service's lock, or never ran")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("a viewed POST called the hook %d times, want 1", got)
	}
	if got := <-badges; got != 0 {
		t.Errorf("the hook saw badge %d for a viewed item, want 0: it runs after the marks are made", got)
	}
}

func TestAStationsEntriesComingOrGoingBroadcastAndCallTheMovedHook(t *testing.T) {
	g := newGroupRig(t, t.TempDir(), nil, []inbox.Item{question("1")}, aID)
	var calls atomic.Int32
	g.svc.Moved = func() { calls.Add(1) }
	app, _ := g.connect(true)
	wantCounts(t, app, 1, 1, "on connect")
	g.mu.Lock()
	g.remote = []attention.Remote{station(aID, theirs)}
	g.mu.Unlock()
	g.svc.RemoteChanged()
	wantCounts(t, app, 2, 2, "after a station's entry came")
	if got := calls.Load(); got != 1 {
		t.Errorf("the Moved hook ran %d times, want 1", got)
	}
}
