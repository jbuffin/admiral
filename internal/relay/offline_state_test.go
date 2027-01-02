package relay_test

// When a paired station counts as offline, and what this Admiral still holds of it then.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
)

var epoch = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

type timer struct {
	due       time.Time
	reconnect bool
	fire      func(time.Time)
}

// fakeClock is the relay's Now, After and AfterFunc; time moves only when the test says so.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*timer
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.timers = append(c.timers, &timer{c.now.Add(d), true, func(now time.Time) { ch <- now }})
	return ch
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &timer{due: c.now.Add(d), fire: func(time.Time) { f() }}
	c.timers = append(c.timers, t)
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.timers = slices.DeleteFunc(c.timers, func(o *timer) bool { return o == t })
	}
}

// reconnecting is whether the relay is parked in a reconnect delay.
func (c *fakeClock) reconnecting() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.ContainsFunc(c.timers, func(t *timer) bool { return t.reconnect })
}

// fireNext moves to the earliest timer due by to and fires it; with none it moves to to and reports false. An
// AfterFunc runs here, so it is done when this returns.
func (c *fakeClock) fireNext(to time.Time) bool {
	c.mu.Lock()
	next := -1
	for i, t := range c.timers {
		if !t.due.After(to) && (next < 0 || t.due.Before(c.timers[next].due)) {
			next = i
		}
	}
	if next < 0 {
		c.now = to
		c.mu.Unlock()
		return false
	}
	t := c.timers[next]
	c.timers = slices.Delete(c.timers, next, next+1)
	c.now = t.due
	c.mu.Unlock()
	t.fire(t.due)
	return true
}

// mac is a station whose subscription and version answer can each be taken away and given back.
type mac struct {
	url   string
	dials atomic.Int32

	mu       sync.Mutex
	refuse   bool // the subscription
	silent   bool // the version route
	versions []int
	caps     []string // what the version route lists
	greet    []string
	conns    []*websocket.Conn
	read     bool // the relay has read the latest connection's greeting
	status   int  // when set, every request gets this answer and body
	body     string
}

func newMac(t *testing.T, greet ...string) *mac {
	t.Helper()
	m := &mac{versions: []int{1}, greet: greet}
	srv := httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(srv.Close)
	m.url = srv.URL
	return m
}

func (m *mac) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	refuse, silent, versions, greet := m.refuse, m.silent, m.versions, m.greet
	caps := append([]string{}, m.caps...)
	status, body := m.status, m.body
	m.mu.Unlock()
	if status != 0 {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
		return
	}
	switch r.URL.Path {
	case "/api/version":
		if silent {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"version": "0.42.0", "api_versions": versions, "capabilities": caps})
	case "/ws/v1":
		m.dials.Add(1)
		if refuse {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := conn.CloseRead(r.Context())
		m.mu.Lock()
		m.conns, m.read = append(m.conns, conn), false
		m.mu.Unlock()
		for _, frame := range greet {
			if conn.Write(ctx, websocket.MessageText, []byte(frame)) != nil {
				return
			}
		}
		// The pong comes once the relay has read past the greeting.
		if conn.Ping(ctx) != nil {
			return
		}
		m.mu.Lock()
		// A handler can get here after a newer connection's, so only the latest one writes.
		if n := len(m.conns); n > 0 && m.conns[n-1] == conn {
			m.read = true
		}
		m.mu.Unlock()
		<-ctx.Done()
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (m *mac) set(change func(*mac)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change(m)
}

func (m *mac) cut() {
	m.mu.Lock()
	conns := m.conns
	m.conns, m.read = nil, false
	m.mu.Unlock()
	for _, c := range conns {
		_ = c.CloseNow()
	}
}

func (m *mac) subscribed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.read
}

func (m *mac) goDark() {
	m.set(func(m *mac) { m.refuse, m.silent = true, true })
	m.cut()
}

func (m *mac) comeBack(greet ...string) {
	m.set(func(m *mac) { m.refuse, m.silent, m.greet = false, false, greet })
}

type snapshot struct {
	offline map[string]server.OfflineStation
	ships   []string
}

type offlineRig struct {
	*running
	clock    *fakeClock
	stations *paired
	mac      *mac

	snapMu sync.Mutex
	snaps  []snapshot // what a browser would be told at each change
}

func newOfflineRig(t *testing.T, prepare func(*mac), edit ...func(*relay.Relay)) *offlineRig {
	t.Helper()
	rig := &offlineRig{running: &running{t: t}, clock: &fakeClock{now: epoch}, stations: &paired{}}
	rig.mac = newMac(t, shipsFrame(aID+"/saltpaw"))
	if prepare != nil {
		prepare(rig.mac)
	}
	rig.stations.set(auth.PairedStation{ID: aID, Name: "Mac Studio", URL: rig.mac.url, Token: "fake-token-call-a"})
	rig.run(edit...)
	return rig
}

// run starts a relay over the rig's clock, stations and mac.
func (rig *offlineRig) run(edit ...func(*relay.Relay)) {
	t := rig.t
	t.Helper()
	rig.running = start(t, rig.stations, func(r *relay.Relay) {
		r.Now, r.After, r.AfterFunc = rig.clock.Now, rig.clock.After, rig.clock.AfterFunc
		r.SelfName = func() string { return "MacBook" }
		inner := r.Changed
		r.Changed = func() {
			// Read under the lock, as start's recorder does.
			rig.snapMu.Lock()
			rig.snaps = append(rig.snaps, snapshot{r.Offline(), held(t, r)})
			rig.snapMu.Unlock()
			inner()
		}
		for _, e := range edit {
			e(r)
		}
	})
}

func (rig *offlineRig) history() []snapshot {
	rig.snapMu.Lock()
	defer rig.snapMu.Unlock()
	return slices.Clone(rig.snaps)
}

// settle returns once the relay is waiting: parked in a reconnect delay, or reading a subscription.
func (rig *offlineRig) settle() {
	rig.t.Helper()
	rig.eventually("the relay waiting", func() bool { return rig.clock.reconnecting() || rig.mac.subscribed() })
}

// at runs the clock to epoch+d, one timer at a time.
func (rig *offlineRig) at(d time.Duration) {
	rig.t.Helper()
	rig.settle()
	for rig.clock.fireNext(epoch.Add(d)) {
		rig.settle()
	}
	rig.settle()
}

func (rig *offlineRig) eventually(what string, ok func() bool) {
	rig.t.Helper()
	for !ok() {
		select {
		case <-time.After(10 * time.Millisecond):
		case <-rig.ctx.Done():
			rig.t.Fatalf("never saw %s; offline %+v, holding %q", what, rig.r.Offline(), held(rig.t, rig.r))
		}
	}
}

func (rig *offlineRig) isOffline() bool {
	_, ok := rig.r.Offline()[aID]
	return ok
}

func (rig *offlineRig) wantOnline(when string) {
	rig.t.Helper()
	if got := rig.r.Offline(); len(got) != 0 {
		rig.t.Fatalf("%s: offline %+v, want every station online", when, got)
	}
}

func (rig *offlineRig) wantOffline(when string) {
	rig.t.Helper()
	if !rig.isOffline() {
		rig.t.Fatalf("%s: online, want the station offline", when)
	}
}

func (rig *offlineRig) wantShips(when string, want ...string) {
	rig.t.Helper()
	if got := held(rig.t, rig.r); !slices.Equal(got, want) {
		rig.t.Fatalf("%s: holding %q, want %q", when, got, want)
	}
}

func (rig *offlineRig) wantNeverEmptied() {
	rig.t.Helper()
	for _, s := range rig.history() {
		if len(s.ships) == 0 {
			rig.t.Fatalf("the station's ships were dropped: %+v", rig.history())
		}
	}
}

func TestAStationUnreachableFor30sIsOfflineAndKeepsItsShips(t *testing.T) {
	t.Parallel()
	rig := newOfflineRig(t, nil)
	rig.waitHeld(aID + "/saltpaw")

	rig.mac.set(func(m *mac) { m.silent = true })
	rig.at(time.Minute)
	rig.wantOnline("no version answer, subscription up")

	rig.mac.goDark()
	rig.at(time.Minute + 29*time.Second)
	rig.wantOnline("29 s unreachable")
	rig.wantShips("29 s unreachable", aID+"/saltpaw")

	rig.at(time.Minute + 30*time.Second)
	rig.wantOffline("30 s unreachable")
	if got := rig.r.Offline()[aID]; got.Reason != "" || !got.Seen.Equal(epoch) {
		t.Errorf("offline %+v, want seen %s and no reason", got, epoch)
	}
	rig.wantShips("offline", aID+"/saltpaw")
	// The ships did not change, yet browsers have to hear of it.
	rig.eventually("Changed telling of the station going offline", func() bool {
		return slices.ContainsFunc(rig.history(), func(s snapshot) bool { return len(s.offline) == 1 })
	})

	rig.mac.comeBack(shipsFrame(aID + "/saltpaw"))
	rig.at(5 * time.Minute)
	rig.eventually("Changed telling of the return with the same ships", func() bool {
		h := rig.history()
		return len(h) > 0 && len(h[len(h)-1].offline) == 0
	})
	rig.wantOnline("returned")
	rig.wantNeverEmptied()
}

func TestABlipNeverMarksAStationOffline(t *testing.T) {
	t.Parallel()
	rig := newOfflineRig(t, nil)
	rig.waitHeld(aID + "/saltpaw")

	rig.mac.goDark()
	rig.at(10 * time.Second)
	rig.mac.comeBack(shipsFrame(aID + "/saltpaw"))
	rig.at(2 * time.Minute)
	rig.wantOnline("two minutes after a blip")
	if n := rig.mac.dials.Load(); n < 2 {
		t.Fatalf("%d dials, want a reconnect", n)
	}

	// The next outage gets its own 30 s.
	rig.mac.goDark()
	rig.at(2*time.Minute + 29*time.Second)
	rig.wantOnline("29 s into a second outage")
	for _, s := range rig.history() {
		if len(s.offline) != 0 {
			t.Fatalf("told of an offline station: %+v", s.offline)
		}
	}
	rig.wantNeverEmptied()
}

func TestAnAnsweringVersionProbeKeepsAStationOnline(t *testing.T) {
	t.Parallel()
	rig := newOfflineRig(t, nil)
	rig.waitHeld(aID + "/saltpaw")

	rig.mac.set(func(m *mac) { m.refuse = true })
	rig.mac.cut()
	rig.at(3 * time.Minute)
	rig.wantOnline("subscription down for 3 minutes, probe answering")
	rig.wantShips("subscription down, probe answering", aID+"/saltpaw")

	rig.mac.set(func(m *mac) { m.silent = true })
	rig.at(3*time.Minute + 29*time.Second)
	rig.wantOnline("29 s after the probe stopped answering")
	rig.at(3*time.Minute + 30*time.Second)
	rig.wantOffline("30 s after the last answered check")
}

func TestSeenIsTheLastMessageOnTheSubscription(t *testing.T) {
	t.Parallel()
	rig := newOfflineRig(t, nil)
	rig.waitHeld(aID + "/saltpaw")

	rig.at(5 * time.Second)
	rig.mac.mu.Lock()
	conn := rig.mac.conns[0]
	rig.mac.mu.Unlock()
	if err := conn.Write(rig.ctx, websocket.MessageText, []byte(inboxFrame("q1"))); err != nil {
		t.Fatal(err)
	}
	rig.eventually("the inbox message read", func() bool { return len(rig.r.Items()) == 1 })

	// The probe answers for another minute, which is not being seen.
	rig.at(20 * time.Second)
	rig.mac.set(func(m *mac) { m.refuse = true })
	rig.mac.cut()
	rig.at(80 * time.Second)
	rig.mac.set(func(m *mac) { m.silent = true })
	rig.at(5 * time.Minute)
	rig.wantOffline("unreachable")
	if got, want := rig.r.Offline()[aID].Seen, epoch.Add(5*time.Second); !got.Equal(want) {
		t.Errorf("seen %s, want the last subscription message at %s", got, want)
	}
}

func TestAStationNeverReachedIsOfflineAndNeverSeen(t *testing.T) {
	t.Parallel()
	rig := newOfflineRig(t, func(m *mac) { m.refuse, m.silent = true, true })
	rig.at(29 * time.Second)
	rig.wantOnline("29 s unreachable")
	rig.at(30 * time.Second)
	rig.wantOffline("unreachable")
	if got := rig.r.Offline()[aID]; !got.Seen.IsZero() || got.Reason != "" {
		t.Errorf("offline %+v, want no seen and no reason", got)
	}
}

func TestTheOfflineDelayCanBeSet(t *testing.T) {
	t.Parallel()
	rig := newOfflineRig(t, func(m *mac) { m.refuse, m.silent = true, true },
		func(r *relay.Relay) { r.OfflineAfter = 5 * time.Second })
	rig.at(4 * time.Second)
	rig.wantOnline("4 s unreachable")
	rig.at(5 * time.Second)
	rig.wantOffline("the set delay")
}

func TestAReturningStationsShipsReplaceTheKeptOnes(t *testing.T) {
	t.Parallel()
	rig := newOfflineRig(t, nil)
	rig.waitHeld(aID + "/saltpaw")
	rig.mac.goDark()
	rig.at(30 * time.Second)
	rig.wantOffline("unreachable")

	// Back, but it has sent no ships yet.
	rig.mac.comeBack()
	rig.at(3 * time.Minute)
	if !rig.isOffline() {
		t.Fatal("online before the first ships message")
	}
	rig.wantShips("reconnected with no ships message", aID+"/saltpaw")

	rig.mac.mu.Lock()
	conn := rig.mac.conns[len(rig.mac.conns)-1]
	rig.mac.mu.Unlock()
	if err := conn.Write(rig.ctx, websocket.MessageText, []byte(shipsFrame(aID+"/dory"))); err != nil {
		t.Fatal(err)
	}
	rig.waitHeld(aID + "/dory")
	rig.eventually("the station online", func() bool { return !rig.isOffline() })
}

func TestUnpairingAnOfflineStationDropsItAtOnce(t *testing.T) {
	t.Parallel()
	rig := newOfflineRig(t, nil)
	rig.waitHeld(aID + "/saltpaw")
	rig.mac.goDark()
	rig.at(30 * time.Second)
	rig.wantOffline("unreachable")
	rig.wantShips("offline", aID+"/saltpaw")

	rig.stations.set()
	rig.waitHeld()
	rig.eventually("Changed telling of the removal", func() bool {
		h := rig.history()
		last := h[len(h)-1]
		return len(last.ships) == 0 && len(last.offline) == 0
	})
	rig.wantOnline("unpaired")
}

func TestAStationOnAnotherAPIVersionIsOfflineAtOnce(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		versions []int
		reason   string
	}{
		"the other is older": {[]int{0}, "on a different API version · update Mac Studio"},
		"this one is older":  {[]int{2}, "on a different API version · update MacBook"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rig := newOfflineRig(t, func(m *mac) { m.versions = c.versions })
			rig.eventually("the station offline with no time passing", rig.isOffline)
			if got := rig.r.Offline()[aID].Reason; got != c.reason {
				t.Errorf("reason %q, want %q", got, c.reason)
			}
			rig.at(3 * time.Minute)
			if n := rig.mac.dials.Load(); n != 0 {
				t.Errorf("subscribed %d times to a station on another API version", n)
			}
			rig.wantShips("another API version")

			rig.mac.set(func(m *mac) { m.versions = []int{1} })
			rig.at(10 * time.Minute)
			rig.waitHeld(aID + "/saltpaw")
			rig.eventually("the station online once the versions match", func() bool { return !rig.isOffline() })
		})
	}
}

func TestAStationThatMovesToAnotherAPIVersionKeepsItsShips(t *testing.T) {
	t.Parallel()
	rig := newOfflineRig(t, nil)
	rig.waitHeld(aID + "/saltpaw")

	// An update restarts the station, which ends the subscription.
	rig.mac.set(func(m *mac) { m.versions = []int{2} })
	rig.mac.cut()
	rig.at(time.Second)
	rig.eventually("the station offline within the first retry", rig.isOffline)
	if got, want := rig.r.Offline()[aID].Reason, "on a different API version · update MacBook"; got != want {
		t.Errorf("reason %q, want %q", got, want)
	}
	rig.wantShips("another API version", aID+"/saltpaw")
	if n := rig.mac.dials.Load(); n != 1 {
		t.Errorf("%d subscriptions, want none after the version changed", n)
	}
}

func TestAFailedProbeDoesNotForgetAnotherAPIVersion(t *testing.T) {
	t.Parallel()
	rig := newOfflineRig(t, func(m *mac) { m.versions = []int{2} })
	rig.eventually("the station offline with no time passing", rig.isOffline)

	rig.mac.set(func(m *mac) { m.silent = true })
	rig.at(3 * time.Minute)
	if n := rig.mac.dials.Load(); n != 0 {
		t.Errorf("subscribed %d times while the versions were not known to match", n)
	}
	if got, want := rig.r.Offline()[aID].Reason, "on a different API version · update MacBook"; got != want {
		t.Errorf("reason %q, want %q", got, want)
	}
	rig.wantShips("another API version, probe failing")
}

// send writes one more frame on the subscription the relay is reading.
func (m *mac) send(t *testing.T, frame string) {
	t.Helper()
	m.mu.Lock()
	conns := slices.Clone(m.conns)
	m.mu.Unlock()
	for _, c := range conns {
		if err := c.Write(t.Context(), websocket.MessageText, []byte(frame)); err != nil {
			t.Fatalf("send: %v", err)
		}
	}
}

// rename renames the station and returns once the relay has read its stations again: the second one it is given at the
// same time cannot be subscribed to before that.
func (rig *offlineRig) rename(name string) {
	rig.t.Helper()
	other := newMac(rig.t, shipsFrame(bID+"/other"))
	rig.stations.set(auth.PairedStation{ID: aID, Name: name, URL: rig.mac.url, Token: "fake-token-call-a"},
		auth.PairedStation{ID: bID, Name: "Station B", URL: other.url, Token: "fake-token-call-b"})
	rig.eventually("the second station subscribed", other.subscribed)
}

func TestARenamedStationKeepsItsConnectionAndGoesOfflineByItsNewName(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var lines []string
	rig := newOfflineRig(t, nil, func(r *relay.Relay) {
		r.WentOffline = func(_, name string, _ time.Time) {
			mu.Lock()
			defer mu.Unlock()
			lines = append(lines, name)
		}
	})
	rig.waitHeld(aID + "/saltpaw")

	rig.rename("Studio")
	if n := rig.mac.dials.Load(); n != 1 {
		t.Fatalf("dialed %d times, want the rename to keep the one connection", n)
	}

	rig.mac.goDark()
	rig.at(time.Minute)
	rig.wantOffline("a minute unreachable")
	rig.eventually("the went offline line", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(lines) > 0
	})
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(lines, []string{"Studio"}) {
		t.Errorf("went offline lines name %q, want the new name once", lines)
	}
	for _, s := range rig.history() {
		if !slices.Contains(s.ships, aID+"/saltpaw") {
			t.Fatalf("the renamed station's ships were dropped: %+v", rig.history())
		}
	}
}

func TestAVersionReasonNamesARenamedStationByItsNextProbe(t *testing.T) {
	t.Parallel()
	rig := newOfflineRig(t, nil)
	rig.waitHeld(aID + "/saltpaw")
	rig.mac.set(func(m *mac) { m.versions = []int{0} })
	rig.mac.cut()
	reason := func() string { return rig.r.Offline()[aID].Reason }
	rig.at(time.Minute)
	if got, want := reason(), "on a different API version · update Mac Studio"; got != want {
		t.Fatalf("before the rename: reason %q, want %q", got, want)
	}

	rig.rename("Studio")
	rig.at(5 * time.Minute)
	if got, want := reason(), "on a different API version · update Studio"; got != want {
		t.Errorf("reason %q, want %q", got, want)
	}
}

func TestEachNewConnectionThatListsIsReportedOnceBeforeItsShips(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var events []string
	record := func(e string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, e)
	}
	count := func() (n int) {
		mu.Lock()
		defer mu.Unlock()
		for _, e := range events {
			if e == "listed" {
				n++
			}
		}
		return n
	}
	rig := newOfflineRig(t, nil, func(r *relay.Relay) {
		r.Listed = func() { record("listed") }
		inner := r.Changed
		r.Changed = func() {
			if slices.Contains(held(t, r), aID+"/saltpaw") {
				record("ships")
			}
			inner()
		}
	})
	rig.waitHeld(aID + "/saltpaw")
	rig.eventually("Changed telling of the ships", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Contains(events, "ships")
	})
	mu.Lock()
	first := events[0]
	mu.Unlock()
	if first != "listed" || count() != 1 {
		t.Fatalf("first connection: %q, want it reported once, before its ships", events)
	}

	rig.mac.send(t, shipsFrame(aID+"/saltpaw", aID+"/brinehook"))
	rig.waitHeld(aID+"/brinehook", aID+"/saltpaw")
	if n := count(); n != 1 {
		t.Errorf("a second list on the connection made %d reports, want 1", n)
	}

	rig.mac.cut()
	rig.at(time.Minute)
	rig.eventually("the next connection reported", func() bool { return count() == 2 })
}

func TestAStationsCapabilitiesAreKeptFromItsLastVersionAnswerAndForgottenWithIt(t *testing.T) {
	t.Parallel()
	const cards = "crossed-need-cards"
	var toldWithout atomic.Bool
	rig := newOfflineRig(t, func(m *mac) { m.caps = []string{"ships", cards} }, func(r *relay.Relay) {
		r.Changed = func() {
			if !r.HasCapability(aID, cards) {
				toldWithout.Store(true)
			}
		}
	})
	has := func() bool { return rig.r.HasCapability(aID, cards) }
	rig.eventually("the capability", has)
	if rig.r.HasCapability(bID, cards) || rig.r.HasCapability(aID, "launch-orders") {
		t.Error("a capability is reported that no version answer listed")
	}

	rig.mac.set(func(m *mac) { m.silent = true })
	rig.mac.cut()
	rig.at(10 * time.Second)
	rig.eventually("the next subscription", rig.mac.subscribed)
	if !has() {
		t.Error("a failed probe forgot the capability")
	}

	rig.mac.set(func(m *mac) { m.silent, m.caps = false, []string{"ships"} })
	rig.mac.cut()
	rig.at(20 * time.Second)
	rig.eventually("the capability gone with an answer that lacks it", func() bool { return !has() })

	rig.mac.set(func(m *mac) { m.caps = []string{cards} })
	rig.mac.cut()
	rig.at(30 * time.Second)
	rig.eventually("the capability back", has)

	toldWithout.Store(false)
	rig.mac.set(func(m *mac) { m.versions = []int{99} })
	rig.mac.cut()
	rig.at(40 * time.Second)
	rig.eventually("the capability gone from a station with no shared version", func() bool { return !has() })
	rig.eventually("the change reported without it", toldWithout.Load)

	rig.mac.set(func(m *mac) { m.versions = []int{1} })
	rig.at(50 * time.Second)
	rig.eventually("the capability back with a shared version", has)
	rig.stations.set()
	rig.eventually("the capability forgotten once unpaired", func() bool { return !has() })
}
