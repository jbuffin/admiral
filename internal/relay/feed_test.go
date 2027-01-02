package relay_test

// What this Admiral holds of each paired station's ships, against a stand-in for the station's ships socket.

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/ships"
)

const (
	selfID = "00000000000000000000000000000000"
	aID    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	bID    = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// testCtx ends shortly before the test binary's own deadline, not after a fixed budget: a slow runner (or -race)
// makes a wait slow, never red, and a hang still fails and cleans up.
func testCtx(t *testing.T) context.Context {
	t.Helper()
	deadline, ok := t.Deadline()
	if !ok {
		return context.Background()
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline.Add(-5*time.Second))
	t.Cleanup(cancel)
	return ctx
}

func recv[T any](t *testing.T, ctx context.Context, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

type paired struct {
	mu      sync.Mutex
	list    []auth.PairedStation
	changed []func()
}

func (p *paired) PairedStations() []auth.PairedStation {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.list)
}

func (p *paired) OnStationsChanged(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.changed = append(p.changed, f)
}

func (p *paired) set(list ...auth.PairedStation) {
	p.mu.Lock()
	p.list = list
	callbacks := slices.Clone(p.changed)
	p.mu.Unlock()
	for _, f := range callbacks {
		f()
	}
}

type dial struct{ path, authorization string }

// link is one accepted connection, as the station sees it.
type link struct {
	n      int // 1 for the first connection
	send   chan string
	drop   chan struct{}
	closed chan struct{} // closed once the connection has ended
}

type fakeStation struct {
	url   string
	dials chan dial
	links chan *link
	posts http.HandlerFunc // answers the HTTP calls beside the socket; set before Run
}

// newFakeStation serves a ships socket: hello, then script's frames for the nth connection, then whatever the test sends.
func newFakeStation(t *testing.T, script func(n int) []string) *fakeStation {
	t.Helper()
	f := &fakeStation{dials: make(chan dial, 100), links: make(chan *link, 100)}
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost && f.posts != nil {
			f.posts(w, r)
			return
		}
		f.dials <- dial{r.URL.Path, r.Header.Get("Authorization")}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		mu.Lock()
		n++
		l := &link{n: n, send: make(chan string, 16), drop: make(chan struct{}), closed: make(chan struct{})}
		mu.Unlock()
		defer close(l.closed)
		ctx := conn.CloseRead(r.Context())
		write := func(frame string) bool { return conn.Write(ctx, websocket.MessageText, []byte(frame)) == nil }
		if !write(`{"type":"hello","version":"1","commit":"x"}`) {
			return
		}
		if script != nil {
			for _, frame := range script(l.n) {
				if !write(frame) {
					return
				}
			}
		}
		f.links <- l
		for {
			select {
			case frame := <-l.send:
				if !write(frame) {
					return
				}
			case <-l.drop:
				return
			case <-ctx.Done():
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

func (f *fakeStation) paired(id, token string) auth.PairedStation {
	return auth.PairedStation{ID: id, Name: "Station", URL: f.url, Token: token}
}

// shipsFrame is a ships message holding one ship per "station/session".
func shipsFrame(ships ...string) string {
	list := []map[string]any{}
	for _, s := range ships {
		station, session, _ := strings.Cut(s, "/")
		list = append(list, map[string]any{"station": station, "session": session})
	}
	b, _ := json.Marshal(map[string]any{"type": "ships", "ships": list})
	return string(b)
}

type running struct {
	t       *testing.T
	ctx     context.Context
	r       *relay.Relay
	changed chan struct{}
	stop    func() // ends Run and waits for it; safe to repeat

	mu   sync.Mutex
	seen [][]string // what was held at each change
}

func held(t *testing.T, r *relay.Relay) []string {
	out := []string{}
	for _, raw := range r.Ships() {
		var s struct{ Station, Session string }
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Errorf("a relayed ship is not JSON: %v: %.200s", err, raw)
		}
		out = append(out, s.Station+"/"+s.Session)
	}
	slices.Sort(out)
	return out
}

func start(t *testing.T, stations *paired, edit func(r *relay.Relay)) *running {
	t.Helper()
	run := &running{t: t, ctx: testCtx(t), changed: make(chan struct{}, 1)}
	run.r = &relay.Relay{Self: selfID, Stations: stations, After: func(time.Duration) <-chan time.Time {
		c := make(chan time.Time, 1)
		c <- time.Time{}
		return c
	}}
	run.r.Changed = func() {
		// Read under the lock: two calls can overlap, and the last one recorded must be the latest.
		run.mu.Lock()
		run.seen = append(run.seen, held(t, run.r))
		run.mu.Unlock()
		select {
		case run.changed <- struct{}{}:
		default:
		}
	}
	if edit != nil {
		edit(run.r)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); run.r.Run(ctx) }()
	run.stop = func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Run did not return after its context ended")
		}
	}
	t.Cleanup(run.stop)
	return run
}

// waitHeld waits, change by change, until exactly these ships are held.
func (run *running) waitHeld(want ...string) {
	run.t.Helper()
	want = slices.Clone(want) // a fake station may still be reading the caller's
	slices.Sort(want)
	for {
		got := held(run.t, run.r)
		if slices.Equal(got, want) {
			return
		}
		select {
		case <-run.changed:
		case <-run.ctx.Done():
			run.t.Fatalf("holding %d ships %.200q, want %d %.200q", len(got), fmt.Sprint(got), len(want), fmt.Sprint(want))
		}
	}
}

func (run *running) history() [][]string {
	run.mu.Lock()
	defer run.mu.Unlock()
	return slices.Clone(run.seen)
}

func TestSubscribesWithTheCallTokenAndKeepsTheLatestList(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, func(int) []string {
		return []string{`{"type":"config","fleets":[]}`, shipsFrame(aID + "/saltpaw")}
	})
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	run := start(t, stations, nil)

	if got, want := recv(t, run.ctx, f.dials, "a dial"), (dial{"/ws/v1", "Bearer fake-token-call-a"}); got != want {
		t.Errorf("dialled %+v, want %+v", got, want)
	}
	l := recv(t, run.ctx, f.links, "a connection")
	run.waitHeld(aID + "/saltpaw")
	l.send <- `{"type":"config","fleets":[]}`
	l.send <- shipsFrame(aID+"/dory", aID+"/marlin")
	run.waitHeld(aID+"/dory", aID+"/marlin")
	listed := false
	for _, got := range run.history() {
		listed = listed || len(got) > 0
		if listed && len(got) == 0 {
			t.Errorf("a frame that is no ships message emptied the list: %q", run.history())
		}
	}
}

// The frame is marshaled from ships.Ship, so a renamed key on either side is seen.
func TestShipSessionsNamesEveryShipAStationLists(t *testing.T) {
	t.Parallel()
	frame, err := json.Marshal(map[string]any{"type": "ships", "ships": []ships.Ship{
		{Station: aID, Session: "saltpaw"}, {Station: aID, Session: "dory"}}})
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeStation(t, func(int) []string { return []string{string(frame)} })
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	run := start(t, stations, nil)
	run.waitHeld(aID+"/saltpaw", aID+"/dory")

	if got, want := run.r.ShipSessions(), map[string]bool{"saltpaw": true, "dory": true}; !maps.Equal(got, want) {
		t.Errorf("sessions = %v, want %v", got, want)
	}
}

func TestShipsKeepTheFieldsTheirStationSent(t *testing.T) {
	t.Parallel()
	const ship = `{"station":"` + aID + `","session":"saltpaw","position":{"x":0.25,"y":0.75},"added_later":"kept"}`
	f := newFakeStation(t, func(int) []string { return []string{`{"type":"ships","ships":[` + ship + `]}`} })
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	run := start(t, stations, nil)
	run.waitHeld(aID + "/saltpaw")

	var got, want map[string]any
	if err := json.Unmarshal(run.r.Ships()[0], &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(ship), &want); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"position", "added_later"} {
		if fmt.Sprint(got[field]) != fmt.Sprint(want[field]) {
			t.Errorf("%s = %v, want %v", field, got[field], want[field])
		}
	}
}

func TestDropsShipsThatNameAnotherStation(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, func(int) []string {
		return []string{shipsFrame(aID+"/saltpaw", selfID+"/forged-as-local", bID+"/forged-as-b", "/unnamed")}
	})
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	run := start(t, stations, nil)
	run.waitHeld(aID + "/saltpaw")
}

// A struct decode folds "ſtation" and "STATION" to the station field, and the last key wins.
func TestAShipCannotNameAnotherStationInASecondSpellingOfTheKey(t *testing.T) {
	t.Parallel()
	const ship = `{"station":"` + aID + `","session":"saltpaw","ſtation":"forged","STATION":"forged"}`
	f := newFakeStation(t, func(int) []string { return []string{`{"type":"ships","ships":[` + ship + `]}`} })
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	run := start(t, stations, nil)
	recv(t, run.ctx, run.changed, "the list")

	var got ships.Ship
	if err := json.Unmarshal(run.r.Ships()[0], &got); err != nil {
		t.Fatal(err)
	}
	if got.Station != aID {
		t.Errorf("station = %q, want the sender's %q", got.Station, aID)
	}
}

func TestAnInboxItemCannotNameAnotherStationInASecondSpellingOfTheKey(t *testing.T) {
	t.Parallel()
	const frame = `{"type":"inbox","items":[{"session":"saltpaw","ſtation":"forged"}]}`
	f := newFakeStation(t, func(int) []string { return []string{frame} })
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	changed := make(chan struct{}, 1)
	run := start(t, stations, func(r *relay.Relay) {
		r.ItemsChanged = func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		}
	})
	recv(t, run.ctx, changed, "the items")

	var got struct{ Station string }
	if err := json.Unmarshal(run.r.Items()[0], &got); err != nil {
		t.Fatal(err)
	}
	if got.Station != aID {
		t.Errorf("station = %q, want the sender's %q", got.Station, aID)
	}
}

// overCap sends first and then a small list, again on reconnect, so truncating or hanging up both end at the small one.
func overCap(t *testing.T, first string) *fakeStation {
	return newFakeStation(t, func(n int) []string {
		if n == 1 {
			return []string{first, shipsFrame(aID + "/after")}
		}
		return []string{shipsFrame(aID + "/after")}
	})
}

func TestCapsHowManyShipsOneStationCanHold(t *testing.T) {
	t.Parallel()
	f := overCap(t, shipsFrame(aID+"/1", aID+"/2", aID+"/3", aID+"/4", aID+"/5"))
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	run := start(t, stations, func(r *relay.Relay) { r.MaxShips = 3 })
	run.waitHeld(aID + "/after")
	for _, got := range run.history() {
		if len(got) > 3 {
			t.Errorf("held %d ships of one station, want at most 3", len(got))
		}
	}
}

func TestCapsTheSizeOfAStationsMessage(t *testing.T) {
	t.Parallel()
	f := overCap(t, shipsFrame(aID+"/big"+strings.Repeat("g", 4096)))
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	run := start(t, stations, func(r *relay.Relay) { r.MaxMessage = 1024 })
	run.waitHeld(aID + "/after")
	for _, got := range run.history() {
		if strings.Contains(fmt.Sprint(got), "/big") {
			t.Error("held a ship from a message over the size cap")
		}
	}
}

func TestDefaultCapsAreGenerous(t *testing.T) {
	t.Parallel()
	want := []string{}
	for i := range 200 {
		want = append(want, fmt.Sprintf("%s/%d-%s", aID, i, strings.Repeat("x", 2000)))
	}
	f := newFakeStation(t, func(int) []string { return []string{shipsFrame(want...)} })
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	run := start(t, stations, nil)
	run.waitHeld(want...)
}

func TestDefaultCapsAreFinite(t *testing.T) {
	t.Parallel()
	many := []string{}
	for i := range 50_000 {
		many = append(many, fmt.Sprintf("%s/%d", aID, i))
	}
	for name, first := range map[string]string{
		"ships":   shipsFrame(many...),
		"message": shipsFrame(aID + "/big" + strings.Repeat("g", 64<<20)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := overCap(t, first)
			stations := &paired{}
			stations.set(f.paired(aID, "fake-token-call-a"))
			run := start(t, stations, nil)
			run.waitHeld(aID + "/after")
			for _, got := range run.history() {
				if len(got) >= len(many) || len(got) == 1 && strings.Contains(got[0], "/big") {
					t.Errorf("held all %d ships of an oversize list", len(got))
				}
			}
		})
	}
}

// delays records each reconnect delay asked for; the wait ends only when the test says so.
type delays struct {
	asked chan time.Duration
	fire  chan time.Time
}

func (d delays) after(v time.Duration) <-chan time.Time {
	d.asked <- v
	return d.fire
}

func newDelays() delays {
	return delays{asked: make(chan time.Duration, 100), fire: make(chan time.Time)}
}

func TestADroppedStationKeepsItsShipsUntilItReconnects(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, func(n int) []string {
		return []string{shipsFrame(fmt.Sprintf("%s/connection-%d", aID, n))}
	})
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	d := newDelays()
	run := start(t, stations, func(r *relay.Relay) { r.After = d.after })

	l := recv(t, run.ctx, f.links, "a connection")
	run.waitHeld(aID + "/connection-1")
	close(l.drop)
	if v := recv(t, run.ctx, d.asked, "a reconnect delay"); v <= 0 {
		t.Errorf("reconnect delay %v, want a positive one", v)
	}
	// The reconnect is parked in the delay, so nothing can race this.
	if got, want := held(t, run.r), []string{aID + "/connection-1"}; !slices.Equal(got, want) {
		t.Errorf("holding %q while reconnecting, want %q", got, want)
	}
	select {
	case d.fire <- time.Time{}:
	case <-run.ctx.Done():
		t.Fatal("nothing waited on the delay")
	}
	run.waitHeld(aID + "/connection-2")
}

func TestARefusedStationIsRetriedWithCappedExponentialBackoff(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, URL: srv.URL, Token: "fake-token-call-a"})
	d := newDelays()
	run := start(t, stations, func(r *relay.Relay) { r.After = d.after })

	var got []time.Duration
	for len(got) < 20 {
		got = append(got, recv(t, run.ctx, d.asked, fmt.Sprintf("reconnect delay %d", len(got)+1)))
		select {
		case d.fire <- time.Time{}:
		case <-run.ctx.Done():
			t.Fatal("nothing waited on the delay")
		}
	}
	if got[0] <= 0 || got[1] != 2*got[0] || got[2] != 2*got[1] {
		t.Errorf("first delays %v, want a positive one that doubles", got[:3])
	}
	if got[19] != got[18] || slices.Max(got) != got[19] || got[19] > 10*time.Minute {
		t.Errorf("delays %v, want them to rise to a cap of at most 10m and stay there", got)
	}
}

func TestDialsAStationPairedWhileRunning(t *testing.T) {
	t.Parallel()
	a := newFakeStation(t, func(int) []string { return []string{shipsFrame(aID + "/saltpaw")} })
	b := newFakeStation(t, func(int) []string { return []string{shipsFrame(bID + "/dory")} })
	stations := &paired{}
	stations.set(a.paired(aID, "fake-token-call-a"))
	run := start(t, stations, nil)
	run.waitHeld(aID + "/saltpaw")

	stations.set(a.paired(aID, "fake-token-call-a"), b.paired(bID, "fake-token-call-b"))
	if got := recv(t, run.ctx, b.dials, "a dial to the new station"); got.authorization != "Bearer fake-token-call-b" {
		t.Errorf("dialled the new station with %q", got.authorization)
	}
	run.waitHeld(aID+"/saltpaw", bID+"/dory")
}

func TestRedialsARepairedStationWithItsNewToken(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, func(n int) []string {
		return []string{shipsFrame(fmt.Sprintf("%s/connection-%d", aID, n))}
	})
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-old"))
	run := start(t, stations, nil)
	old := recv(t, run.ctx, f.links, "a connection")
	run.waitHeld(aID + "/connection-1")
	recv(t, run.ctx, f.dials, "the first dial")

	stations.set(f.paired(aID, "fake-token-call-new"))
	if got := recv(t, run.ctx, f.dials, "a redial"); got.authorization != "Bearer fake-token-call-new" {
		t.Errorf("redialled with %q, want the new token", got.authorization)
	}
	recv(t, run.ctx, old.closed, "the old connection closing")
	run.waitHeld(aID + "/connection-2")
}

func TestRemovingAStationDropsItsShips(t *testing.T) {
	t.Parallel()
	a := newFakeStation(t, func(int) []string { return []string{shipsFrame(aID + "/saltpaw")} })
	b := newFakeStation(t, func(int) []string { return []string{shipsFrame(bID + "/dory")} })
	stations := &paired{}
	stations.set(a.paired(aID, "fake-token-call-a"), b.paired(bID, "fake-token-call-b"))
	run := start(t, stations, nil)
	run.waitHeld(aID+"/saltpaw", bID+"/dory")
	l := recv(t, run.ctx, a.links, "a connection")

	stations.set(b.paired(bID, "fake-token-call-b"))
	run.waitHeld(bID + "/dory")
	recv(t, run.ctx, l.closed, "the removed station's connection closing")
	// Ships can change just before Changed says so.
	for {
		if h := run.history(); slices.Equal(h[len(h)-1], []string{bID + "/dory"}) {
			return
		}
		recv(t, run.ctx, run.changed, "Changed telling of the removal")
	}
}
