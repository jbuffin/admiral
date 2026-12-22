package relay

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/auth"
)

const (
	// What the station's bridge socket reads from a browser.
	maxFromBrowser = 1 << 20
	// A join reply carries the scrollback, and a station queues at most this much for one browser.
	maxFromStation = 16 << 20
	// As long as a station's own bridge socket gives a browser to take one message.
	bridgeWriteTimeout = 10 * time.Second
)

// relayedBridge is one browser's bridge socket and the station's socket behind it, no other browser's.
type relayedBridge struct {
	station           auth.PairedStation
	browser, upstream *websocket.Conn
	once              sync.Once
}

func (r *Relay) bridgeRoutes(mux *http.ServeMux) {
	const bridge = "GET /ws/stations/{id}/bridge/{session}"
	mux.HandleFunc(bridge, r.serveBridge)
	mux.HandleFunc(bridge+"/crew/{name}", r.serveBridge)
	mux.HandleFunc("GET /ws/stations/{id}/chat/{fleet}/bridge", r.serveChatBridge)
}

// serveBridge relays a bridge socket to the station that runs the ship, passing every message as it is.
func (r *Relay) serveBridge(w http.ResponseWriter, req *http.Request) {
	path, raw, ok := r.shipTarget(w, req)
	if !ok {
		return
	}
	if req.PathValue("id") == r.Self {
		r.serveOwn(w, req, "/ws/bridge"+path, "/ws/bridge"+raw, "this station can't serve its ships yet")
		return
	}
	r.relayBridge(w, req, "/ws/v1/bridge"+raw)
}

// serveChatBridge relays a bridge socket to a fleet's AdmiralBot terminal; the station names the session from the fleet.
func (r *Relay) serveChatBridge(w http.ResponseWriter, req *http.Request) {
	if r.refuseStationCaller(w, req, "a station can't reach a chat through another station") {
		return
	}
	fleet := req.PathValue("fleet")
	// "." and ".." survive escaping and would name another route.
	if fleet == "." || fleet == ".." {
		writeError(w, http.StatusNotFound, "fleet not found")
		return
	}
	if req.PathValue("id") == r.Self {
		path := "/ws/chat/" + fleet + "/bridge"
		r.serveOwn(w, req, path, "/ws/chat/"+url.PathEscape(fleet)+"/bridge", "this station can't serve its fleets yet")
		return
	}
	r.relayBridge(w, req, "/ws/v1/chat/"+url.PathEscape(fleet)+"/bridge")
}

// relayBridge dials target on the station in the path and passes every message between it and the browser.
func (r *Relay) relayBridge(w http.ResponseWriter, req *http.Request, target string) {
	station, ok := r.station(w, req.PathValue("id"))
	if !ok {
		return
	}
	// Before the dial, so a plain GET or a cross-site image costs the station nothing.
	if !hasToken(req.Header, "Connection", "upgrade") || !hasToken(req.Header, "Upgrade", "websocket") {
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Upgrade", "websocket")
		writeError(w, http.StatusUpgradeRequired, "the bridge socket is a WebSocket")
		return
	}
	upstream, ok := r.dialBridge(w, req.Context(), station, target)
	if !ok {
		return
	}
	defer upstream.CloseNow()
	// The station is dialled first, so a browser is only upgraded onto a bridge that is there.
	browser, err := websocket.Accept(w, req, nil)
	if err != nil {
		return
	}
	defer browser.CloseNow()
	browser.SetReadLimit(maxFromBrowser)
	upstream.SetReadLimit(maxFromStation)

	b := &relayedBridge{station: station, browser: browser, upstream: upstream}
	r.holdBridge(b)
	defer r.releaseBridge(b)
	var pumps sync.WaitGroup
	pumps.Go(func() { b.pump(req.Context(), upstream, browser) })
	b.pump(req.Context(), browser, upstream)
	pumps.Wait()
}

func (r *Relay) dialBridge(w http.ResponseWriter, ctx context.Context, station auth.PairedStation, target string) (*websocket.Conn, bool) {
	conn, resp, err := r.dialStation(ctx, station, target)
	switch {
	case err == nil:
		return conn, true
	case resp == nil:
		unreached(w, station, err)
	case refusedToken(resp.StatusCode):
		writeError(w, http.StatusBadGateway, station.Name+" refused this Admiral's token")
	case resp.StatusCode >= http.StatusBadRequest:
		// The status alone: the station's body would be served from this Admiral's origin.
		writeError(w, resp.StatusCode, station.Name+" refused the bridge socket")
	default:
		writeError(w, http.StatusBadGateway, station.Name+" did not open the bridge socket")
	}
	return nil, false
}

// dialStation opens a socket on the station.
func (r *Relay) dialStation(ctx context.Context, station auth.PairedStation, target string) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := r.deadline(ctx, cmp.Or(r.Timeout, forwardTimeout))
	defer cancel()
	// Only the token: the browser's Origin would be refused there, and its cookies are this Admiral's.
	return websocket.Dial(ctx, strings.TrimSuffix(station.URL, "/")+target, &websocket.DialOptions{
		HTTPClient: stationClient,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + station.Token}},
	})
}

// hasToken reports whether the comma-separated header lists token, in any case.
func hasToken(h http.Header, key, token string) bool {
	for _, v := range h.Values(key) {
		for t := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

// pump copies from one side to the other until either ends, holding one message so a slow side stalls the sender.
func (b *relayedBridge) pump(ctx context.Context, from, to *websocket.Conn) {
	for {
		typ, data, err := from.Read(ctx)
		if err != nil {
			b.end(to, err)
			return
		}
		// A stalled side would otherwise hide that the other has gone.
		writeCtx, cancel := context.WithTimeout(ctx, bridgeWriteTimeout)
		err = to.Write(writeCtx, typ, data)
		cancel()
		// A failed write leaves that side dead; the pump reading it learns how it ended, close code and all.
		if err != nil {
			return
		}
	}
}

// end closes the surviving side the way the other ended, then drops both so neither pump stays blocked.
func (b *relayedBridge) end(survivor *websocket.Conn, err error) {
	b.once.Do(func() {
		code, reason := websocket.StatusGoingAway, ""
		var closed websocket.CloseError
		if errors.As(err, &closed) {
			code, reason = closed.Code, closed.Reason
		}
		// Says the other end gave no status, and can't be sent in a close frame.
		if code == websocket.StatusNoStatusRcvd {
			code = websocket.StatusNormalClosure
		}
		_ = survivor.Close(code, reason)
		b.closeNow()
	})
}

func (r *Relay) holdBridge(b *relayedBridge) {
	r.mu.Lock()
	if r.bridges == nil {
		r.bridges = map[*relayedBridge]struct{}{}
	}
	r.bridges[b] = struct{}{}
	r.mu.Unlock()
	// A pairing that changed since the lookup was reconciled before this bridge was held.
	if s, ok := r.paired(b.station.ID); !ok || repaired(s, b.station) {
		b.drop()
	}
}

func (r *Relay) releaseBridge(b *relayedBridge) {
	r.mu.Lock()
	delete(r.bridges, b)
	r.mu.Unlock()
}

// dropBridges ends every bridge whose station's pairing is gone or changed; mu is held.
func (r *Relay) dropBridges(paired map[string]auth.PairedStation) {
	for b := range r.bridges {
		if s, ok := paired[b.station.ID]; !ok || repaired(s, b.station) {
			delete(r.bridges, b)
			// Closing waits on the other end, so never under the lock.
			go b.drop()
		}
	}
}

func (b *relayedBridge) drop() {
	b.once.Do(func() {
		const reason = "the station's pairing changed"
		_ = b.browser.Close(websocket.StatusGoingAway, reason)
		_ = b.upstream.Close(websocket.StatusGoingAway, reason)
		b.closeNow()
	})
}

func (b *relayedBridge) closeNow() {
	_ = b.browser.CloseNow()
	_ = b.upstream.CloseNow()
}
