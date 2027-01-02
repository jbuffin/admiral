package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/savefile"
	"github.com/jbuffin/admiral/internal/station"
)

const (
	// Sent by the station a removal was made on, to every member that stays.
	kindRemove = "station-remove"

	codeRemoved = "station_removed"
	codeLeft    = "station_left"

	leavePath = "/stations/leave"

	removedFile = "station-removed.json"

	// Well past a full group, so one that leaves and pairs again keeps the answers for its old tokens.
	maxTombstones = 4 * maxGroup
)

// tombstone outlasts a removed record, to tell its old token that the pairing ended and to keep a late join out.
type tombstone struct {
	Station string `json:"station"`
	// Joined is the ended pairing's id: the removed station's, or with codeLeft this one's.
	Joined int64 `json:"joined,omitempty"`
	// TokenHash is empty for a removal heard of before any join.
	TokenHash string    `json:"tokenHash,omitempty"`
	Login     string    `json:"login,omitempty"`
	NodeID    string    `json:"nodeId,omitempty"`
	Code      string    `json:"code"`
	By        string    `json:"by"`
	At        time.Time `json:"at"`
	// Pending is a drop whose follow-up work is not all done; the fields below redo it.
	Pending bool   `json:"pending,omitempty"`
	ByID    string `json:"byId,omitempty"`
	Left    bool   `json:"left,omitempty"`
	From    string `json:"from,omitempty"`
	Send    int64  `json:"send,omitempty"`
	// Told keeps a redo from queueing the news again, which would wake the pass without end.
	Told bool `json:"told,omitempty"`
}

// removalMark is on disk from before this station starts clearing its group, so a restart finishes it.
type removalMark struct {
	By   string    `json:"by"`
	At   time.Time `json:"at"`
	Left bool      `json:"left,omitempty"`
}

type removalLine struct {
	By string    `json:"by"`
	At time.Time `json:"at"`
}

// goneBody is what a 410 says.
type goneBody struct {
	Code   string `json:"code"`
	By     string `json:"by"`
	At     string `json:"at"`
	Joined int64  `json:"joined"`
}

type removeChange struct {
	Station string           `json:"station"`
	Joined  int64            `json:"joined"`
	By      station.Identity `json:"by"`
	At      string           `json:"at"`
	Left    bool             `json:"left"`
}

// removal is one station being dropped from this one's group.
type removal struct {
	by     station.Identity
	at     time.Time
	joined int64 // the pairing the remover named, 0 for the one held
	left   bool
	from   string // the station that told this one, which needs no telling back
}

// WithDefaultName gives the name this station goes back to when it is removed, leaves or pairs again.
func WithDefaultName(name func() string) Option { return func(a *Auth) { a.defaultName = name } }

// WithRemovalCleanup sets what runs just before a station is dropped and just after; neither can keep it.
func WithRemovalCleanup(before, after func(stationID string) error) Option {
	return func(a *Auth) { a.before, a.after = before, after }
}

// effective orders an unknown id by when it ended: ids are clock milliseconds or later.
func (a *Auth) effective(joined int64, at time.Time) int64 {
	if joined != 0 {
		return joined
	}
	return min(at.UnixMilli(), a.now().UnixMilli())
}

// newPairing is later than every pairing id this station knows. Callers hold mu.
func (a *Auth) newPairing() int64 {
	latest := a.joined
	for _, s := range a.stations {
		latest = max(latest, s.Joined)
	}
	for _, t := range a.gone {
		latest = max(latest, t.Joined)
	}
	return max(a.now().UnixMilli(), latest+1)
}

// removedSince reports whether the join is of a pairing already ended. Callers hold mu.
func (a *Auth) removedSince(id string, joined int64) bool {
	return joined != 0 && slices.ContainsFunc(a.gone, func(t tombstone) bool {
		return t.Station == id && t.Code == codeRemoved && t.Joined >= joined
	})
}

func (a *Auth) withTombstones(add ...tombstone) []tombstone {
	all := append(slices.Clone(a.gone), add...)
	over := len(all) - maxTombstones
	return slices.DeleteFunc(all, func(t tombstone) bool {
		if over <= 0 || t.Pending {
			return false
		}
		over--
		return true
	})
}

// refuseGone answers 410 to the token of an ended pairing, sent from where that pairing was.
func (a *Auth) refuseGone(w http.ResponseWriter, r *http.Request, token string, rt route) bool {
	if rt.kind != pathTailnet {
		return false
	}
	sum := hashToken(token)
	var found *tombstone
	a.mu.Lock()
	for _, t := range a.gone {
		if t.TokenHash != "" && subtle.ConstantTimeCompare([]byte(sum), []byte(t.TokenHash)) == 1 && t.Login == rt.login {
			found = &t
		}
	}
	a.mu.Unlock()
	if found == nil {
		return false
	}
	if node, ok := a.tailnetNode(r); !ok || node.StableID != found.NodeID {
		return false
	}
	writeJSON(w, http.StatusGone, goneBody{found.Code, found.By, found.At.UTC().Format(time.RFC3339), found.Joined})
	return true
}

func (a *Auth) loadRemoval() error {
	b, err := savefile.ReadFile(filepath.Join(a.home, removedFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &a.removed)
}

func (a *Auth) markRemoved(m removalMark) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.writeStore(removedFile, m); err != nil {
		return err
	}
	a.removed = &m
	return nil
}

func (a *Auth) unmarkRemoved() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.removed == nil {
		return nil
	}
	if err := os.Remove(filepath.Join(a.home, removedFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	a.removed = nil
	return nil
}

var errLeaving = errors.New("this station is leaving its group")

func (a *Auth) isLeaving() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.leaving
}

// finishClearing runs before this station joins: a removal still marked, or a group the sponsor no longer has it
// in (replaced), is cleared first. A mark with no records left was already cleared. Callers hold removeMu.
func (a *Auth) finishClearing(replaced bool) error {
	a.mu.Lock()
	m, grouped := a.removed, len(a.stations) > 0
	a.mu.Unlock()
	if grouped && (m != nil || replaced) {
		mark := removalMark{By: a.Self().Name, At: a.now(), Left: true}
		if m != nil {
			mark = *m
		}
		if err := a.clearSelf(mark); err != nil {
			return err
		}
	}
	return a.unmarkRemoved()
}

// removalShown is nil after leaving, which needs no notice.
func (a *Auth) removalShown() *removalLine {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.removed == nil || a.removed.Left {
		return nil
	}
	return &removalLine{a.removed.By, a.removed.At}
}

// dropStation removes one station in one write; all that follows is redone until it succeeds.
// Callers hold removeMu.
func (a *Auth) dropStation(id string, r removal) error {
	a.mu.Lock()
	held := a.station(id)
	var rec stationRecord
	if held != nil {
		rec = *held
	}
	a.mu.Unlock()
	if held == nil {
		return nil
	}
	if a.before != nil {
		if err := a.before(id); err != nil {
			logRemoval("keep what the station's ships had", err)
		}
	}
	joined := max(rec.Joined, r.joined)
	t := tombstone{Station: id, Joined: a.effective(joined, r.at), TokenHash: rec.TokenHash, Login: rec.Login, NodeID: rec.NodeID,
		Code: codeRemoved, By: r.by.Name, At: r.at, Pending: true, ByID: r.by.ID, Left: r.left, From: r.from, Send: joined}
	a.mu.Lock()
	err := a.saveStations(a.stationsWithout(id), a.joined, a.withTombstones(t))
	if err == nil {
		// A queue that stays on disk is pruned at the next start.
		if err := a.forgetStation(id); err != nil {
			logRemoval("drop what was queued for the station", err)
		}
		a.closeStationSockets(map[string]bool{id: true})
	}
	a.mu.Unlock()
	if err != nil {
		return err
	}
	a.stationsChanged()
	if !a.finishDrop(t) {
		a.wakeSpreader()
	}
	return nil
}

// finishDrop does what follows a drop and reports whether all of it is done. Callers hold removeMu.
func (a *Auth) finishDrop(t tombstone) bool {
	done := true
	try := func(what string, err error) bool {
		if err != nil {
			logRemoval(what, err)
			done = false
		}
		return err == nil
	}
	if !t.Told && try("tell the group of the removal", a.tellRemoval(t)) {
		// Kept in memory even unsaved, so this run queues it once.
		try("note that the group was told", a.updateTombstone(t, func(t *tombstone) { t.Told = true }))
	}
	a.mu.Lock()
	again := a.station(t.Station) != nil
	a.mu.Unlock()
	// Paired again since, so what is held under its id belongs to the new pairing.
	if !again {
		try("unlink the station's fleets", a.unlinkStation(t.Station))
		try("unset it as the home station", a.clearHomeOf(t.Station))
		try("drop it from the recent stations", a.unrecent(t.Station))
		if a.after != nil {
			try("clean up after the station", a.after(t.Station))
		}
	}
	if done {
		try("note the removal as finished", a.updateTombstone(t, func(t *tombstone) { t.Pending = false }))
	}
	return done
}

func (a *Auth) tellRemoval(t tombstone) error {
	c := removeChange{Station: t.Station, Joined: t.Send, By: station.Identity{ID: t.ByID, Name: t.By},
		At: t.At.UTC().Format(time.RFC3339Nano), Left: t.Left}
	return a.enqueue(kindRemove, c, func() ([]string, error) {
		var ids []string
		for _, s := range a.stations {
			if s.ID != t.Station && s.ID != t.From {
				ids = append(ids, s.ID)
			}
		}
		return ids, nil
	})
}

func (a *Auth) updateTombstone(of tombstone, change func(*tombstone)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	gone := slices.Clone(a.gone)
	i := slices.IndexFunc(gone, func(t tombstone) bool {
		return t.Pending && t.Station == of.Station && t.TokenHash == of.TokenHash
	})
	if i < 0 {
		return nil
	}
	change(&gone[i])
	a.gone = gone
	return a.writeStore(stationsFile, stationsStore{a.stations, a.joined, a.gone})
}

func (a *Auth) unlinkStation(id string) error {
	a.linksMu.Lock()
	defer a.linksMu.Unlock()
	set := a.currentLinks()
	held := false
	var links []fleetLink
	for _, l := range set.Links {
		fleets := slices.DeleteFunc(slices.Clone(l.Fleets), func(f fleetRef) bool { return f.Station == id })
		held = held || len(fleets) < len(l.Fleets)
		if len(fleets) >= 2 {
			links = append(links, fleetLink{l.ID, fleets})
		}
	}
	if !held {
		return nil
	}
	if _, why := a.saveLinks(set, links); why != "" {
		return errors.New(why)
	}
	return nil
}

func (a *Auth) unrecent(id string) error {
	a.recentsMu.Lock()
	defer a.recentsMu.Unlock()
	set := a.currentRecents()
	if !slices.Contains(set.Stations, id) {
		return nil
	}
	next := recentSet{Version: set.Version + 1, Station: a.Self().ID,
		Stations: slices.DeleteFunc(slices.Clone(set.Stations), func(s string) bool { return s == id })}
	if err := a.setRecents(next); err != nil {
		return err
	}
	return a.Spread(kindRecents, next)
}

// clearSelf takes this station out of its group, keeping answers for the tokens it minted. Callers hold removeMu.
func (a *Auth) clearSelf(m removalMark) error {
	if err := a.markRemoved(m); err != nil {
		return err
	}
	name := a.Self().Name // the one the group knows, before the reset
	a.mu.Lock()
	records := slices.Clone(a.stations)
	a.mu.Unlock()
	for _, s := range records {
		for _, clean := range []func(string) error{a.before, a.after} {
			if clean == nil {
				continue
			}
			if err := clean(s.ID); err != nil {
				logRemoval("clean up after "+s.Name, err)
			}
		}
	}
	for _, forget := range []func() error{a.forgetLinks, a.forgetRecents, a.forgetHome, a.forgetQueues, a.resetName} {
		if err := forget(); err != nil {
			return err
		}
	}
	a.mu.Lock()
	ids := map[string]bool{}
	var left []tombstone
	ended := a.effective(a.joined, m.At)
	for _, s := range a.stations {
		ids[s.ID] = true
		left = append(left, tombstone{Station: s.ID, Joined: ended, TokenHash: s.TokenHash, Login: s.Login, NodeID: s.NodeID,
			Code: codeLeft, By: name, At: m.At})
	}
	err := a.saveStations(nil, a.joined, a.withTombstones(left...))
	if err == nil {
		a.closeStationSockets(ids)
	}
	a.mu.Unlock()
	if err != nil {
		return err
	}
	if m.Left {
		err = a.unmarkRemoved()
	}
	a.stationsChanged()
	return err
}

func (a *Auth) forgetQueues() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	out, applied := a.spread.out, a.spread.applied
	a.spread.out, a.spread.applied = map[string]*outbox{}, map[string]lastApplied{}
	if err := a.saveChanges(); err != nil {
		a.spread.out, a.spread.applied = out, applied
		return err
	}
	for id, q := range out {
		for _, c := range q.Changes {
			name := id
			if s := a.station(id); s != nil {
				name = s.Name
			}
			logRemoval("send a "+c.Kind+" change to "+name, errors.New("dropped on leaving the group"))
		}
	}
	return nil
}

func (a *Auth) resetName() error {
	if a.defaultName == nil {
		return nil
	}
	name := cleanName(a.defaultName())
	if name == "" {
		return nil
	}
	a.nameMu.Lock()
	defer a.nameMu.Unlock()
	_, err := a.saveName(a.Self().ID, name)
	// With no station.json yet, the next start names the station from the computer anyway.
	if errors.Is(err, os.ErrNotExist) {
		a.selfMu.Lock()
		defer a.selfMu.Unlock()
		a.self.Name = name
		return nil
	}
	return err
}

// finishRemoval completes what a removal could not write.
func (a *Auth) finishRemoval() {
	a.removeMu.Lock()
	defer a.removeMu.Unlock()
	a.mu.Lock()
	gone := slices.Clone(a.gone)
	a.mu.Unlock()
	for _, t := range gone {
		if t.Pending {
			a.finishDrop(t)
		}
	}
	a.clearRemovedHome()
	a.mu.Lock()
	m, grouped, leaving := a.removed, len(a.stations) > 0, a.leaving
	a.mu.Unlock()
	// Leaving has a member to ask before it clears.
	if m == nil || !grouped || leaving {
		return
	}
	if err := a.clearSelf(*m); err != nil {
		logRemoval("finish clearing the group", err)
	}
}

// clearRemovedHome retries unsetting a home station that was removed while its store refused writes.
func (a *Auth) clearRemovedHome() {
	a.homeMu.Lock()
	home := a.currentHome().Home
	a.homeMu.Unlock()
	a.mu.Lock()
	gone := a.station(home) == nil && slices.ContainsFunc(a.gone, func(t tombstone) bool {
		return t.Station == home && t.Code == codeRemoved
	})
	a.mu.Unlock()
	if gone {
		if err := a.clearHomeOf(home); err != nil {
			logRemoval("unset a removed home station", err)
		}
	}
}

func logRemoval(what string, err error) {
	fmt.Fprintf(os.Stderr, "admiral: stations: could not %s: %v\n", what, err)
}

// PeerRefused acts on a 410 from a paired station, when it is about the pairing and token held now.
func (a *Auth) PeerRefused(stationID, token string, body []byte) {
	var g goneBody
	if json.Unmarshal(body, &g) != nil || g.Code != codeRemoved && g.Code != codeLeft {
		return
	}
	by := cleanName(g.By)
	if g.Code == codeRemoved && !a.drainBeforeClearing(stationID, token, g.Joined) {
		return
	}
	a.removeMu.Lock()
	defer a.removeMu.Unlock()
	at, err := time.Parse(time.RFC3339, g.At)
	if err != nil {
		at = a.now()
	}
	a.mu.Lock()
	rec := a.station(stationID)
	current := rec != nil && rec.PeerToken == token
	var theirs int64
	if current {
		theirs = rec.Joined
	}
	ours, leaving := a.joined, a.removed != nil && a.removed.Left
	a.mu.Unlock()
	switch {
	case !current:
		return
	case g.Code == codeLeft && theirs <= g.Joined:
		err = a.dropStation(stationID, removal{by: station.Identity{ID: stationID, Name: by}, at: at, left: true})
	// While leaving, the member that was asked refuses the token before this station has cleared.
	case g.Code == codeRemoved && !leaving && ours <= g.Joined:
		err = a.clearSelf(removalMark{By: by, At: at})
	default:
		return
	}
	if err != nil {
		logRemoval("act on a removal", err)
	}
}

// drainBeforeClearing sends the other members what is queued for them before a removal clears it. It is false
// while another refusal is doing so, which then clears.
func (a *Auth) drainBeforeClearing(remover, token string, ended int64) bool {
	a.mu.Lock()
	rec := a.station(remover)
	if rec == nil || rec.PeerToken != token || a.joined > ended || a.removed != nil && a.removed.Left {
		a.mu.Unlock()
		return true // nothing to send first; the caller decides
	}
	if a.lastDrain {
		a.mu.Unlock()
		return false
	}
	a.lastDrain = true
	var ids []string
	for id := range a.spread.out {
		if id != remover {
			ids = append(ids, id)
		}
	}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.lastDrain = false
	}()
	ctx, cancel := context.WithTimeout(context.Background(), deliverBudget)
	defer cancel()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.drainQueued(ctx, id, false)
		}()
	}
	wg.Wait()
	return true
}

// An unusable payload is dropped, since an error would hold up every later change from the sender.
func (a *Auth) applyRemove(_ context.Context, from string, payload json.RawMessage) error {
	var c removeChange
	if json.Unmarshal(payload, &c) != nil || !station.ValidID(c.Station) || c.Station == a.Self().ID {
		return nil
	}
	// By is what a member reports, since members pass a removal on.
	if !station.ValidID(c.By.ID) || c.Left && c.By.ID != c.Station {
		return nil
	}
	by := station.Identity{ID: c.By.ID, Name: cleanName(c.By.Name)}
	a.removeMu.Lock()
	defer a.removeMu.Unlock()
	at, err := time.Parse(time.RFC3339, c.At)
	if err != nil {
		at = a.now()
	}
	ended := a.effective(c.Joined, at)
	a.mu.Lock()
	rec := a.station(c.Station)
	if rec == nil {
		defer a.mu.Unlock()
		if a.removedSince(c.Station, ended) {
			return nil
		}
		return a.saveStations(a.stations, a.joined, a.withTombstones(tombstone{Station: c.Station, Joined: ended, Code: codeRemoved, By: by.Name, At: at}))
	}
	// A pairing later than the one removed stays.
	stale := rec.Joined > ended
	a.mu.Unlock()
	if stale {
		return nil
	}
	return a.dropStation(c.Station, removal{by: by, at: at, joined: c.Joined, left: c.Left, from: from})
}

func (a *Auth) serveRemoveStation(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	// A station leaves through its own route and removes others as a change, or it could dissolve the group unseen.
	if _, ok := StationID(r); ok {
		fail(http.StatusForbidden, "a station can't remove stations here")
		return
	}
	id := r.PathValue("id")
	if id == a.Self().ID {
		if err := a.leave(r.Context()); err != nil {
			logRemoval("leave the group", err)
			fail(http.StatusInternalServerError, "could not leave the group; try again")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	a.removeMu.Lock()
	defer a.removeMu.Unlock()
	a.mu.Lock()
	found := a.station(id) != nil
	a.mu.Unlock()
	if !found {
		fail(http.StatusNotFound, "no such station")
		return
	}
	if err := a.dropStation(id, removal{by: a.Self(), at: a.now()}); err != nil {
		logRemoval("remove a station", err)
		fail(http.StatusInternalServerError, "could not remove the station; try again")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// leave sends each member what is queued for it and asks it to drop this station, since clearing drops the queues.
func (a *Auth) leave(ctx context.Context) error {
	mark := removalMark{By: a.Self().Name, At: a.now(), Left: true}
	a.removeMu.Lock()
	a.mu.Lock()
	records := make([]stationRecord, len(a.stations))
	for i, s := range a.stations {
		records[i] = *s
	}
	a.mu.Unlock()
	var err error
	if len(records) > 0 {
		if err = a.markRemoved(mark); err == nil {
			a.setLeaving(true)
			defer a.setLeaving(false)
		}
	}
	a.removeMu.Unlock()
	if err != nil || len(records) == 0 {
		return err
	}
	// Not under removeMu: two stations leaving through each other would wait on one another.
	// All at once, so members that are down cost one budget together; the first to drop this station ends it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deliverBudget)
	defer cancel()
	var wg sync.WaitGroup
	for _, s := range records {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.drainQueued(ctx, s.ID, true)
			if s.PeerToken != "" && a.askToLeave(ctx, s) {
				cancel()
			}
		}()
	}
	wg.Wait()
	a.removeMu.Lock()
	defer a.removeMu.Unlock()
	return a.clearSelf(mark)
}

func (a *Auth) setLeaving(leaving bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.leaving = leaving
}

// askToLeave reports whether the member has this station out of the group.
func (a *Auth) askToLeave(ctx context.Context, s stationRecord) bool {
	ctx, cancel := context.WithTimeout(ctx, deliverBudget)
	defer cancel()
	status, raw, err := a.callStation(ctx, http.MethodPost, s.NodeName, s.PeerToken, "/api/v1"+leavePath, struct{}{})
	if err != nil {
		return false
	}
	var g goneBody
	// An earlier answer that never arrived leaves the member refusing the token.
	return status == http.StatusNoContent || status == http.StatusGone && json.Unmarshal(raw, &g) == nil && g.Code == codeRemoved
}

// serveLeave removes the station that calls, at its own request.
func (a *Auth) serveLeave(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	id, ok := StationID(r)
	if !ok {
		fail(http.StatusForbidden, "only a paired station leaves here")
		return
	}
	a.removeMu.Lock()
	defer a.removeMu.Unlock()
	a.mu.Lock()
	var name string
	if rec := a.station(id); rec != nil {
		name = rec.Name
	}
	a.mu.Unlock()
	if err := a.dropStation(id, removal{by: station.Identity{ID: id, Name: name}, at: a.now(), left: true, from: id}); err != nil {
		logRemoval("remove a station that is leaving", err)
		fail(http.StatusInternalServerError, "could not remove the station; try again")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
