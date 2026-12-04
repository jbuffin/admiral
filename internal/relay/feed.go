package relay

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/attention"
	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/server"
)

const (
	defaultMaxMessage = 8 << 20
	defaultMaxShips   = 2000
	defaultPingEvery  = 15 * time.Second
	dialTimeout       = 20 * time.Second
	firstRetry        = time.Second
	maxRetry          = time.Minute
)

// stationFeed is one paired station's subscription; its fields are guarded by Relay.mu.
type stationFeed struct {
	station auth.PairedStation
	cancel  context.CancelFunc
	ships   []json.RawMessage
}

// Ships is every connected station's latest ships, each as its station sent it.
func (r *Relay) Ships() []json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []json.RawMessage
	// In a fixed order, so an unchanged list marshals the same and is not sent again.
	for _, id := range slices.Sorted(maps.Keys(r.feeds)) {
		out = append(out, r.feeds[id].ships...)
	}
	return out
}

// ShipSessions is the session of every ship a connected station lists.
func (r *Relay) ShipSessions() map[string]bool {
	out := map[string]bool{}
	for _, raw := range r.Ships() {
		var ship struct {
			Session string `json:"session"`
		}
		if json.Unmarshal(raw, &ship) == nil {
			out[ship.Session] = true
		}
	}
	return out
}

// Items is every connected station's latest inbox items.
func (r *Relay) Items() []json.RawMessage { return nil }

// Attention is every connected station's latest attention entries.
func (r *Relay) Attention() []attention.Remote { return nil }

func (r *Relay) reconcile(ctx context.Context, running *sync.WaitGroup) {
	paired := map[string]auth.PairedStation{}
	for _, s := range r.Stations.PairedStations() {
		paired[s.ID] = s
	}
	dropped := false
	r.mu.Lock()
	r.dropBridges(paired)
	r.dropConversations(paired)
	if r.feeds == nil {
		r.feeds = map[string]*stationFeed{}
	}
	for id, f := range r.feeds {
		if s, ok := paired[id]; !ok || repaired(s, f.station) {
			f.cancel()
			dropped = dropped || len(f.ships) > 0
			delete(r.feeds, id)
		}
	}
	for id, s := range paired {
		if r.feeds[id] != nil {
			continue
		}
		feedCtx, cancel := context.WithCancel(ctx)
		f := &stationFeed{station: s, cancel: cancel}
		r.feeds[id] = f
		running.Add(1)
		go func() {
			defer running.Done()
			defer cancel()
			r.follow(feedCtx, f)
		}()
	}
	r.mu.Unlock()
	if dropped {
		r.changed()
	}
}

// repaired is whether a connection opened as was must be opened again to reach is.
func repaired(is, was auth.PairedStation) bool {
	return is.Token != was.Token || is.URL != was.URL
}

// follow redials the station until ctx ends, doubling the wait while it gives no list.
func (r *Relay) follow(ctx context.Context, f *stationFeed) {
	wait := firstRetry
	for {
		listed, err := r.subscribe(ctx, f)
		r.hold(f, nil)
		if ctx.Err() != nil {
			return
		}
		if listed {
			wait = firstRetry
		}
		// Once per outage, not once per retry.
		if wait == firstRetry {
			log.Printf("admiral: station %s is offline: %v", f.station.ID, err)
		}
		select {
		case <-r.after(wait):
		case <-ctx.Done():
			return
		}
		wait = min(2*wait, maxRetry)
	}
}

// hold replaces what the feed's station contributes; a feed that was replaced or removed changes nothing.
func (r *Relay) hold(f *stationFeed, ships []json.RawMessage) {
	r.mu.Lock()
	same := r.feeds[f.station.ID] != f || len(f.ships) == 0 && len(ships) == 0
	if !same {
		f.ships = ships
	}
	r.mu.Unlock()
	if !same {
		r.changed()
	}
}

// subscribe reads one connection to its end; listed is whether the station gave a list on it.
func (r *Relay) subscribe(ctx context.Context, f *stationFeed) (listed bool, err error) {
	dialCtx, cancelDial := context.WithTimeout(ctx, dialTimeout)
	defer cancelDial()
	conn, _, err := websocket.Dial(dialCtx, strings.TrimSuffix(f.station.URL, "/")+"/ws/v1", &websocket.DialOptions{
		HTTPClient: stationClient,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + f.station.Token}},
	})
	if err != nil {
		return false, err
	}
	defer conn.CloseNow()
	limit := r.MaxMessage
	if limit == 0 {
		limit = defaultMaxMessage
	}
	conn.SetReadLimit(limit)
	most := r.MaxShips
	if most == 0 {
		most = defaultMaxShips
	}

	pingCtx, stopPing := context.WithCancel(ctx)
	defer stopPing()
	go r.ping(pingCtx, conn)

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return listed, err
		}
		var m struct {
			Type  string          `json:"type"`
			Ships json.RawMessage `json:"ships"`
		}
		if json.Unmarshal(data, &m) != nil || m.Type != "ships" {
			continue
		}
		var all []json.RawMessage
		if err := json.Unmarshal(m.Ships, &all); err != nil {
			return listed, err
		}
		if len(all) > most {
			return listed, errors.New("it lists more ships than one station may")
		}
		listed = true
		r.hold(f, own(all, f.station.ID))
	}
}

// A sleeping Mac closes nothing, so only an unanswered ping says it is gone.
func (r *Relay) ping(ctx context.Context, conn *websocket.Conn) {
	every := r.PingEvery
	if every == 0 {
		every = defaultPingEvery
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
		case <-ctx.Done():
			return
		}
		pingCtx, cancel := context.WithTimeout(ctx, every)
		err := conn.Ping(pingCtx)
		cancel()
		if err != nil {
			_ = conn.CloseNow()
			return
		}
	}
}

// own keeps the ships that name the station that sent them. The key is matched exactly and each ship rewritten, since
// a struct decode would take "Station" for "station" while a browser reads only the latter.
func own(all []json.RawMessage, id string) []json.RawMessage {
	var out []json.RawMessage
	for _, raw := range all {
		var ship map[string]json.RawMessage
		var station string
		if json.Unmarshal(raw, &ship) != nil || json.Unmarshal(ship["station"], &station) != nil || station != id {
			continue
		}
		clean, err := server.Encode(ship)
		if err != nil {
			continue
		}
		out = append(out, json.RawMessage(clean))
	}
	return out
}
