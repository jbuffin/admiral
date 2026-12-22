package relay_test

// A boarded ship's bridge socket is relayed to the station that runs it, through this one.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/testnet"
)

type wsMessage struct {
	typ  websocket.MessageType
	data []byte
}

// wsEnd is one end of a socket: the browser's, or the station's side of a relayed one.
type wsEnd struct {
	c     *websocket.Conn
	got   chan wsMessage
	ended chan error // the read error that ended it, after every message is in got
}

func newEnd(t *testing.T, c *websocket.Conn) *wsEnd {
	t.Helper()
	c.SetReadLimit(-1)
	e := &wsEnd{c: c, got: make(chan wsMessage, 256), ended: make(chan error, 1)}
	t.Cleanup(func() { _ = c.CloseNow() })
	return e
}

func (e *wsEnd) read() {
	for {
		typ, data, err := e.c.Read(context.Background())
		if err != nil {
			e.ended <- err
			return
		}
		e.got <- wsMessage{typ, data}
	}
}

func (e *wsEnd) send(t *testing.T, typ websocket.MessageType, data []byte) {
	t.Helper()
	if err := e.c.Write(testCtx(t), typ, data); err != nil {
		t.Fatalf("writing %d bytes: %v", len(data), err)
	}
}

func (e *wsEnd) want(t *testing.T, typ websocket.MessageType, data []byte) {
	t.Helper()
	select {
	case m := <-e.got:
		if m.typ != typ || !bytes.Equal(m.data, data) {
			t.Fatalf("received %v of %d bytes %.80q, want %v of %d bytes %.80q", m.typ, len(m.data), m.data, typ, len(data), data)
		}
	case <-testCtx(t).Done():
		t.Fatalf("no message arrived, want %d bytes %.80q", len(data), data)
	}
}

// closed waits for the socket to end and returns its close code (-1 with no close frame) and reason.
func (e *wsEnd) closed(t *testing.T) (websocket.StatusCode, string) {
	t.Helper()
	select {
	case err := <-e.ended:
		var ce websocket.CloseError
		if errors.As(err, &ce) {
			return ce.Code, ce.Reason
		}
		return -1, ""
	case <-testCtx(t).Done():
		t.Fatal("the socket was not closed")
		return 0, ""
	}
}

// roundTrip passes one message each way.
func roundTrip(t *testing.T, browser, upstream *wsEnd, mark string) {
	t.Helper()
	browser.send(t, websocket.MessageText, []byte("from the browser "+mark))
	upstream.want(t, websocket.MessageText, []byte("from the browser "+mark))
	upstream.send(t, websocket.MessageBinary, []byte("from the station "+mark))
	browser.want(t, websocket.MessageBinary, []byte("from the station "+mark))
}

type bridgeDialSeen struct {
	path, query string
	header      http.Header
}

// bridgeStation stands in for the station that runs the ship. It counts only bridge dials: Run's feed dials too.
type bridgeStation struct {
	url   string
	dials chan bridgeDialSeen
	conns chan *wsEnd
	feeds chan struct{}
}

func newBridgeStation(t *testing.T, refuse http.HandlerFunc) *bridgeStation {
	t.Helper()
	s := &bridgeStation{dials: make(chan bridgeDialSeen, 16), conns: make(chan *wsEnd, 16), feeds: make(chan struct{}, 64)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/ws/v1/bridge/") && !strings.HasPrefix(r.URL.Path, "/ws/v1/chat/") {
			select {
			case s.feeds <- struct{}{}:
			default:
			}
			http.NotFound(w, r)
			return
		}
		s.dials <- bridgeDialSeen{r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Clone()}
		if refuse != nil {
			refuse(w, r)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		e := newEnd(t, c)
		s.conns <- e
		e.read()
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *bridgeStation) dialled(t *testing.T) bridgeDialSeen {
	t.Helper()
	return recv(t, testCtx(t), s.dials, "a bridge dial of the station")
}

func (s *bridgeStation) none(t *testing.T) {
	t.Helper()
	if n := len(s.dials); n != 0 {
		t.Errorf("the station got %d bridge dials, first %+v, want none", n, <-s.dials)
	}
}

// bridgeBoard is this Admiral serving over HTTP, paired with b under bID.
type bridgeBoard struct {
	url       string
	bystander *bridgeStation
	local     chan string
	stations  *paired
	relay     *relay.Relay
	served    chan struct{} // one per request this Admiral's handler has returned from
}

func newBridgeBoard(t *testing.T, b *bridgeStation, set ...func(*relay.Relay)) *bridgeBoard {
	t.Helper()
	bd := &bridgeBoard{bystander: newBridgeStation(t, nil), local: make(chan string, 4), stations: &paired{}, served: make(chan struct{}, 64)}
	bd.stations.set(
		auth.PairedStation{ID: aID, Name: "Bystander", URL: bd.bystander.url, Token: otherToken},
		auth.PairedStation{ID: bID, Name: "Barnacle", URL: b.url, Token: boardToken})
	bd.relay = &relay.Relay{Self: selfID, Stations: bd.stations,
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") },
		Local: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			bd.local <- r.URL.EscapedPath()
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.CloseNow()
			typ, data, err := c.Read(r.Context())
			if err == nil {
				_ = c.Write(r.Context(), typ, data)
				_, _, _ = c.Read(r.Context())
			}
		})}
	for _, f := range set {
		f(bd.relay)
	}
	h := (&server.Server{Hub: server.NewHub(), Modules: []server.Module{bd.relay}}).Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
		bd.served <- struct{}{}
	}))
	t.Cleanup(srv.Close)
	bd.url = srv.URL
	return bd
}

func (bd *bridgeBoard) dial(t *testing.T, path string, header ...string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	h := http.Header{"Origin": {bd.url}}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return websocket.Dial(testCtx(t), "ws"+strings.TrimPrefix(bd.url, "http")+path,
		&websocket.DialOptions{HTTPClient: noRedirect, HTTPHeader: h})
}

func bridgePath(station, rest string) string { return "/ws/v1/stations/" + station + "/bridge/" + rest }

func chatBridgePath(station, fleet string) string {
	return "/ws/v1/stations/" + station + "/chat/" + fleet + "/bridge"
}

// open is a browser's relayed socket and the station's side of it.
func (bd *bridgeBoard) open(t *testing.T, b *bridgeStation, rest string, header ...string) (browser, upstream *wsEnd) {
	t.Helper()
	return bd.openOn(t, bID, b, rest, header...)
}

func (bd *bridgeBoard) openOn(t *testing.T, id string, b *bridgeStation, rest string, header ...string) (browser, upstream *wsEnd) {
	t.Helper()
	c, resp, err := bd.dial(t, bridgePath(id, rest), header...)
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("the relayed bridge of %s was refused with %d: %v", rest, status, err)
	}
	browser = newEnd(t, c)
	go browser.read()
	return browser, recv(t, testCtx(t), b.conns, "the station accepting the relayed socket")
}

// refused dials and wants a plain HTTP answer: the status, as JSON with an error.
func (bd *bridgeBoard) refused(t *testing.T, path string, status int, header ...string) string {
	t.Helper()
	c, resp, err := bd.dial(t, path, header...)
	if err == nil {
		_ = c.CloseNow()
		t.Fatalf("%s was upgraded, want %d", path, status)
	}
	if resp == nil {
		t.Fatalf("%s: no HTTP answer: %v", path, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	var body struct{ Error string }
	if resp.StatusCode != status || resp.Header.Get("Content-Type") != "application/json" || json.Unmarshal(raw, &body) != nil || body.Error == "" {
		t.Errorf("%s answered %d %q %.200s, want %d with a JSON error", path, resp.StatusCode, resp.Header.Get("Content-Type"), raw, status)
	}
	return body.Error
}

func TestARelayedBridgeDialsTheShipsStationWithItsTokenAlone(t *testing.T) {
	t.Parallel()
	for name, rest := range map[string]string{"ship": "saltpaw", "crew boat": "saltpaw/crew/lookout"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBridgeStation(t, nil)
			bd := newBridgeBoard(t, b)
			c, resp, err := bd.dial(t, bridgePath(bID, rest)+"?token=fake-token-browser",
				"Authorization", "Bearer fake-token-browser", "Cookie", "admiral=fake-cookie-browser",
				"Sec-WebSocket-Protocol", "fake-token-browser")
			if err != nil {
				status := 0
				if resp != nil {
					status = resp.StatusCode
				}
				t.Fatalf("refused with %d: %v", status, err)
			}
			t.Cleanup(func() { _ = c.CloseNow() })
			got := b.dialled(t)
			if got.path != "/ws/v1/bridge/"+rest {
				t.Errorf("the station was dialled at %s", got.path)
			}
			if a := got.header.Get("Authorization"); a != "Bearer "+boardToken {
				t.Errorf("the station got Authorization %q", a)
			}
			if o, k := got.header.Get("Origin"), got.header.Get("Cookie"); o != "" || k != "" {
				t.Errorf("the station got Origin %q, Cookie %q, want neither", o, k)
			}
			if all := got.query + fmt.Sprint(got.header); strings.Contains(all, "fake-token-browser") || strings.Contains(all, "fake-cookie-browser") {
				t.Errorf("the browser's credentials reached the station: %s", all)
			}
			b.none(t)
			bd.bystander.none(t)
			if len(bd.local) != 0 {
				t.Errorf("also served here: %s", <-bd.local)
			}
		})
	}
}

func TestARelayedBridgePassesEveryMessageUnchangedInOrder(t *testing.T) {
	t.Parallel()
	b := newBridgeStation(t, nil)
	browser, upstream := newBridgeBoard(t, b).open(t, b, "saltpaw")
	every := make([]byte, 256)
	for i := range every {
		every[i] = byte(i)
	}
	messages := []wsMessage{
		{websocket.MessageText, []byte(`{"type":"join","api":"1","cols":111,"rows":33}`)},
		{websocket.MessageBinary, every},
		{websocket.MessageText, []byte(`{ "type":"added_later",  "x":null }`)},
		{websocket.MessageText, []byte("not JSON")},
		{websocket.MessageBinary, []byte{}},
	}
	for i := range 100 {
		messages = append(messages, wsMessage{websocket.MessageText, fmt.Appendf(nil, `{"type":"input","data":"%d"}`, i)})
	}
	for _, way := range []struct{ from, to *wsEnd }{{browser, upstream}, {upstream, browser}} {
		for _, m := range messages {
			way.from.send(t, m.typ, m.data)
		}
		for _, m := range messages {
			way.to.want(t, m.typ, m.data)
		}
	}
}

func TestARelayedBridgeCarriesMessagesAsLargeAsABridgeTakes(t *testing.T) {
	t.Parallel()
	b := newBridgeStation(t, nil)
	browser, upstream := newBridgeBoard(t, b).open(t, b, "saltpaw")
	paste := bytes.Repeat([]byte("p"), 1<<20)
	browser.send(t, websocket.MessageText, paste)
	upstream.want(t, websocket.MessageText, paste)
	join := bytes.Repeat([]byte("j"), 16<<20)
	upstream.send(t, websocket.MessageText, join)
	browser.want(t, websocket.MessageText, join)
}

func TestAMessageOverTheLimitIsNotRelayed(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fromBrowser bool
		size        int
	}{
		"from the browser": {true, 1<<20 + 1},
		"from the station": {false, 16<<20 + 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBridgeStation(t, nil)
			browser, upstream := newBridgeBoard(t, b).open(t, b, "saltpaw")
			from, to := upstream, browser
			if c.fromBrowser {
				from, to = browser, upstream
			}
			// The write may fail: the relay can close while it is still being sent.
			_ = from.c.Write(testCtx(t), websocket.MessageBinary, make([]byte, c.size))
			to.closed(t)
			if len(to.got) != 0 {
				t.Errorf("a message of %d bytes was relayed", len((<-to.got).data))
			}
		})
	}
}

func TestABrowserThatStopsReadingStallsTheStationsWrites(t *testing.T) {
	t.Parallel()
	b := newBridgeStation(t, nil)
	c, _, err := newBridgeBoard(t, b).dial(t, bridgePath(bID, "saltpaw"))
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	upstream := recv(t, testCtx(t), b.conns, "the station accepting the relayed socket")
	chunk := make([]byte, 1<<20)
	const most = 256
	for range most {
		// A write that stalls this long is the back-pressure.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := upstream.c.Write(ctx, websocket.MessageBinary, chunk)
		cancel()
		if err != nil {
			return
		}
	}
	t.Errorf("the relay took all %d MiB for a browser that reads nothing", most)
}

func TestEachBrowserHasItsOwnSocketToTheStation(t *testing.T) {
	t.Parallel()
	b := newBridgeStation(t, nil)
	bd := newBridgeBoard(t, b)
	one, upOne := bd.open(t, b, "saltpaw")
	two, upTwo := bd.open(t, b, "saltpaw")
	b.dialled(t)
	b.dialled(t)
	b.none(t)
	roundTrip(t, one, upOne, "one")
	roundTrip(t, two, upTwo, "two")
	go func() { _ = one.c.Close(websocket.StatusNormalClosure, "") }()
	upOne.closed(t)
	roundTrip(t, two, upTwo, "after the other left")
}

func TestClosingOneSideClosesTheOtherWithTheSameCodeAndReason(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		code   websocket.StatusCode
		reason string
		want   websocket.StatusCode
	}{
		"unsupported version": {websocket.StatusPolicyViolation, "unsupported api version 9", websocket.StatusPolicyViolation},
		"attach failed":       {websocket.StatusInternalError, "the ship's terminal could not be attached", websocket.StatusInternalError},
		"session ended":       {websocket.StatusGoingAway, "the session has ended", websocket.StatusGoingAway},
		"normal":              {websocket.StatusNormalClosure, "done", websocket.StatusNormalClosure},
		"no status":           {websocket.StatusNoStatusRcvd, "", websocket.StatusNormalClosure},
	} {
		for _, side := range []string{"the station", "the browser"} {
			t.Run(name+" from "+side, func(t *testing.T) {
				t.Parallel()
				b := newBridgeStation(t, nil)
				browser, upstream := newBridgeBoard(t, b).open(t, b, "saltpaw")
				from, to := upstream, browser
				if side == "the browser" {
					from, to = browser, upstream
				}
				go func() { _ = from.c.Close(c.code, c.reason) }()
				if code, reason := to.closed(t); code != c.want || reason != c.reason {
					t.Errorf("the other side closed with %d %q, want %d %q", code, reason, c.want, c.reason)
				}
			})
		}
	}
}

func TestASideDroppingWithoutACloseFrameClosesTheOther(t *testing.T) {
	t.Parallel()
	for _, side := range []string{"the station", "the browser"} {
		t.Run(side, func(t *testing.T) {
			t.Parallel()
			b := newBridgeStation(t, nil)
			bd := newBridgeBoard(t, b)
			browser, upstream := bd.open(t, b, "saltpaw")
			from, to := upstream, browser
			if side == "the browser" {
				from, to = browser, upstream
			}
			roundTrip(t, browser, upstream, "first")
			_ = from.c.CloseNow()
			if code, _ := to.closed(t); code != websocket.StatusGoingAway {
				t.Errorf("the other side closed with %d, want 1001", code)
			}
			// Once the relaying handler is done, any reconnect has been dialled.
			recv(t, testCtx(t), bd.served, "the relayed bridge's handler returning")
			b.dialled(t)
			b.none(t)
		})
	}
}

func TestAStationRefusingTheBridgeIsAPlainHTTPAnswer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ station, want int }{
		"no such ship":   {http.StatusNotFound, http.StatusNotFound},
		"unavailable":    {http.StatusServiceUnavailable, http.StatusServiceUnavailable},
		"unauthorized":   {http.StatusUnauthorized, http.StatusBadGateway},
		"forbidden":      {http.StatusForbidden, http.StatusBadGateway},
		"redirect":       {http.StatusTemporaryRedirect, http.StatusBadGateway},
		"found redirect": {http.StatusFound, http.StatusBadGateway},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			elsewhere := newBridgeStation(t, nil)
			b := newBridgeStation(t, func(w http.ResponseWriter, _ *http.Request) {
				if c.station >= 300 && c.station < 400 {
					w.Header().Set("Location", elsewhere.url+"/ws/v1/bridge/stolen")
				}
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(c.station)
				_, _ = io.WriteString(w, `<script>alert(1)</script>`)
			})
			c2, resp, err := newBridgeBoard(t, b).dial(t, bridgePath(bID, "saltpaw"))
			if err == nil {
				_ = c2.CloseNow()
				t.Fatal("the browser was upgraded though the station refused")
			}
			if resp == nil || resp.StatusCode != c.want {
				t.Fatalf("answered %+v (%v), want %d", resp, err, c.want)
			}
			if ct, loc := resp.Header.Get("Content-Type"), resp.Header.Get("Location"); ct != "application/json" || loc != "" {
				t.Errorf("served as %q with Location %q, want JSON and none", ct, loc)
			}
			b.dialled(t)
			b.none(t)
			elsewhere.none(t)
		})
	}
}

func TestAnOfflineStationsBridgeIsAGatewayError(t *testing.T) {
	t.Parallel()
	offline := testnet.DroppedURL(t)
	msg := newBridgeBoard(t, &bridgeStation{url: offline}).refused(t, bridgePath(bID, "saltpaw"), http.StatusBadGateway)
	if !strings.Contains(msg, "Barnacle") {
		t.Errorf("the error %q doesn't name the station", msg)
	}
}

func TestASlowStationsBridgeTimesOut(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	b := newBridgeStation(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	t.Cleanup(func() { close(release) })
	bd := newBridgeBoard(t, b, func(r *relay.Relay) { r.Timeout = 50 * time.Millisecond })
	bd.refused(t, bridgePath(bID, "saltpaw"), http.StatusGatewayTimeout)
}

func TestARequestThatIsNotAnUpgradeDialsNoOne(t *testing.T) {
	t.Parallel()
	b := newBridgeStation(t, nil)
	bd := newBridgeBoard(t, b)
	req, err := http.NewRequestWithContext(testCtx(t), http.MethodGet, bd.url+bridgePath(bID, "saltpaw"), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUpgradeRequired {
		t.Errorf("a plain GET answered %d, want 426", resp.StatusCode)
	}
	b.none(t)
}

func TestARefusedRelayedBridgeDialsNoOne(t *testing.T) {
	t.Parallel()
	type refusal struct {
		path   string
		status int
		says   string
		header []string
	}
	asStation := []string{"X-Test-Station", aID}
	unknown := strings.Repeat("c", 32)
	cases := map[string]refusal{
		"a station on to a third":       {path: bridgePath(bID, "saltpaw"), status: 403, header: asStation},
		"a station to this one by ID":   {path: bridgePath(selfID, "saltpaw"), status: 403, header: asStation},
		"a station to a crew boat":      {path: bridgePath(bID, "saltpaw/crew/lookout"), status: 403, header: asStation},
		"a station naming no station":   {path: bridgePath(unknown, "saltpaw"), status: 403, header: asStation},
		"an unpaired station":           {path: bridgePath(unknown, "saltpaw"), status: 404},
		"an unpaired station's boat":    {path: bridgePath(unknown, "saltpaw/crew/lookout"), status: 404},
		"session . on a paired station": {path: bridgePath(bID, "%2E"), status: 404},
	}
	for target, id := range map[string]string{"paired": bID, "own": selfID} {
		cases["session .. "+target] = refusal{path: bridgePath(id, "%2E%2E"), status: 404}
		cases["boat . "+target] = refusal{path: bridgePath(id, "saltpaw/crew/%2E"), status: 404}
		cases["boat .. "+target] = refusal{path: bridgePath(id, "saltpaw/crew/%2E%2E"), status: 404}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBridgeStation(t, nil)
			bd := newBridgeBoard(t, b)
			bd.refused(t, c.path, c.status, c.header...)
			b.none(t)
			bd.bystander.none(t)
			if len(bd.local) != 0 {
				t.Errorf("served here: %s", <-bd.local)
			}
		})
	}
}

func TestTheBridgeOfAStationStillJoiningIsNotDialled(t *testing.T) {
	t.Parallel()
	b := newBridgeStation(t, nil)
	bd := newBridgeBoard(t, b)
	bd.stations.set(auth.PairedStation{ID: bID, Name: "Barnacle", URL: b.url})
	if msg := bd.refused(t, bridgePath(bID, "saltpaw"), http.StatusServiceUnavailable); !strings.Contains(msg, "join") {
		t.Errorf("the error %q doesn't say the station hasn't finished joining", msg)
	}
	b.none(t)
}

func TestAShipOrBoatNameCannotSteerTheBridgeDial(t *testing.T) {
	t.Parallel()
	const name = "..%2F..%2Fpairing-codes%3F"
	for what, rest := range map[string]string{"session": name, "boat": "saltpaw/crew/" + name} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			b := newBridgeStation(t, nil)
			newBridgeBoard(t, b).open(t, b, rest)
			if got := b.dialled(t); !strings.EqualFold(got.path, "/ws/v1/bridge/"+rest) || got.query != "" {
				t.Errorf("the station was dialled at %s?%s", got.path, got.query)
			}
		})
	}
}

func TestABridgeForThisStationsOwnIDIsServedHere(t *testing.T) {
	t.Parallel()
	for name, rest := range map[string]string{"ship": "saltpaw", "crew boat": "saltpaw/crew/lookout"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBridgeStation(t, nil)
			bd := newBridgeBoard(t, b)
			c, _, err := bd.dial(t, bridgePath(selfID, rest))
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			browser := newEnd(t, c)
			go browser.read()
			if got := recv(t, testCtx(t), bd.local, "the local bridge"); got != "/ws/bridge/"+rest {
				t.Errorf("the local routes got %s", got)
			}
			browser.send(t, websocket.MessageText, []byte("ahoy"))
			browser.want(t, websocket.MessageText, []byte("ahoy"))
			b.none(t)
			bd.bystander.none(t)
		})
	}
}

func TestAnOwnBridgeWithNoLocalRoutesIsRefused(t *testing.T) {
	t.Parallel()
	bd := newBridgeBoard(t, newBridgeStation(t, nil), func(r *relay.Relay) { r.Local = nil })
	bd.refused(t, bridgePath(selfID, "saltpaw"), http.StatusServiceUnavailable)
}

func TestARelayedBridgeClosesWhenItsStationsPairingDoes(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(bystander, b auth.PairedStation) []auth.PairedStation
		closes bool
	}{
		"removed": {func(by, _ auth.PairedStation) []auth.PairedStation { return []auth.PairedStation{by} }, true},
		"a new token": {func(by, b auth.PairedStation) []auth.PairedStation {
			b.Token = "fake-token-station-b-again"
			return []auth.PairedStation{by, b}
		}, true},
		"a new URL": {func(by, b auth.PairedStation) []auth.PairedStation {
			b.URL = by.URL
			return []auth.PairedStation{by, b}
		}, true},
		"another station removed": {func(_, b auth.PairedStation) []auth.PairedStation { return []auth.PairedStation{b} }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBridgeStation(t, nil)
			bd := newBridgeBoard(t, b, func(r *relay.Relay) {
				r.After = func(time.Duration) <-chan time.Time { return nil }
			})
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
			// Run is watching the pairings once its feed has dialled.
			recv(t, testCtx(t), b.feeds, "Run's feed dial")
			browser, upstream := bd.open(t, b, "saltpaw")
			roundTrip(t, browser, upstream, "before")
			var other, otherUp *wsEnd
			if !c.closes {
				other, otherUp = bd.openOn(t, aID, bd.bystander, "saltpaw")
				roundTrip(t, other, otherUp, "bystander")
			}

			list := bd.stations.PairedStations()
			bd.stations.set(c.change(list[0], list[1])...)
			if c.closes {
				browser.closed(t)
				upstream.closed(t)
				return
			}
			// The bystander's bridge closing says the change has been handled.
			other.closed(t)
			otherUp.closed(t)
			roundTrip(t, browser, upstream, "after")
		})
	}
}

func TestARelayedChatBridgeDialsTheFleetsChatPathWithTheStationsTokenAlone(t *testing.T) {
	t.Parallel()
	b := newBridgeStation(t, nil)
	bd := newBridgeBoard(t, b)
	c, resp, err := bd.dial(t, chatBridgePath(bID, "w")+"?token=fake-token-browser",
		"Authorization", "Bearer fake-token-browser", "Cookie", "admiral=fake-cookie-browser")
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("refused with %d: %v", status, err)
	}
	browser := newEnd(t, c)
	go browser.read()
	upstream := recv(t, testCtx(t), b.conns, "the station accepting the relayed socket")
	got := b.dialled(t)
	if got.path != "/ws/v1/chat/w/bridge" {
		t.Errorf("the station was dialled at %s, want /ws/v1/chat/w/bridge", got.path)
	}
	if a := got.header.Get("Authorization"); a != "Bearer "+boardToken {
		t.Errorf("the station got Authorization %q", a)
	}
	if all := got.query + fmt.Sprint(got.header); strings.Contains(all, "fake-token-browser") || strings.Contains(all, "fake-cookie-browser") {
		t.Errorf("the browser's credentials reached the station: %s", all)
	}
	roundTrip(t, browser, upstream, "typing in the chat")
	b.none(t)
	bd.bystander.none(t)
	if len(bd.local) != 0 {
		t.Errorf("also served here: %s", <-bd.local)
	}
}

func TestAChatBridgeForThisStationsOwnIDIsServedHere(t *testing.T) {
	t.Parallel()
	b := newBridgeStation(t, nil)
	bd := newBridgeBoard(t, b)
	c, _, err := bd.dial(t, chatBridgePath(selfID, "w"))
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	browser := newEnd(t, c)
	go browser.read()
	if got := recv(t, testCtx(t), bd.local, "the local chat bridge"); got != "/ws/chat/w/bridge" {
		t.Errorf("the local routes got %s, want /ws/chat/w/bridge", got)
	}
	browser.send(t, websocket.MessageText, []byte("ahoy"))
	browser.want(t, websocket.MessageText, []byte("ahoy"))
	b.none(t)
	bd.bystander.none(t)
}

func TestARefusedRelayedChatBridgeDialsNoOne(t *testing.T) {
	t.Parallel()
	type refusal struct {
		path   string
		status int
		header []string
	}
	asStation := []string{"X-Test-Station", aID}
	unknown := strings.Repeat("c", 32)
	cases := map[string]refusal{
		"a station on to a third":      {chatBridgePath(bID, "w"), 403, asStation},
		"a station to this one by ID":  {chatBridgePath(selfID, "w"), 403, asStation},
		"an unpaired station":          {chatBridgePath(unknown, "w"), 404, nil},
		"fleet . on a paired station":  {chatBridgePath(bID, "%2E"), 404, nil},
		"fleet .. on a paired station": {chatBridgePath(bID, "%2E%2E"), 404, nil},
		"fleet . on this station":      {chatBridgePath(selfID, "%2E"), 404, nil},
		"fleet .. on this station":     {chatBridgePath(selfID, "%2E%2E"), 404, nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBridgeStation(t, nil)
			bd := newBridgeBoard(t, b)
			bd.refused(t, c.path, c.status, c.header...)
			b.none(t)
			bd.bystander.none(t)
			if len(bd.local) != 0 {
				t.Errorf("served here: %s", <-bd.local)
			}
		})
	}
}

func TestARequestForAChatBridgeThatIsNotAnUpgradeDialsNoOne(t *testing.T) {
	t.Parallel()
	b := newBridgeStation(t, nil)
	bd := newBridgeBoard(t, b)
	req, err := http.NewRequestWithContext(testCtx(t), http.MethodGet, bd.url+chatBridgePath(bID, "w"), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUpgradeRequired {
		t.Errorf("a plain GET answered %d, want 426", resp.StatusCode)
	}
	b.none(t)
}

// An older station's auth refuses the new path with 401 before any route runs.
func TestAStationRefusingTheChatBridgeIsAPlainHTTPAnswer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ station, want int }{
		"no such chat session": {http.StatusNotFound, http.StatusNotFound},
		"an older station":     {http.StatusUnauthorized, http.StatusBadGateway},
		"forbidden":            {http.StatusForbidden, http.StatusBadGateway},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBridgeStation(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(c.station)
				_, _ = io.WriteString(w, `<script>alert(1)</script>`)
			})
			c2, resp, err := newBridgeBoard(t, b).dial(t, chatBridgePath(bID, "w"))
			if err == nil {
				_ = c2.CloseNow()
				t.Fatal("the browser was upgraded though the station refused")
			}
			if resp == nil || resp.StatusCode != c.want {
				t.Fatalf("answered %+v (%v), want %d", resp, err, c.want)
			}
			if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("served as %q, want JSON", ct)
			}
			if got := b.dialled(t); got.path != "/ws/v1/chat/w/bridge" {
				t.Errorf("the station was dialled at %s, want /ws/v1/chat/w/bridge", got.path)
			}
			b.none(t)
		})
	}
}

// The ship namespace is closed to "_" here as well as on the station, so no stand-in is reached as a ship.
func TestTheShipBridgeRouteRefusesEverySessionStartingWithAnUnderscore(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"_chat-w", "_chat", "_setup", "_other", "_admiral"} {
		for target, id := range map[string]string{"paired": bID, "own": selfID} {
			for what, rest := range map[string]string{"ship": name, "crew boat": name + "/crew/lookout"} {
				t.Run(name+" "+what+" on "+target, func(t *testing.T) {
					t.Parallel()
					b := newBridgeStation(t, nil)
					bd := newBridgeBoard(t, b)
					bd.refused(t, bridgePath(id, rest), http.StatusNotFound)
					b.none(t)
					bd.bystander.none(t)
					if len(bd.local) != 0 {
						t.Errorf("served here: %s", <-bd.local)
					}
				})
			}
		}
	}
}

func TestAShipWithAnUnderscoreInsideItsNameStillOpens(t *testing.T) {
	t.Parallel()
	b := newBridgeStation(t, nil)
	browser, upstream := newBridgeBoard(t, b).open(t, b, "salt_paw")
	roundTrip(t, browser, upstream, "a ship named salt_paw")
	if got := b.dialled(t); got.path != "/ws/v1/bridge/salt_paw" {
		t.Errorf("the station was dialled at %s", got.path)
	}
}

func TestARelayedChatBridgeClosesWhenItsStationIsRemoved(t *testing.T) {
	t.Parallel()
	b := newBridgeStation(t, nil)
	bd := newBridgeBoard(t, b, func(r *relay.Relay) {
		r.After = func(time.Duration) <-chan time.Time { return nil }
	})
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
	// Run is watching the pairings once its feed has dialled.
	recv(t, testCtx(t), b.feeds, "Run's feed dial")
	c, _, err := bd.dial(t, chatBridgePath(bID, "w"))
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	browser := newEnd(t, c)
	go browser.read()
	upstream := recv(t, testCtx(t), b.conns, "the station accepting the relayed socket")
	roundTrip(t, browser, upstream, "before")

	list := bd.stations.PairedStations()
	bd.stations.set(list[0])
	browser.closed(t)
	upstream.closed(t)
}
