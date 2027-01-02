package relay

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/server"
)

const (
	defaultMaxMessage = 8 << 20
	defaultMaxShips   = 2000
	defaultPingEvery  = 15 * time.Second
	dialTimeout       = 20 * time.Second
	firstRetry        = time.Second
	maxRetry          = time.Minute
	defaultOffline    = 30 * time.Second
	probeTimeout      = 5 * time.Second
)

// stationFeed is one paired station's subscription; its fields are guarded by Relay.mu.
type stationFeed struct {
	station auth.PairedStation
	cancel  context.CancelFunc
	ships   []json.RawMessage
	// listed is whether the current connection has sent a list.
	listed bool
	// unlistedSince is when the station last stopped having a list: its pairing, or the disconnect that ended its last one; zero while listed.
	unlistedSince time.Time
	items         []json.RawMessage
	// shipsWhole and itemsWhole are whether the current connection's last list left nothing out.
	shipsWhole, itemsWhole bool
	// capabilities are what the station's last version answer advertised; a failed probe keeps them.
	capabilities []string
	// attention is nil until the station first sends one; a dropped connection keeps the last.
	attention *inbox.StationAttention
	// watchedUntil is when the station's own windows stop counting as watched, as it last said; a dropped connection clears it.
	watchedUntil time.Time
	// seen is when the last message arrived on a subscription.
	seen    time.Time
	offline bool
	// reason is set while the station is on another API version.
	reason string
	// lookup is why the last probe could not look the station's name up; unlike reason, it stops nothing.
	lookup string
	// lineHeld is set while this outage has no offline line because of lookup.
	lineHeld bool
	// outage is the running wait before the station counts as offline.
	outage *outage
}

// Ships is every paired station's last ships, each as its station sent it.
func (r *Relay) Ships() []json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []json.RawMessage
	// No feed yet: a removal interrupted by a restart still reads what each station carried.
	if r.feeds == nil {
		for _, id := range slices.Sorted(maps.Keys(r.stored)) {
			out = append(out, r.stored[id].Ships...)
		}
		return out
	}
	// In a fixed order, so an unchanged list marshals the same and is not sent again.
	for _, id := range slices.Sorted(maps.Keys(r.feeds)) {
		out = append(out, r.feeds[id].ships...)
	}
	return out
}

// Listing is one station's latest ships, and whether it has listed them on its current connection.
func (r *Relay) Listing(station string) ([]json.RawMessage, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := r.feeds[station]
	if f == nil {
		return nil, false
	}
	return slices.Clone(f.ships), f.listed
}

// Held is one station's last ships, and whether they are whole now: a ship not among whole ones is gone.
func (r *Relay) Held(station string) (ships []json.RawMessage, whole bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := r.feeds[station]
	if f == nil {
		return nil, false
	}
	return slices.Clone(f.ships), f.shipsWhole && !f.offline
}

// ListedItems is one station's last items, and whether they are whole now: an item not among whole ones is gone.
func (r *Relay) ListedItems(station string) (items []json.RawMessage, whole bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := r.feeds[station]
	if f == nil {
		return nil, false
	}
	return slices.Clone(f.items), f.itemsWhole && !f.offline
}

// HasCapability is whether the paired station last advertised the capability.
func (r *Relay) HasCapability(station, name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := r.feeds[station]
	return f != nil && slices.Contains(f.capabilities, name)
}

// Unlisted is when the station last had no list, from its pairing or its last disconnect on; ok is false while it is
// listed or unknown. A retry that fails to list does not move it.
func (r *Relay) Unlisted(station string) (since time.Time, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := r.feeds[station]
	if f == nil || f.listed {
		return time.Time{}, false
	}
	return f.unlistedSince, true
}

// OfflineWindow is how long a station may go unheard before it counts as offline.
func (r *Relay) OfflineWindow() time.Duration {
	if r.OfflineAfter == 0 {
		return defaultOffline
	}
	return r.OfflineAfter
}

func (r *Relay) clock() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// ShipSessions is the session of every ship in Ships.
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

// Items is every paired station's latest inbox items, each naming the station it came from; an offline station's stay.
func (r *Relay) Items() []json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []json.RawMessage
	for _, id := range slices.Sorted(maps.Keys(r.feeds)) {
		out = append(out, r.feeds[id].items...)
	}
	return out
}

// ShipsComplete is the stations whose ships are held whole, so a ship not among them is gone.
func (r *Relay) ShipsComplete() []string {
	return r.whole(func(f *stationFeed) bool { return f.shipsWhole })
}

// ItemsComplete is ShipsComplete for inbox items.
func (r *Relay) ItemsComplete() []string {
	return r.whole(func(f *stationFeed) bool { return f.itemsWhole })
}

func (r *Relay) whole(is func(*stationFeed) bool) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, id := range slices.Sorted(maps.Keys(r.feeds)) {
		if is(r.feeds[id]) {
			out = append(out, id)
		}
	}
	return out
}

// Attention is the latest entries of every station that has sent them and is not offline, so an offline station is out of the count.
func (r *Relay) Attention() []inbox.StationAttention {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []inbox.StationAttention
	for _, id := range slices.Sorted(maps.Keys(r.feeds)) {
		if f := r.feeds[id]; f.attention != nil && !f.offline {
			out = append(out, *f.attention)
		}
	}
	return out
}

func (r *Relay) reconcile(ctx context.Context, running *sync.WaitGroup) {
	paired := map[string]auth.PairedStation{}
	for _, s := range r.Stations.PairedStations() {
		paired[s.ID] = s
	}
	removed, droppedShips, droppedItems, seeded := false, false, false, false
	r.mu.Lock()
	r.dropBridges(paired)
	r.dropConversations(paired)
	if r.feeds == nil {
		r.feeds = map[string]*stationFeed{}
	}
	repairedIDs := map[string]bool{}
	for id, f := range r.feeds {
		if s, ok := paired[id]; !ok || repaired(s, f.station) {
			f.cancel()
			removed = true
			droppedShips = droppedShips || len(f.ships) > 0 || f.offline || f.shipsWhole
			f.stopOutage()
			if ok {
				repairedIDs[id] = true
				r.keep(f, true)
			}
			droppedItems = droppedItems || len(f.items) > 0 || f.itemsWhole
			delete(r.feeds, id)
		} else {
			// A rename keeps the connection.
			f.station.Name = s.Name
		}
	}
	for id, st := range r.stored {
		if _, ok := paired[id]; !ok {
			// Ships lists it until now, so whoever was told of those ships hears they are gone.
			droppedShips = droppedShips || len(st.Ships) > 0
			delete(r.stored, id)
			r.storeChanged()
		}
	}
	for id, s := range paired {
		if r.feeds[id] != nil {
			continue
		}
		feedCtx, cancel := context.WithCancel(ctx)
		st, stored := r.stored[id]
		// A re-paired station is answering now; any other stored one has not been heard from since this Admiral started.
		f := &stationFeed{station: s, cancel: cancel, ships: st.Ships, seen: st.Seen, offline: stored && !repairedIDs[id], unlistedSince: r.clock()}
		seeded = seeded || len(f.ships) > 0 || f.offline
		r.feeds[id] = f
		running.Add(1)
		go func() {
			defer running.Done()
			defer cancel()
			r.follow(feedCtx, f)
		}()
	}
	r.mu.Unlock()
	if droppedShips || seeded {
		r.changed()
	}
	if droppedItems {
		call(r.ItemsChanged)
	}
	// On any removal: what was viewed of an unpaired station is forgotten then.
	if removed {
		call(r.AttentionChanged)
	}
}

// repaired is whether a connection opened as was must be opened again to reach is.
func repaired(is, was auth.PairedStation) bool {
	return is.Token != was.Token || is.URL != was.URL
}

// follow redials the station until ctx ends, doubling the wait while it gives no list. Its ships, items and attention are kept meanwhile.
func (r *Relay) follow(ctx context.Context, f *stationFeed) {
	wait := firstRetry
	for {
		r.startOutage(ctx, f)
		var listed bool
		reason, err := r.probe(ctx, f)
		r.noteProbe(ctx, f, err)
		if err != nil {
			// A failed probe says nothing of the version, so a known mismatch stands.
			reason = r.reasonOf(f)
		}
		if reason != "" {
			r.refuseVersion(f, reason)
			err = errors.New(reason)
		} else {
			if err == nil {
				r.sameVersion(f)
			}
			// With no mismatch known, a station that answers no version may still serve the subscription.
			listed, err = r.subscribe(ctx, f)
		}
		ships, items := r.unlist(f)
		if ctx.Err() != nil {
			return
		}
		if ships {
			r.changed()
		}
		if items {
			call(r.ItemsChanged)
		}
		r.startOutage(ctx, f)
		if listed {
			wait = firstRetry
		}
		// Once per outage, not once per retry.
		if wait == firstRetry {
			log.Printf("admiral: station %s is disconnected: %v", f.station.ID, err)
		}
		select {
		case <-r.after(wait):
		case <-ctx.Done():
			return
		}
		wait = min(2*wait, maxRetry)
	}
}

// hold replaces the ships of the feed's station, which has thereby returned; a feed that was replaced or removed
// changes nothing.
func (r *Relay) hold(f *stationFeed, ships []json.RawMessage, whole bool) {
	r.mu.Lock()
	changed, returned, first := false, false, false
	at := r.clock()
	if r.feeds[f.station.ID] == f {
		first = !f.listed
		f.stopOutage()
		returned = f.offline
		// A first list, even an empty one, is a change: it is what frees an order sent to the station.
		changed = f.offline || !f.listed || f.shipsWhole != whole || len(f.ships) > 0 || len(ships) > 0
		f.shipsWhole = whole
		f.ships, f.listed, f.offline, f.reason, f.unlistedSince = ships, true, false, "", time.Time{}
		f.lookup, f.lineHeld = "", false
		r.keep(f, false)
	}
	r.mu.Unlock()
	if first {
		call(r.Listed)
	}
	if returned {
		if r.CameBack != nil {
			r.CameBack(f.station.ID, at)
		}
		call(r.AttentionChanged)
	}
	if changed {
		r.changed()
	}
}

// unlist keeps the station's ships and says they are no longer a current list. It reports which lists stopped being
// whole, unless the feed was replaced or removed.
func (r *Relay) unlist(f *stationFeed) (ships, items bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current := r.feeds[f.station.ID] == f
	ships, items = current && f.shipsWhole, current && f.itemsWhole
	f.shipsWhole, f.itemsWhole = false, false
	if f.listed {
		f.unlistedSince = r.clock()
	}
	f.listed = false
	f.watchedUntil = time.Time{}
	return ships, items
}

// holdWatching takes how much longer the station says its windows count, never longer than one window of ours.
func (r *Relay) holdWatching(f *stationFeed, data []byte) {
	var m struct {
		ForMS int64 `json:"for_ms"`
	}
	if json.Unmarshal(data, &m) != nil || m.ForMS < 0 {
		return
	}
	// Clamped before it is a Duration, which a huge number would overflow.
	left := time.Duration(min(m.ForMS, server.WatchWindow.Milliseconds())) * time.Millisecond
	r.mu.Lock()
	defer r.mu.Unlock()
	f.watchedUntil = r.clock().Add(left)
}

// WatchedElsewhere is whether a window is watched on a station in connected, the ones that have a socket open here.
func (r *Relay) WatchedElsewhere(connected []string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock()
	for _, id := range connected {
		if f := r.feeds[id]; f != nil && now.Before(f.watchedUntil) {
			return true
		}
	}
	return false
}

// pushed hands on an event of the feed's station, unless that feed was replaced or removed.
func (r *Relay) pushed(f *stationFeed, data []byte) {
	r.mu.Lock()
	current := r.feeds[f.station.ID] == f
	r.mu.Unlock()
	if current && r.Pushed != nil {
		r.Pushed(f.station.ID, data)
	}
}

func (r *Relay) holdItems(f *stationFeed, items []json.RawMessage, whole bool) {
	r.mu.Lock()
	same := r.feeds[f.station.ID] != f || f.itemsWhole == whole && sameMessages(f.items, items)
	if !same {
		f.items, f.itemsWhole = items, whole
	}
	r.mu.Unlock()
	if !same {
		call(r.ItemsChanged)
	}
}

func (r *Relay) holdAttention(f *stationFeed, a *inbox.StationAttention) {
	r.mu.Lock()
	same := r.feeds[f.station.ID] != f || reflect.DeepEqual(f.attention, a)
	if !same {
		f.attention = a
	}
	r.mu.Unlock()
	if !same {
		call(r.AttentionChanged)
	}
}

// stationItems is an inbox message's items, each rewritten to name the station that sent it.
func (r *Relay) stationItems(data []byte, id string) ([]json.RawMessage, error) {
	var m struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if len(data) > inbox.MaxStationBytes {
		return nil, errors.New("it is too large")
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	most := r.MaxItems
	if most == 0 {
		most = inbox.MaxStationItems
	}
	if m.Items == nil || len(m.Items) > most {
		return nil, errors.New("it has no list of items, or more than one station may have")
	}
	station, err := json.Marshal(id)
	if err != nil {
		return nil, err
	}
	out := []json.RawMessage{}
	for _, item := range m.Items {
		if item == nil {
			return nil, errors.New("an item is not an object")
		}
		dropFoldedStation(item)
		item["station"] = station
		clean, err := server.Encode(item)
		if err != nil {
			return nil, err
		}
		out = append(out, json.RawMessage(clean))
	}
	return out, nil
}

// stationAttention is an attention message's entries, under the paired ID whatever the message says.
func (r *Relay) stationAttention(data []byte, id string) (*inbox.StationAttention, error) {
	var m struct {
		Count   int        `json:"count"`
		Entries [][]string `json:"entries"`
		Unread  []string   `json:"unread"`
	}
	if len(data) > inbox.MaxStationBytes {
		return nil, errors.New("it is too large")
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	// The count adds to the group's, so it may not claim what its entries do not show.
	if m.Count != len(m.Entries) {
		return nil, errors.New("its count is not its number of entries")
	}
	// A viewed mark is kept per key, so what one station can list is capped: an entry per item or ship, and about two
	// unread prefixes per ship.
	items, ships := r.MaxItems, r.maxShips()
	if items == 0 {
		items = inbox.MaxStationItems
	}
	if len(m.Entries) > items+ships || len(m.Unread) > 2*ships {
		return nil, errors.New("it lists more than one station may have")
	}
	return &inbox.StationAttention{Station: id, Count: len(m.Entries), Entries: m.Entries, Unread: m.Unread}, nil
}

func (r *Relay) maxMessage() int64 { return cmp.Or(r.MaxMessage, defaultMaxMessage) }

func (r *Relay) maxShips() int { return cmp.Or(r.MaxShips, defaultMaxShips) }

// subscribe reads one connection to its end; listed is whether the station gave a list on it.
func (r *Relay) subscribe(ctx context.Context, f *stationFeed) (listed bool, err error) {
	dialCtx, cancelDial := context.WithTimeout(ctx, dialTimeout)
	defer cancelDial()
	conn, _, err := websocket.Dial(dialCtx, strings.TrimSuffix(f.station.URL, "/")+"/ws/v1", &websocket.DialOptions{
		HTTPClient: r.client(),
		HTTPHeader: http.Header{"Authorization": {"Bearer " + f.station.Token}},
	})
	if err != nil {
		return false, err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(r.maxMessage())
	most := r.maxShips()

	pingCtx, stopPing := context.WithCancel(ctx)
	defer stopPing()
	go r.ping(pingCtx, conn)

	skipped := map[string]bool{}
	// A message that cannot be held keeps the last one, and says so once per connection.
	skip := func(kind string, err error) {
		if !skipped[kind] {
			skipped[kind] = true
			log.Printf("admiral: station %s: skipped its %s message: %v", f.station.ID, kind, err)
		}
	}
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return listed, err
		}
		r.saw(f)
		var m struct {
			Type     string          `json:"type"`
			Ships    json.RawMessage `json:"ships"`
			Complete bool            `json:"complete"`
		}
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		switch m.Type {
		case "ships":
			var all []json.RawMessage
			if err := json.Unmarshal(m.Ships, &all); err != nil {
				return listed, err
			}
			if len(all) > most {
				return listed, errors.New("it lists more ships than one station may")
			}
			listed = true
			kept := own(all, f.station.ID)
			r.hold(f, kept, m.Complete && len(kept) == len(all))
		case "inbox":
			if items, err := r.stationItems(data, f.station.ID); err != nil {
				skip(m.Type, err)
			} else {
				r.holdItems(f, items, m.Complete)
			}
		case "attention":
			if a, err := r.stationAttention(data, f.station.ID); err != nil {
				skip(m.Type, err)
			} else {
				r.holdAttention(f, a)
			}
		case "watching":
			r.holdWatching(f, data)
		case "push", "push_clear", "alert":
			r.pushed(f, data)
		}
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
		dropFoldedStation(ship)
		clean, err := server.Encode(ship)
		if err != nil {
			continue
		}
		out = append(out, json.RawMessage(clean))
	}
	return out
}

// A struct decode takes any case folding of "station" ("ſtation" too) for it, and the last one wins; the launching keys too.
func dropFoldedStation(m map[string]json.RawMessage) {
	maps.DeleteFunc(m, func(k string, _ json.RawMessage) bool {
		for _, exact := range []string{"station", "launching_station", "launching_fleet"} {
			if k != exact && strings.EqualFold(k, exact) {
				return true
			}
		}
		return false
	})
}
