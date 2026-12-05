package relay_test

// A conversation opened on another station's ship is relayed to it, and only what was opened comes back.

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
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
)

type msg = map[string]any

const cID = "cccccccccccccccccccccccccccccccc"

// convLink is one socket the station accepted: Run's feed, which says nothing, or a conversation's.
type convLink struct {
	header http.Header
	path   string
	c      *websocket.Conn
	got    chan msg
	ended  chan struct{}
}

func (l *convLink) next(t *testing.T) msg {
	t.Helper()
	select {
	case m := <-l.got:
		return m
	case <-testCtx(t).Done():
		t.Fatal("the station got no further message")
		return nil
	}
}

func (l *convLink) want(t *testing.T, want msg) {
	t.Helper()
	if got := l.next(t); !maps.Equal(got, want) {
		t.Errorf("the station got %v, want %v", got, want)
	}
}

func (l *convLink) say(t *testing.T, m msg) {
	t.Helper()
	b, _ := json.Marshal(m)
	if err := l.c.Write(testCtx(t), websocket.MessageText, b); err != nil {
		t.Fatalf("the station writing %.80s: %v", b, err)
	}
}

func (l *convLink) gone(t *testing.T, what string) {
	t.Helper()
	recv(t, testCtx(t), l.ended, what+" closing the socket to the station")
}

// wantSet reads n messages and wants these "type ship crew", in any order.
func wantSet(t *testing.T, l *convLink, n int, want ...string) {
	t.Helper()
	var got []string
	for range n {
		m := l.next(t)
		got = append(got, fmt.Sprintf("%v %v %v", m["type"], m["ship"], m["crew"]))
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("the station got %q, want %q", got, want)
	}
}

type convStation struct {
	url      string
	dials    chan http.Header
	accepted chan *convLink
	upstream chan *convLink // the sockets that have said something
}

// newConvStation serves a ships socket that records what it is told. before may take over the nth dial, and
// deaf makes the nth socket stop reading after its first message.
func newConvStation(t *testing.T, before func(n int, w http.ResponseWriter, r *http.Request) bool, deaf ...int) *convStation {
	t.Helper()
	s := &convStation{dials: make(chan http.Header, 256), accepted: make(chan *convLink, 256), upstream: make(chan *convLink, 256)}
	var mu sync.Mutex
	n := 0
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n++
		nth := n
		mu.Unlock()
		select {
		case s.dials <- r.Header.Clone():
		default:
		}
		if before != nil && before(nth, w, r) {
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.SetReadLimit(-1)
		l := &convLink{header: r.Header.Clone(), path: r.URL.Path, c: c, got: make(chan msg, 256), ended: make(chan struct{})}
		defer close(l.ended)
		for _, frame := range []string{`{"type":"hello","version":"1","commit":"x"}`, `{"type":"ships","ships":[]}`} {
			if c.Write(r.Context(), websocket.MessageText, []byte(frame)) != nil {
				return
			}
		}
		s.accepted <- l
		for first := true; ; first = false {
			_, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			var m msg
			_ = json.Unmarshal(data, &m)
			l.got <- m
			if first {
				s.upstream <- l
				if slices.Contains(deaf, nth) {
					<-stop
					return
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(stop) })
	s.url = srv.URL
	return s
}

func (s *convStation) link(t *testing.T) *convLink {
	t.Helper()
	return recv(t, testCtx(t), s.upstream, "a conversation socket to the station")
}

func (s *convStation) undialled(t *testing.T, what string) {
	t.Helper()
	if n := len(s.dials); n != 0 {
		t.Errorf("%s was dialled %d times, want none", what, n)
	}
}

type convBoard struct {
	url                string
	bystander, joining *convStation
	local              chan msg // what this Admiral's own conversation handlers were given
	stations           *paired
	relay              *relay.Relay
}

func newConvBoard(t *testing.T, b *convStation, set ...func(*relay.Relay)) *convBoard {
	t.Helper()
	bd := &convBoard{bystander: newConvStation(t, nil), joining: newConvStation(t, nil), local: make(chan msg, 64), stations: &paired{}}
	bd.stations.set(
		auth.PairedStation{ID: aID, Name: "Bystander", URL: bd.bystander.url, Token: otherToken},
		auth.PairedStation{ID: bID, Name: "Barnacle", URL: b.url, Token: boardToken},
		auth.PairedStation{ID: cID, Name: "Joining", URL: bd.joining.url})
	bd.relay = &relay.Relay{Self: selfID, Stations: bd.stations,
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") }}
	for _, f := range set {
		f(bd.relay)
	}
	spy := func(_ context.Context, _ *server.Client, raw json.RawMessage) {
		var m msg
		_ = json.Unmarshal(raw, &m)
		bd.local <- m
	}
	srv := httptest.NewServer((&server.Server{Hub: server.NewHub(), Modules: []server.Module{bd.relay},
		StationOf: bd.relay.StationOf,
		Messages:  bd.relay.Messages(map[string]server.MessageHandler{"conversation_open": spy, "conversation_close": spy, "fleet_open": spy, "fleet_close": spy}),
	}).Handler())
	t.Cleanup(srv.Close)
	bd.url = srv.URL
	return bd
}

// convBrowser is a browser of this Admiral; got holds all it is sent but the greeting.
type convBrowser struct {
	c   *websocket.Conn
	got chan msg
}

func (bd *convBoard) browser(t *testing.T, header ...string) *convBrowser {
	t.Helper()
	h := http.Header{"Origin": {bd.url}, "Cookie": {"admiral=fake-cookie-browser"}}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	c, _, err := websocket.Dial(testCtx(t), "ws"+strings.TrimPrefix(bd.url, "http")+"/ws/v1", &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		t.Fatalf("dialling this Admiral: %v", err)
	}
	c.SetReadLimit(-1)
	t.Cleanup(func() { _ = c.CloseNow() })
	br := &convBrowser{c: c, got: make(chan msg, 256)}
	go func() {
		for {
			_, data, err := c.Read(context.Background())
			if err != nil {
				return
			}
			var m msg
			if json.Unmarshal(data, &m) == nil && m["type"] != "hello" {
				br.got <- m
			}
		}
	}()
	return br
}

func (br *convBrowser) say(t *testing.T, m msg) {
	t.Helper()
	b, _ := json.Marshal(m)
	if err := br.c.Write(testCtx(t), websocket.MessageText, b); err != nil {
		t.Fatalf("the browser writing %s: %v", b, err)
	}
}

func (br *convBrowser) next(t *testing.T) msg {
	t.Helper()
	select {
	case m := <-br.got:
		return m
	case <-testCtx(t).Done():
		t.Fatal("the browser got no further message")
		return nil
	}
}

// wantPush reads the browser's next message and wants the push marked mark.
func (br *convBrowser) wantPush(t *testing.T, mark string) {
	t.Helper()
	if m := br.next(t); m["mark"] != mark {
		t.Errorf("the browser got %.200v, want the push marked %q next", m, mark)
	}
}

func openMsg(ship, crew, station string) msg {
	return convMsg("conversation_open", ship, crew, station)
}

func closeMsg(ship, crew, station string) msg {
	return convMsg("conversation_close", ship, crew, station)
}

func convMsg(typ, ship, crew, station string) msg {
	m := msg{"type": typ, "ship": ship}
	if crew != "" {
		m["crew"] = crew
	}
	if station != "" {
		m["station"] = station
	}
	return m
}

func pushMsg(ship, crew, mark string) msg {
	m := convMsg("conversation", ship, crew, "")
	m["mark"] = mark
	return m
}

// reachedHereOnly sends a local open and wants it to be the first thing the local handlers hear.
func (bd *convBoard) reachedHereOnly(t *testing.T, br *convBrowser) {
	t.Helper()
	br.say(t, openMsg("marker", "", ""))
	if got := recv(t, testCtx(t), bd.local, "the local marker"); got["ship"] != "marker" {
		t.Errorf("this Admiral's own handlers were given %v, addressed to another station", got)
	}
}

// openRoundTrip opens on a station br has not opened on and reads its push back, so br's earlier messages were dealt with first.
func openRoundTrip(t *testing.T, br *convBrowser, s *convStation, id string) {
	t.Helper()
	br.say(t, openMsg("later", "", id))
	l := s.link(t)
	l.want(t, openMsg("later", "", ""))
	l.say(t, pushMsg("later", "", "round trip"))
	br.wantPush(t, "round trip")
}

func immediately(r *relay.Relay) {
	r.After = func(time.Duration) <-chan time.Time {
		c := make(chan time.Time, 1)
		c <- time.Time{}
		return c
	}
}

func TestAConversationOpenReachesTheShipsStationWithItsTokenAlone(t *testing.T) {
	t.Parallel()
	for name, crew := range map[string]string{"ship": "", "crew boat": "scout"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newConvStation(t, nil)
			bd := newConvBoard(t, b)
			br := bd.browser(t)
			br.say(t, openMsg("saltpaw", crew, bID))
			bd.reachedHereOnly(t, br)
			l := b.link(t)
			l.want(t, openMsg("saltpaw", crew, ""))
			if a := l.header.Get("Authorization"); l.path != "/ws/v1" || a != "Bearer "+boardToken {
				t.Errorf("the station was dialled at %s with Authorization %q", l.path, a)
			}
			if o, k := l.header.Get("Origin"), l.header.Get("Cookie"); o != "" || k != "" {
				t.Errorf("the station got Origin %q, Cookie %q, want neither", o, k)
			}
			openRoundTrip(t, br, bd.bystander, aID)
			if n := len(bd.bystander.dials); n != 1 {
				t.Errorf("another station was dialled %d times, want once, for its own open", n)
			}
		})
	}
}

func TestAConversationAddressedElsewhereNeverReachesThisStationsOwn(t *testing.T) {
	t.Parallel()
	for name, station := range map[string]string{"paired": bID, "unknown": strings.Repeat("d", 32), "still joining": cID} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bd := newConvBoard(t, newConvStation(t, nil))
			br := bd.browser(t)
			br.say(t, openMsg("saltpaw", "", station))
			br.say(t, openMsg("saltpaw", "scout", station))
			br.say(t, closeMsg("saltpaw", "", station))
			// Written by hand: the look-alike key has to come after the exact one, and a marshalled map sorts it first.
			for _, lookalike := range []string{"Station", "STATION"} {
				raw := fmt.Sprintf(`{"type":"conversation_open","ship":"saltpaw","station":%q,%q:""}`, station, lookalike)
				if err := br.c.Write(testCtx(t), websocket.MessageText, []byte(raw)); err != nil {
					t.Fatalf("the browser writing %s: %v", raw, err)
				}
			}
			bd.reachedHereOnly(t, br)
		})
	}
}

func TestAConversationForThisStationIsServedHere(t *testing.T) {
	t.Parallel()
	for name, station := range map[string]string{"no station": "", "own ID": selfID} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newConvStation(t, nil)
			bd := newConvBoard(t, b)
			br := bd.browser(t)
			for _, m := range []msg{openMsg("saltpaw", "scout", station), closeMsg("saltpaw", "scout", station)} {
				br.say(t, m)
				if got := recv(t, testCtx(t), bd.local, "the local handler"); !maps.Equal(got, m) {
					t.Errorf("the local handler was given %v, want %v", got, m)
				}
			}
			openRoundTrip(t, br, bd.bystander, aID)
			b.undialled(t, "another station")
		})
	}
}

func TestAnOpenForAnUnknownOrJoiningStationIsIgnored(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	bd := newConvBoard(t, b)
	br := bd.browser(t)
	br.say(t, openMsg("ghost", "", strings.Repeat("d", 32)))
	br.say(t, openMsg("ghost", "", cID))
	br.say(t, openMsg("saltpaw", "", bID))
	l := b.link(t)
	l.say(t, pushMsg("saltpaw", "", "first"))
	br.wantPush(t, "first")
	bd.joining.undialled(t, "a station that hasn't finished joining")
	bd.bystander.undialled(t, "another station")
}

func TestARelayedAckAndPushCarryTheStationTheyCameFrom(t *testing.T) {
	t.Parallel()
	for name, crew := range map[string]string{"ship": "", "crew boat": "scout"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newConvStation(t, nil)
			br := newConvBoard(t, b).browser(t)
			br.say(t, openMsg("saltpaw", crew, bID))
			l := b.link(t)
			ack := convMsg("conversation_opened", "saltpaw", crew, "")
			push := convMsg("conversation", "saltpaw", crew, "a-station-b-claims-to-be")
			push["items"] = []any{map[string]any{"id": "u-1", "text": "ahoy"}}
			push["added_later"] = true
			for _, sent := range []msg{ack, push} {
				l.say(t, sent)
				want := maps.Clone(sent)
				want["station"] = bID
				got, _ := json.Marshal(br.next(t))
				if w, _ := json.Marshal(want); string(got) != string(w) {
					t.Errorf("the browser got %s, want %s", got, w)
				}
			}
		})
	}
}

func TestOnlyWhatTheBrowserOpenedIsForwarded(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		crew   string
		unsent []msg
	}{
		"a ship": {"", []msg{
			{"type": "ships", "ships": []any{}},
			pushMsg("other", "", "unopened ship"),
			pushMsg("saltpaw", "scout", "unopened boat"),
			convMsg("conversation_opened", "other", "", ""),
			{"type": "attention", "ship": "saltpaw"},
			{"type": "conversation", "Ship": "saltpaw", "mark": "capitalised key"},
		}},
		"a crew boat": {"scout", []msg{
			pushMsg("saltpaw", "", "the ship itself"),
			pushMsg("saltpaw", "lookout", "another boat"),
			{"type": "conversation", "ship": "saltpaw", "Crew": "scout", "mark": "capitalised key"},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newConvStation(t, nil)
			br := newConvBoard(t, b).browser(t)
			br.say(t, openMsg("saltpaw", c.crew, bID))
			l := b.link(t)
			for _, m := range c.unsent {
				l.say(t, m)
			}
			l.say(t, pushMsg("saltpaw", c.crew, "held"))
			br.wantPush(t, "held")
		})
	}
}

func TestEachBrowserHasItsOwnConversationSocketToTheStation(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	bd := newConvBoard(t, b)
	one, two := bd.browser(t), bd.browser(t)
	one.say(t, openMsg("saltpaw", "", bID))
	first := b.link(t)
	two.say(t, openMsg("saltpaw", "", bID))
	second := b.link(t)
	first.say(t, pushMsg("saltpaw", "", "for one"))
	one.wantPush(t, "for one")
	second.say(t, pushMsg("saltpaw", "", "for two"))
	two.wantPush(t, "for two")
}

func TestAConversationCloseIsPassedOnAndTheLastOneClosesTheSocket(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	br := newConvBoard(t, b).browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	l := b.link(t)
	l.want(t, openMsg("saltpaw", "", ""))
	br.say(t, openMsg("saltpaw", "scout", bID))
	l.want(t, openMsg("saltpaw", "scout", ""))
	br.say(t, closeMsg("saltpaw", "scout", bID))
	l.want(t, closeMsg("saltpaw", "scout", ""))
	l.say(t, pushMsg("saltpaw", "scout", "closed"))
	l.say(t, pushMsg("saltpaw", "", "still open"))
	br.wantPush(t, "still open")
	br.say(t, closeMsg("saltpaw", "", bID))
	l.want(t, closeMsg("saltpaw", "", ""))
	l.gone(t, "closing the last open")
}

func TestABrowserLeavingClosesItsConversationSocket(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	br := newConvBoard(t, b).browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	l := b.link(t)
	_ = br.c.CloseNow()
	l.gone(t, "the browser leaving")
}

func TestARepeatedConversationOpenIsForwardedAgain(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	br := newConvBoard(t, b).browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	l := b.link(t)
	l.want(t, openMsg("saltpaw", "", ""))
	br.say(t, openMsg("saltpaw", "", bID))
	l.want(t, openMsg("saltpaw", "", ""))
}

func TestASeventeenthOpenClosesTheOldestOnTheStation(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	br := newConvBoard(t, b).browser(t)
	br.say(t, openMsg("ship01", "", bID))
	l := b.link(t)
	l.want(t, openMsg("ship01", "", ""))
	for i := 2; i <= 16; i++ {
		ship := fmt.Sprintf("ship%02d", i)
		br.say(t, openMsg(ship, "", bID))
		l.want(t, openMsg(ship, "", ""))
	}
	br.say(t, openMsg("ship17", "", bID))
	wantSet(t, l, 2, "conversation_close ship01 <nil>", "conversation_open ship17 <nil>")
	l.say(t, pushMsg("ship01", "", "dropped"))
	l.say(t, pushMsg("ship02", "", "kept"))
	br.wantPush(t, "kept")
}

func TestASlowStationDoesNotHoldUpTheBrowsersSocket(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	b := newConvStation(t, func(_ int, _ http.ResponseWriter, r *http.Request) bool {
		select {
		case <-release:
			return false
		case <-r.Context().Done():
			return true
		}
	})
	bd := newConvBoard(t, b)
	br := bd.browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	recv(t, testCtx(t), b.dials, "the dial of the slow station")
	br.say(t, openMsg("saltpaw", "scout", bID))
	bd.reachedHereOnly(t, br)
	close(release)
	wantSet(t, b.link(t), 2, "conversation_open saltpaw <nil>", "conversation_open saltpaw scout")
}

func TestADownStationIsRedialledWithAGrowingPauseUntilItTakesTheOpen(t *testing.T) {
	t.Parallel()
	const down = 4
	b := newConvStation(t, func(n int, w http.ResponseWriter, _ *http.Request) bool {
		if n > down {
			return false
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	})
	pauses := make(chan time.Duration, 64)
	br := newConvBoard(t, b, func(r *relay.Relay) {
		r.After = func(d time.Duration) <-chan time.Time {
			pauses <- d
			c := make(chan time.Time, 1)
			c <- time.Time{}
			return c
		}
	}).browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	l := b.link(t)
	l.want(t, openMsg("saltpaw", "", ""))
	var last time.Duration
	for range down {
		d := recv(t, testCtx(t), pauses, "a pause before redialling")
		if d <= last {
			t.Errorf("paused %v after %v, want a growing pause", d, last)
		}
		last = d
	}
	l.say(t, pushMsg("saltpaw", "", "first"))
	br.wantPush(t, "first")
}

func TestARepairingAfterAGrownPauseRedialsAtOnce(t *testing.T) {
	t.Parallel()
	const down = 4
	b := newConvStation(t, func(n int, w http.ResponseWriter, _ *http.Request) bool {
		if n > down {
			return false
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	})
	pauses := make(chan time.Duration, 64)
	var stuck atomic.Bool
	bd := newConvBoard(t, b, func(r *relay.Relay) {
		r.After = func(d time.Duration) <-chan time.Time {
			c := make(chan time.Time, 1)
			if !stuck.Load() {
				c <- time.Time{}
			}
			pauses <- d
			return c
		}
	})
	br := bd.browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	l := b.link(t)
	for range down {
		recv(t, testCtx(t), pauses, "a pause before redialling")
	}
	// From here a pause never ends, so only a redial that asks for none can arrive.
	stuck.Store(true)
	list := bd.stations.PairedStations()
	list[1].Token = "fake-token-station-b-again"
	bd.stations.set(list...)
	_ = l.c.CloseNow()
	select {
	case again := <-b.upstream:
		if a := again.header.Get("Authorization"); a != "Bearer fake-token-station-b-again" {
			t.Errorf("the station was redialled with Authorization %q, want the new pairing's", a)
		}
		again.want(t, openMsg("saltpaw", "", ""))
		br.say(t, closeMsg("saltpaw", "", bID))
	case d := <-pauses:
		t.Fatalf("paused %v before redialling a station that was paired again", d)
	case <-testCtx(t).Done():
		t.Fatal("the station was not redialled")
	}
}

func TestADroppedConversationSocketIsRedialledAndEveryHeldOpenSentAgain(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	br := newConvBoard(t, b, immediately).browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	br.say(t, openMsg("saltpaw", "scout", bID))
	br.say(t, openMsg("closed", "", bID))
	l := b.link(t)
	for range 3 {
		l.next(t)
	}
	br.say(t, closeMsg("closed", "", bID))
	l.want(t, closeMsg("closed", "", ""))
	_ = l.c.CloseNow()
	again := b.link(t)
	wantSet(t, again, 2, "conversation_open saltpaw <nil>", "conversation_open saltpaw scout")
	again.say(t, pushMsg("saltpaw", "", "after"))
	br.wantPush(t, "after")
}

func TestAConversationDialIsBoundedByTheRelaysTimeout(t *testing.T) {
	t.Parallel()
	arrived := make(chan struct{})
	b := newConvStation(t, func(n int, _ http.ResponseWriter, r *http.Request) bool {
		if n > 1 {
			return false
		}
		close(arrived)
		<-r.Context().Done()
		return true
	})
	limited := make(chan time.Duration, 1)
	// Only the first dial gets a limit, which passes once the station has it.
	var dials atomic.Int32
	deadline := func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancelCause(parent)
		if dials.Add(1) == 1 {
			limited <- d
			go func() {
				select {
				case <-arrived:
					cancel(context.DeadlineExceeded)
				case <-ctx.Done():
				}
			}()
		}
		return ctx, func() { cancel(nil) }
	}
	br := newConvBoard(t, b, immediately, func(r *relay.Relay) { r.Timeout, r.Deadline = picked, deadline }).browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	b.link(t).want(t, openMsg("saltpaw", "", ""))
	select {
	case d := <-limited:
		if d != picked {
			t.Errorf("the dial got a %s limit, want the relay's timeout", d)
		}
	default:
		t.Error("the dial did not take its limit from the relay's Deadline")
	}
}

func TestAStationThatStopsAnsweringPingsIsRedialled(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil, 1)
	br := newConvBoard(t, b, immediately, func(r *relay.Relay) { r.PingEvery = 100 * time.Millisecond }).browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	b.link(t)
	b.link(t).want(t, openMsg("saltpaw", "", ""))
}

func TestAConversationDialNeverFollowsARedirect(t *testing.T) {
	t.Parallel()
	elsewhere := newConvStation(t, nil)
	b := newConvStation(t, func(_ int, w http.ResponseWriter, r *http.Request) bool {
		http.Redirect(w, r, elsewhere.url+"/ws/v1", http.StatusTemporaryRedirect)
		return true
	})
	br := newConvBoard(t, b, immediately).browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	// A second dial says the first redirect has been dealt with.
	for range 2 {
		recv(t, testCtx(t), b.dials, "a dial of the redirecting station")
	}
	elsewhere.undialled(t, "the redirect's target")
}

func TestAConversationMessageFromAStationIsReadUpToTheStationLimit(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	br := newConvBoard(t, b, immediately).browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	l := b.link(t)
	large := pushMsg("saltpaw", "", "large")
	large["text"] = strings.Repeat("x", 15<<20)
	l.say(t, large)
	br.wantPush(t, "large")
	over := pushMsg("saltpaw", "", "over")
	over["text"] = strings.Repeat("x", 16<<20)
	b2, _ := json.Marshal(over)
	// The write may fail: the relay can close while it is still being sent.
	_ = l.c.Write(testCtx(t), websocket.MessageText, b2)
	again := b.link(t)
	again.say(t, pushMsg("saltpaw", "", "after"))
	br.wantPush(t, "after")
}

func TestAStationsOwnSocketIsNeverRelayedForIt(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	bd := newConvBoard(t, b)
	station := bd.browser(t, "X-Test-Station", aID)
	station.say(t, openMsg("from-a-station", "", bID))
	// The local open after it reaching the handler says the one before was dealt with.
	bd.reachedHereOnly(t, station)
	window := bd.browser(t)
	window.say(t, openMsg("from-a-window", "", bID))
	l := b.link(t)
	l.want(t, openMsg("from-a-window", "", ""))
	l.say(t, pushMsg("from-a-window", "", "round trip"))
	window.wantPush(t, "round trip")
	if n := len(b.dials); n != 1 {
		t.Errorf("the station was dialled %d times, want once, for the window alone", n)
	}
}

// runningBoard is a board whose Run is watching the pairings, with saltpaw open on b.
func runningBoard(t *testing.T, b *convStation) (*convBoard, *convBrowser, *convLink) {
	t.Helper()
	bd := newConvBoard(t, b, immediately)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); bd.relay.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Run did not return after its context ended")
		}
	})
	// Run is watching the pairings once its feed is connected.
	recv(t, testCtx(t), b.accepted, "Run's feed")
	br := bd.browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	l := b.link(t)
	l.want(t, openMsg("saltpaw", "", ""))
	return bd, br, l
}

func TestAChangedPairingRedialsAndSendsTheHeldOpensAgain(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		token string
		moved bool
	}{
		"a new token": {token: "fake-token-station-b-again"},
		"a new URL":   {token: boardToken, moved: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newConvStation(t, nil)
			bd, br, l := runningBoard(t, b)
			at := b
			if c.moved {
				at = newConvStation(t, nil)
			}
			list := bd.stations.PairedStations()
			list[1].Token, list[1].URL = c.token, at.url
			bd.stations.set(list...)
			l.gone(t, "the pairing change")
			again := at.link(t)
			if a := again.header.Get("Authorization"); a != "Bearer "+c.token {
				t.Errorf("the station was redialled with Authorization %q, want the new pairing's", a)
			}
			again.want(t, openMsg("saltpaw", "", ""))
			again.say(t, pushMsg("saltpaw", "", "after"))
			br.wantPush(t, "after")
		})
	}
}

func TestUnpairingAStationClosesItsConversationSocketForGood(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	bd, br, l := runningBoard(t, b)
	before := len(b.dials)
	list := bd.stations.PairedStations()
	bd.stations.set(list[0], list[2])
	l.gone(t, "unpairing the station")
	openRoundTrip(t, br, bd.bystander, aID)
	if n := len(b.dials); n != before {
		t.Errorf("the station was dialled %d times, want none after the %d before it was unpaired", n, before)
	}
}

func TestAnotherStationsUnpairingLeavesAConversationSocketOpen(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	bd, br, l := runningBoard(t, b)
	br.say(t, openMsg("parrot", "", aID))
	other := bd.bystander.link(t)
	list := bd.stations.PairedStations()
	bd.stations.set(list[1], list[2])
	// The bystander's socket closing says the change has been handled.
	other.gone(t, "removing its station")
	l.say(t, pushMsg("saltpaw", "", "after"))
	br.wantPush(t, "after")
}
