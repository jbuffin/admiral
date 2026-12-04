package attention_test

// One count for the group, and what a station is told so it can count this Admiral's share.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/attention"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/ships"
)

const (
	aID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	bID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

type groupRig struct {
	*viewRig
	remote []attention.Remote
	paired []string
}

func newGroupRig(t *testing.T, home string, sh []ships.Ship, items []inbox.Item, paired ...string) *groupRig {
	t.Helper()
	g := &groupRig{viewRig: newViewRig(t, home, sh, items), paired: paired}
	g.svc.Remote = func() []attention.Remote {
		g.mu.Lock()
		defer g.mu.Unlock()
		return slices.Clone(g.remote)
	}
	g.svc.Paired = func() []string {
		g.mu.Lock()
		defer g.mu.Unlock()
		return slices.Clone(g.paired)
	}
	return g
}

// connected sets the stations that have sent entries, as a relay change would.
func (g *groupRig) connected(remote ...attention.Remote) {
	g.mu.Lock()
	g.remote = remote
	g.mu.Unlock()
	g.svc.Changed()
}

func (g *groupRig) pair(ids ...string) {
	g.mu.Lock()
	g.paired = ids
	g.mu.Unlock()
	g.svc.Changed()
}

// station reports one entry per key.
func station(id string, keys ...string) attention.Remote {
	r := attention.Remote{Station: id, Count: len(keys)}
	for _, k := range keys {
		r.Entries = append(r.Entries, []string{k})
	}
	return r
}

const theirs = "item:s/theirs"

func TestTheCountAndBadgeCoverEveryConnectedStation(t *testing.T) {
	g := newGroupRig(t, t.TempDir(), nil, []inbox.Item{question("1")}, aID, bID)
	conn := g.window()
	wantCounts(t, conn, 1, 1, "with no station connected")
	// The same key on two stations is two things.
	g.connected(station(aID, theirs), station(bID, theirs, "stop:x@t"))
	wantCounts(t, conn, 4, 4, "with two stations connected")
	bearer, _ := g.connect(true)
	if got := rawNext(t, bearer); got != `{"count":4,"type":"attention"}` {
		t.Errorf("a bearer device was sent %s, want the group count and no badge", got)
	}
	g.view()
	wantCounts(t, conn, 4, 0, "after viewing")
	g.connected(station(aID, theirs))
	wantCounts(t, conn, 2, 0, "once a station disconnects")
}

func TestAViewedEntryOfADisconnectedStationStaysViewed(t *testing.T) {
	g := newGroupRig(t, t.TempDir(), nil, nil, aID)
	conn := g.window()
	wantCounts(t, conn, 0, 0, "on connect")
	g.connected(station(aID, theirs))
	wantCounts(t, conn, 1, 1, "once the station reports")
	g.view()
	wantCounts(t, conn, 1, 0, "after viewing")
	g.connected()
	wantCounts(t, conn, 0, 0, "while it is disconnected")
	g.connected(station(aID, theirs))
	wantCounts(t, conn, 1, 0, "once it is back")
}

func TestAViewedEntryItsStationNoLongerCountsIsNewWhenItReturns(t *testing.T) {
	g := newGroupRig(t, t.TempDir(), nil, nil, aID)
	conn := g.window()
	wantCounts(t, conn, 0, 0, "on connect")
	g.connected(station(aID, theirs))
	wantCounts(t, conn, 1, 1, "once the station reports")
	g.view()
	wantCounts(t, conn, 1, 0, "after viewing")
	g.connected(station(aID))
	wantCounts(t, conn, 0, 0, "once it is gone there")
	g.connected(station(aID, theirs))
	wantCounts(t, conn, 1, 1, "once it comes back")
}

func TestAViewedEntryItsStationHasNotReadYetStaysViewed(t *testing.T) {
	for name, c := range map[string]struct{ key, unread string }{
		"a stop of unknown time": {"stop:s@2026-12-01T10:00:00Z", "stop:s@"},
		"an unpolled stack":      {"stack:s", "stack:s"},
		"an unpolled re-review":  {"rereview:s/p1", "rereview:s/"},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGroupRig(t, t.TempDir(), nil, nil, aID)
			conn := g.window()
			wantCounts(t, conn, 0, 0, "on connect")
			g.connected(station(aID, c.key))
			wantCounts(t, conn, 1, 1, "once the station reports")
			g.view()
			wantCounts(t, conn, 1, 0, "after viewing")
			unread := station(aID)
			unread.Unread = []string{c.unread}
			g.connected(unread)
			wantCounts(t, conn, 0, 0, "while the station has not read it")
			g.connected(station(aID, c.key))
			wantCounts(t, conn, 1, 0, "once it has")
		})
	}
}

func TestAnUnpolledStackKeepsOnlyItsOwnShipsViewedMark(t *testing.T) {
	g := newGroupRig(t, t.TempDir(), nil, nil, aID)
	conn := g.window()
	wantCounts(t, conn, 0, 0, "on connect")
	g.connected(station(aID, "stack:dory2"))
	wantCounts(t, conn, 1, 1, "once the station reports")
	g.view()
	wantCounts(t, conn, 1, 0, "after viewing")
	unread := station(aID)
	unread.Unread = []string{"stack:dory"}
	g.connected(unread)
	wantCounts(t, conn, 0, 0, "once dory2's stack is gone")
	g.connected(station(aID, "stack:dory2"))
	wantCounts(t, conn, 1, 1, "once it is back")
}

func TestUnpairingAStationForgetsWhatWasViewedOfIt(t *testing.T) {
	g := newGroupRig(t, t.TempDir(), nil, nil, aID)
	conn := g.window()
	wantCounts(t, conn, 0, 0, "on connect")
	g.connected(station(aID, theirs))
	wantCounts(t, conn, 1, 1, "once the station reports")
	g.view()
	wantCounts(t, conn, 1, 0, "after viewing")
	g.connected()
	wantCounts(t, conn, 0, 0, "while it is disconnected")
	g.pair()
	g.pair(aID)
	g.connected(station(aID, theirs))
	wantCounts(t, conn, 1, 1, "once paired again")
}

func TestARestartKeepsWhatWasViewedOfAStationNotYetConnected(t *testing.T) {
	home := t.TempDir()
	before := newGroupRig(t, home, nil, nil, aID)
	conn := before.window()
	wantCounts(t, conn, 0, 0, "on connect")
	before.connected(station(aID, theirs))
	wantCounts(t, conn, 1, 1, "once the station reports")
	before.view()
	wantCounts(t, conn, 1, 0, "after viewing")

	after := newGroupRig(t, home, nil, nil, aID)
	conn = after.window()
	wantCounts(t, conn, 0, 0, "before the station connects")
	after.svc.Changed() // the local lists becoming known
	after.connected(station(aID, theirs))
	wantCounts(t, conn, 1, 0, "once it connects")
}

func TestAStationIsSentThisAdmiralsEntriesAloneAndTheClassicUIItsCount(t *testing.T) {
	unpolled := ships.Ship{Session: "r", Status: "moored"}
	boat := ships.Ship{Session: "c", Status: "underway", Crew: []ships.CrewBoat{{Name: "x", Status: "needs_you"}}}
	admirals := question("2")
	admirals.Session = "_Admiral"
	g := newGroupRig(t, t.TempDir(), []ships.Ship{unknownStop("a"), unpolled, boat}, []inbox.Item{question("1"), admirals}, aID)
	g.remote = []attention.Remote{station(aID, theirs)}
	srv := httptest.NewServer((&server.Server{Hub: g.hub, Modules: []server.Module{g.svc},
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") },
	}).Handler())
	t.Cleanup(srv.Close)
	dial := func(path string, h http.Header) *websocket.Conn {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+path, &websocket.DialOptions{HTTPHeader: h})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.CloseNow() })
		return c
	}

	// The stop of unknown time has no key, so the badge cannot count it.
	wantCounts(t, dial("/ws", nil), 4, 3, "the classic UI")

	data := rawNext(t, dial("/ws/v1", http.Header{"X-Test-Station": {aID}}))
	var m struct {
		Type    string
		Count   int
		Badge   *int
		Entries [][]string
		Unread  []string
	}
	if err := json.Unmarshal([]byte(data), &m); err != nil {
		t.Fatal(err)
	}
	if m.Type != "attention" || m.Count != 3 || m.Badge != nil {
		t.Errorf("a station was sent %s, want attention with count 3 and no badge", data)
	}
	// One element per entry; the stop of unknown time has no key.
	var entries []string
	for _, keys := range m.Entries {
		entries = append(entries, strings.Join(keys, ","))
	}
	slices.Sort(entries)
	if want := []string{"", "crew:c/x", "item:q/1"}; !slices.Equal(entries, want) {
		t.Errorf("a station was sent entries %q, want %q", entries, want)
	}
	slices.Sort(m.Unread)
	if want := []string{"rereview:r/", "stack:r", "stop:a@"}; !slices.Equal(m.Unread, want) {
		t.Errorf("a station was sent unread %q, want %q", m.Unread, want)
	}
}
