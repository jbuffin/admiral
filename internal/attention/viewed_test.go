package attention_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/attention"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/ships"
)

// viewRig is a rig whose server keeps viewed state in a home and tells bearer sockets from cookie ones.
type viewRig struct {
	*rig
	hub   *server.Hub
	http  string
	known bool
	probe clientProbe
}

func newViewRig(t *testing.T, home string, sh []ships.Ship, items []inbox.Item) *viewRig {
	t.Helper()
	v := &viewRig{rig: &rig{t: t, ships: sh, items: items}, hub: server.NewHub(), known: true, probe: clientProbe{make(chan *server.Client, 16)}}
	v.svc = &attention.Service{
		Hub:  v.hub,
		Home: home,
		Ships: func() []ships.Ship {
			v.mu.Lock()
			defer v.mu.Unlock()
			return append([]ships.Ship(nil), v.ships...)
		},
		Items: func() []inbox.Item {
			v.mu.Lock()
			defer v.mu.Unlock()
			return append([]inbox.Item(nil), v.items...)
		},
		Ready: func() bool {
			v.mu.Lock()
			defer v.mu.Unlock()
			return v.known
		},
	}
	srv := httptest.NewServer((&server.Server{
		Hub:     v.hub,
		Bearer:  func(r *http.Request) bool { return r.Header.Get("Authorization") != "" },
		Modules: []server.Module{v.svc, v.probe},
	}).Handler())
	t.Cleanup(srv.Close)
	v.http = srv.URL
	v.url = "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/v1"
	return v
}

func (v *viewRig) connect(bearer bool) (*websocket.Conn, *server.Client) {
	v.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	opts := &websocket.DialOptions{}
	if bearer {
		opts.HTTPHeader = http.Header{"Authorization": {"Bearer fake-token-1"}}
	}
	conn, _, err := websocket.Dial(ctx, v.url, opts)
	if err != nil {
		v.t.Fatal(err)
	}
	v.t.Cleanup(func() { _ = conn.CloseNow() })
	select {
	case c := <-v.probe.got:
		return conn, c
	case <-ctx.Done():
		v.t.Fatal("the client never finished connecting")
		return nil, nil
	}
}

func (v *viewRig) window() *websocket.Conn {
	v.t.Helper()
	conn, _ := v.connect(false)
	return conn
}

func (v *viewRig) setKnown(known bool) {
	v.mu.Lock()
	v.known = known
	v.mu.Unlock()
}

func (v *viewRig) view() {
	v.t.Helper()
	res, err := http.Post(v.http+"/api/inbox/viewed", "", nil)
	if err != nil {
		v.t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		v.t.Fatalf("POST /api/inbox/viewed = %d, want 204", res.StatusCode)
	}
}

// rawNext is the next message other than hello, as sent.
func rawNext(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("no message: %v", err)
		}
		var m struct{ Type string }
		_ = json.Unmarshal(data, &m)
		if m.Type != "hello" && m.Type != "watching" {
			return string(data)
		}
	}
}

// wantCounts reads the next message and checks it is an attention message with this count and badge.
func wantCounts(t *testing.T, conn *websocket.Conn, count, badge int, when string) {
	t.Helper()
	data := rawNext(t, conn)
	var m struct {
		Type         string
		Count, Badge *int
	}
	if err := json.Unmarshal([]byte(data), &m); err != nil || m.Type != "attention" || m.Count == nil || m.Badge == nil || *m.Count != count || *m.Badge != badge {
		t.Fatalf("%s: got %s, want attention with count %d and badge %d", when, data, count, badge)
	}
}

func stoppedAt(session, since string) ships.Ship {
	s := needsYou(session)
	s.StopSince = since
	return s
}

const polledAt = "2026-12-01T10:00:00Z"

// Until a moored ship's first poll since boot answers, it reads as neither ready nor responded to.
func TestAViewedMooredShipStaysViewedAcrossARestartThatHasNotPolledYet(t *testing.T) {
	ready := ships.Ship{Session: "r", Status: "moored", StackReady: true, PolledAt: polledAt}
	reReview := ships.Ship{Session: "v", Status: "moored", PolledAt: polledAt, PRs: []moor.PR{{URL: "p1", State: "OPEN", Reviewing: true, Responded: true}}}
	unpolled := []ships.Ship{{Session: "r", Status: "moored"}, {Session: "v", Status: "moored", PRs: []moor.PR{{URL: "p1", State: "OPEN", Reviewing: true}}}}
	home := t.TempDir()
	before := newViewRig(t, home, []ships.Ship{ready, reReview}, nil)
	conn := before.window()
	wantCounts(t, conn, 2, 2, "on connect")
	before.view()
	wantCounts(t, conn, 2, 0, "after viewing")

	after := newViewRig(t, home, unpolled, nil)
	conn = after.window()
	wantCounts(t, conn, 0, 0, "on connect before the first poll")
	after.setShips(unpolled)
	after.setShips([]ships.Ship{ready, reReview})
	wantCounts(t, conn, 2, 0, "once the poll answered")
}

func TestASeenReadyToMergeEntryLeavesTheCountAndTheBadge(t *testing.T) {
	ready := ships.Ship{Session: "r", Status: "moored", StackReady: true, PolledAt: polledAt}
	v := newViewRig(t, t.TempDir(), []ships.Ship{ready}, []inbox.Item{question("1")})
	conn := v.window()
	wantCounts(t, conn, 2, 2, "on connect")
	ready.ReadySeen = true
	v.setShips([]ships.Ship{ready})
	wantCounts(t, conn, 1, 1, "once the ready entry is seen")
}

func unknownStop(session string) ships.Ship {
	s := stoppedAt(session, "2026-12-01T12:34:56Z")
	s.StopUnknown = true
	return s
}

func TestAStopWhoseTimeIsNotKnownYetRaisesTheBadgeOnceItIs(t *testing.T) {
	v := newViewRig(t, t.TempDir(), []ships.Ship{unknownStop("a")}, nil)
	conn := v.window()
	wantCounts(t, conn, 1, 0, "while the stop's time is unknown")
	v.view()
	v.setShips([]ships.Ship{stoppedAt("a", "2026-12-01T10:00:00Z")})
	wantCounts(t, conn, 1, 1, "once known, so a viewing client posts again")
}

func TestAViewedStopStaysViewedWhileItsTimeIsUnknown(t *testing.T) {
	stop := stoppedAt("a", "2026-12-01T10:00:00Z")
	v := newViewRig(t, t.TempDir(), []ships.Ship{stop}, nil)
	conn := v.window()
	wantCounts(t, conn, 1, 1, "on connect")
	v.view()
	wantCounts(t, conn, 1, 0, "after viewing")
	v.setShips([]ships.Ship{unknownStop("a")})
	v.setShips([]ships.Ship{stop})
	v.setItems([]inbox.Item{question("1")})
	wantCounts(t, conn, 2, 1, "only the item is new")
}

func TestViewingTheInboxClearsTheBadgeOfEveryWindowAndKeepsTheCount(t *testing.T) {
	boat := ships.Ship{Session: "c", Status: "underway", Crew: []ships.CrewBoat{{Name: "x", Status: "needs_you"}}}
	ready := ships.Ship{Session: "r", Status: "moored", StackReady: true}
	reReview := ships.Ship{Session: "v", Status: "moored", PRs: []moor.PR{{URL: "p1", State: "OPEN", Reviewing: true, Responded: true}}}
	notice := inbox.Item{Session: inbox.AdmiralSession, ID: "n", Kind: inbox.KindNotice}
	v := newViewRig(t, t.TempDir(), []ships.Ship{stoppedAt("a", "2026-12-01T10:00:00Z"), boat, ready, reReview}, []inbox.Item{question("1"), notice})
	a, b := v.window(), v.window()
	wantCounts(t, a, 5, 5, "first client on connect, nothing viewed yet")
	wantCounts(t, b, 5, 5, "second client on connect")
	v.view()
	wantCounts(t, a, 5, 0, "first client after viewing")
	wantCounts(t, b, 5, 0, "second client after viewing")
	wantCounts(t, v.window(), 5, 0, "a client that connects after viewing")
}

func TestAnItemThatArrivesAfterViewingRaisesTheBadge(t *testing.T) {
	v := newViewRig(t, t.TempDir(), nil, []inbox.Item{question("1")})
	conn := v.window()
	wantCounts(t, conn, 1, 1, "on connect")
	v.view()
	wantCounts(t, conn, 1, 0, "after viewing")
	v.setItems([]inbox.Item{question("1"), question("2")})
	wantCounts(t, conn, 2, 1, "after a second item arrived")
	// An id is unique only within its session.
	elsewhere := question("1")
	elsewhere.Session = "p"
	v.setItems([]inbox.Item{question("1"), question("2"), elsewhere})
	wantCounts(t, conn, 3, 2, "after another session's item with a viewed id arrived")
}

func TestAViewedShipThatStopsAgainRaisesTheBadgeThoughTheCountStays(t *testing.T) {
	v := newViewRig(t, t.TempDir(), []ships.Ship{stoppedAt("a", "2026-12-01T10:00:00Z")}, nil)
	conn := v.window()
	wantCounts(t, conn, 1, 1, "on connect")
	v.view()
	wantCounts(t, conn, 1, 0, "after viewing")
	v.setShips([]ships.Ship{stoppedAt("a", "2026-12-01T11:00:00Z")})
	wantCounts(t, conn, 1, 1, "after a new stop")
}

func TestAViewedEntryThatLeavesTheCountAndComesBackIsNewAgain(t *testing.T) {
	boat := func(status string) ships.Ship {
		return ships.Ship{Session: "c", Status: "underway", Crew: []ships.CrewBoat{{Name: "x", Status: status}}}
	}
	moored := func(ready bool) ships.Ship {
		return ships.Ship{Session: "r", Status: "moored", StackReady: ready, PolledAt: polledAt}
	}
	reviewed := func(responded bool) ships.Ship {
		return ships.Ship{Session: "v", Status: "moored", PolledAt: polledAt, PRs: []moor.PR{{URL: "p1", State: "OPEN", Reviewing: true, Responded: responded}}}
	}
	for _, c := range []struct {
		name          string
		counted, gone ships.Ship
	}{
		{"a waiting crew boat", boat("needs_you"), boat("underway")},
		{"a ready stack", moored(true), moored(false)},
		{"a re-review", reviewed(true), reviewed(false)},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newViewRig(t, t.TempDir(), []ships.Ship{c.counted}, nil)
			conn := v.window()
			wantCounts(t, conn, 1, 1, "on connect")
			v.view()
			wantCounts(t, conn, 1, 0, "after viewing")
			v.setShips([]ships.Ship{c.gone})
			wantCounts(t, conn, 0, 0, "once it left")
			v.setShips([]ships.Ship{c.counted})
			wantCounts(t, conn, 1, 1, "once it came back")
		})
	}
}

func lostAt(session, at string) ships.Ship {
	return ships.Ship{Session: session, Status: ships.StatusLost, LostAt: at}
}

func TestAViewedLostEntryIsNewAgainOnlyWhenAShipIsLost(t *testing.T) {
	a := lostAt("a", "2026-12-01T10:00:00Z")
	b := lostAt("b", "2026-12-01T10:00:00Z")
	v := newViewRig(t, t.TempDir(), []ships.Ship{a, b}, nil)
	conn := v.window()
	wantCounts(t, conn, 1, 1, "on connect with two lost ships")
	v.view()
	wantCounts(t, conn, 1, 0, "after viewing")

	v.setShips([]ships.Ship{a})
	v.setItems([]inbox.Item{question("1")})
	wantCounts(t, conn, 2, 1, "one lost ship was resumed or dismissed, so only the item is new")
	v.view()
	wantCounts(t, conn, 2, 0, "after viewing again")

	v.setShips([]ships.Ship{a, lostAt("c", "2026-12-01T11:00:00Z")})
	wantCounts(t, conn, 2, 1, "after another ship was lost")
	v.view()
	wantCounts(t, conn, 2, 0, "after viewing the new loss")

	v.setShips([]ships.Ship{lostAt("a", "2026-12-01T12:00:00Z"), lostAt("c", "2026-12-01T11:00:00Z")})
	wantCounts(t, conn, 2, 1, "after a ship was lost a second time")
}

func TestViewedLostShipsStayViewedAcrossARestartThatHasNotReadEveryServer(t *testing.T) {
	home := t.TempDir()
	lost := []ships.Ship{lostAt("a", "2026-12-01T10:00:00Z")}
	before := newViewRig(t, home, lost, nil)
	conn := before.window()
	wantCounts(t, conn, 1, 1, "on connect")
	before.view()
	wantCounts(t, conn, 1, 0, "after viewing")

	after := newViewRig(t, home, nil, []inbox.Item{question("1")})
	var complete atomic.Bool
	after.svc.Complete = complete.Load
	conn = after.window()
	wantCounts(t, conn, 1, 1, "on connect before the lost ship is listed")
	after.view()
	wantCounts(t, conn, 1, 0, "after viewing before the lost ship is listed")
	complete.Store(true)
	after.setShips(lost)
	wantCounts(t, conn, 2, 0, "once the lost ship is listed")
}

func TestListsThatGoUnknownForgetNothingViewed(t *testing.T) {
	sh := []ships.Ship{stoppedAt("a", "2026-12-01T10:00:00Z")}
	v := newViewRig(t, t.TempDir(), sh, []inbox.Item{question("1")})
	conn := v.window()
	wantCounts(t, conn, 2, 2, "on connect")
	v.view()
	wantCounts(t, conn, 2, 0, "after viewing")

	v.setKnown(false)
	v.setShips(nil)
	v.setItems(nil)
	v.view()
	v.window()

	v.setKnown(true)
	v.mu.Lock()
	v.ships, v.items = sh, []inbox.Item{question("1"), question("2")}
	v.mu.Unlock()
	v.svc.Changed()
	wantCounts(t, conn, 3, 1, "once the lists are known again, only the new item is new")
}

func TestViewingBeforeTheListsAreKnownMarksNothing(t *testing.T) {
	v := newViewRig(t, t.TempDir(), nil, []inbox.Item{question("1")})
	v.setKnown(false)
	conn := v.window()
	v.view()
	v.setKnown(true)
	v.svc.Changed()
	wantCounts(t, conn, 1, 1, "first message once known")
}

func TestWhatWasViewedSurvivesARestart(t *testing.T) {
	home := t.TempDir()
	items := []inbox.Item{question("1")}
	before := newViewRig(t, home, nil, items)
	conn := before.window()
	wantCounts(t, conn, 1, 1, "on connect")
	before.view()
	wantCounts(t, conn, 1, 0, "after viewing")

	after := newViewRig(t, home, nil, items)
	conn = after.window()
	wantCounts(t, conn, 1, 0, "on connect after the restart")
	after.setItems([]inbox.Item{question("1"), question("2")})
	wantCounts(t, conn, 2, 1, "after a new item")
}

func TestACorruptViewedFileIsIgnoredAndReplaced(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "inbox-viewed.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	items := []inbox.Item{question("1")}
	v := newViewRig(t, home, nil, items)
	conn := v.window()
	wantCounts(t, conn, 1, 1, "on connect over a corrupt file")
	v.view()
	wantCounts(t, conn, 1, 0, "after viewing")
	wantCounts(t, newViewRig(t, home, nil, items).window(), 1, 0, "after a restart")
}

func TestWithNothingViewedLeftTheFileHoldsAnEmptyList(t *testing.T) {
	home := t.TempDir()
	v := newViewRig(t, home, nil, []inbox.Item{question("1")})
	conn := v.window()
	wantCounts(t, conn, 1, 1, "on connect")
	v.view()
	wantCounts(t, conn, 1, 0, "after viewing")
	v.setItems(nil)
	wantCounts(t, conn, 0, 0, "after the item left")
	b, err := os.ReadFile(filepath.Join(home, "inbox-viewed.json"))
	if err != nil || string(b) != "[]" {
		t.Errorf("the file holds %q (%v), want []", b, err)
	}
}

// The native app signs in with a bearer token and shows the same badge as the web.
func TestABearerClientGetsTheCountAndBadgeOnConnectAndOnChange(t *testing.T) {
	v := newViewRig(t, t.TempDir(), nil, []inbox.Item{question("1")})
	conn, _ := v.connect(true)
	if got, want := rawNext(t, conn), `{"badge":1,"count":1,"type":"attention"}`; got != want {
		t.Fatalf("on connect got %s, want %s", got, want)
	}
	v.setItems([]inbox.Item{question("1"), question("2")})
	if got, want := rawNext(t, conn), `{"badge":2,"count":2,"type":"attention"}`; got != want {
		t.Errorf("on change got %s, want %s", got, want)
	}
}

func TestViewingAndWhatOnlyMovesTheBadgeReachABearerClientAsTheyDoAWindow(t *testing.T) {
	v := newViewRig(t, t.TempDir(), []ships.Ship{stoppedAt("a", "2026-12-01T10:00:00Z")}, nil)
	app, _ := v.connect(true)
	wantCounts(t, app, 1, 1, "app on connect")
	v.view()
	wantCounts(t, app, 1, 0, "app after viewing")
	v.setShips([]ships.Ship{stoppedAt("a", "2026-12-01T11:00:00Z")})
	wantCounts(t, app, 1, 1, "app after a new stop")
}

func TestWhatWasViewedOfAShipOnAnUnreadServerStays(t *testing.T) {
	stopped := []ships.Ship{stoppedAt("a", polledAt)}
	v := newViewRig(t, t.TempDir(), stopped, nil)
	var unread atomic.Bool
	v.svc.Complete = func() bool { return !unread.Load() }
	v.view()

	unread.Store(true)
	v.setShips(nil)
	srv := httptest.NewServer((&server.Server{Hub: v.hub, Modules: []server.Module{v.svc},
		StationOf: func(*http.Request) string { return aID },
	}).Handler())
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/v1", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	var sent struct {
		Unread []string `json:"unread"`
	}
	if err := json.Unmarshal([]byte(rawNext(t, conn)), &sent); err != nil {
		t.Fatal(err)
	}
	slices.Sort(sent.Unread)
	if want := []string{"crew:", "lost:", "rereview:", "stack", "stop:"}; !slices.Equal(sent.Unread, want) {
		t.Errorf("a station was sent unread %q, want %q", sent.Unread, want)
	}

	unread.Store(false)
	v.setShips(stopped)
	if got := v.svc.Badge(stopped, nil); got != 0 {
		t.Errorf("Badge = %d once the server was read, want 0: the stop was viewed before", got)
	}
}
