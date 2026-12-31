package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/savefile"
)

// Holds payloads that may carry secrets, so it is never served or logged.
const changesFile = "station-changes.json"

const (
	changesPath    = "/stations/changes"
	maxChangeBytes = 1 << 20
	// deliverBudget bounds one call, so a station that hangs is given up on.
	deliverBudget = 10 * time.Second

	defaultFirstWait   = 5 * time.Second
	defaultLongestWait = 5 * time.Minute
)

// sendable reports whether a shared set still fits in a change once encoded again, which can grow it.
func sendable(set any) bool {
	b, err := json.Marshal(set)
	return err == nil && len(b) <= maxChangeBytes-1024 // room for the change around it
}

// ApplyChange applies a change a station sent; an error leaves it to be sent again.
// A restart between applying and recording applies it twice, so it must tolerate that.
type ApplyChange func(ctx context.Context, from string, payload json.RawMessage) error

type change struct {
	// Epoch is the numbering's: a queue made anew starts another, so its numbers are not taken for repeats.
	Epoch   string          `json:"epoch"`
	Seq     uint64          `json:"seq"`
	Kind    string          `json:"kind"`
	Payload json.RawMessage `json:"payload"`
}

// outbox is what is left to send one station. Only Last and Changes outlive a restart.
type outbox struct {
	Epoch string `json:"epoch"`
	// Last is the newest number given out, kept when the queue empties.
	Last    uint64    `json:"last"`
	Changes []*change `json:"changes"`

	busy    bool
	idle    chan struct{} // closed when the drain that is under way ends, if anything waits for it
	held    bool          // the station does not know the head's kind
	refused bool          // the station answered and did not take the head
	wait    time.Duration
	retryAt time.Time
	heard   uint64
}

// lastApplied is the newest change applied from one sender, and the numbering it belongs to.
type lastApplied struct {
	Epoch string `json:"epoch"`
	Seq   uint64 `json:"seq"`
}

type spreader struct {
	out     map[string]*outbox
	applied map[string]lastApplied // by sender
	// receiving makes one sender's changes apply one at a time.
	receiving      map[string]*sync.Mutex
	handlers       map[string]ApplyChange
	first, longest time.Duration
	wake           chan struct{}
}

func newSpreader() spreader {
	return spreader{out: map[string]*outbox{}, applied: map[string]lastApplied{}, receiving: map[string]*sync.Mutex{},
		handlers: map[string]ApplyChange{}, first: defaultFirstWait, longest: defaultLongestWait, wake: make(chan struct{}, 1)}
}

type changesStore struct {
	Out     map[string]*outbox     `json:"out"`
	Applied map[string]lastApplied `json:"applied"`
}

// WithBackoff sets the first wait before an offline station is tried again, and the longest.
func WithBackoff(first, longest time.Duration) Option {
	return func(a *Auth) { a.spread.first, a.spread.longest = first, longest }
}

// HandleChange registers what applies changes of a kind.
func (a *Auth) HandleChange(kind string, apply ApplyChange) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.spread.handlers[kind] = apply
}

func (a *Auth) loadChanges() error {
	b, err := savefile.ReadFile(filepath.Join(a.home, changesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	f := changesStore{Out: a.spread.out, Applied: a.spread.applied}
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	// A record can go without the removal route, and its queue's secrets must not stay.
	gone := false
	for id := range a.spread.out {
		if a.station(id) == nil {
			delete(a.spread.out, id)
			gone = true
		}
	}
	if !gone {
		return nil
	}
	return a.saveChanges()
}

// Callers hold mu.
func (a *Auth) saveChanges() error {
	return a.writeStore(changesFile, changesStore{a.spread.out, a.spread.applied})
}

func (a *Auth) wakeSpreader() {
	select {
	case a.spread.wake <- struct{}{}:
	default:
	}
}

// SendChange queues a change for one station.
func (a *Auth) SendChange(stationID, kind string, payload any) error {
	return a.enqueue(kind, payload, func() ([]string, error) {
		if a.station(stationID) == nil {
			return nil, fmt.Errorf("no station %s", stationID)
		}
		return []string{stationID}, nil
	})
}

// Spread queues a change for every station.
func (a *Auth) Spread(kind string, payload any) error {
	return a.enqueue(kind, payload, func() ([]string, error) {
		ids := make([]string, len(a.stations))
		for i, s := range a.stations {
			ids[i] = s.ID
		}
		return ids, nil
	})
}

// enqueue calls to under mu, and queues for all of them or none.
func (a *Auth) enqueue(kind string, payload any, to func() ([]string, error)) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	ids, err := to()
	if err != nil {
		return err
	}
	next := make([]*change, len(ids))
	for i, id := range ids {
		c := &change{Kind: kind, Payload: raw}
		if q := a.spread.out[id]; q != nil {
			c.Epoch, c.Seq = q.Epoch, q.Last+1
		} else if c.Epoch, err = newToken(); err != nil {
			return err
		} else {
			c.Seq = 1
		}
		// Refused here, or it would stay at the head of the queue for good.
		if b, err := json.Marshal(c); err != nil {
			return err
		} else if len(b) > maxChangeBytes {
			return fmt.Errorf("a %s change is too large to send", kind)
		}
		next[i] = c
	}
	for i, id := range ids {
		q := a.spread.out[id]
		if q == nil {
			q = &outbox{Epoch: next[i].Epoch}
			a.spread.out[id] = q
		}
		q.Last++
		q.Changes = append(q.Changes, next[i])
	}
	if err := a.saveChanges(); err != nil {
		for _, id := range ids {
			q := a.spread.out[id]
			q.Last--
			q.Changes = q.Changes[:len(q.Changes)-1]
		}
		return err
	}
	a.wakeSpreader()
	return nil
}

// forgetStation drops what is queued for a removed station and what was applied from it. Callers hold mu.
func (a *Auth) forgetStation(id string) error {
	q, hadQueue := a.spread.out[id]
	last, hadApplied := a.spread.applied[id]
	if !hadQueue && !hadApplied {
		return nil
	}
	delete(a.spread.out, id)
	delete(a.spread.applied, id)
	err := a.saveChanges()
	if err != nil {
		if hadQueue {
			a.spread.out[id] = q
		}
		if hadApplied {
			a.spread.applied[id] = last
		}
	}
	return err
}

// heardFrom releases a held queue and makes an offline station's due at once.
// A queue the station refused keeps its wait, or two that refuse each other would retry without end.
// Callers hold mu.
func (a *Auth) heardFrom(id string) {
	q := a.spread.out[id]
	if q == nil {
		return
	}
	q.heard++
	q.held = false
	if !q.refused {
		q.wait, q.retryAt = 0, time.Time{}
	}
	a.wakeSpreader()
}

// Callers hold mu.
func (a *Auth) station(id string) *stationRecord {
	for _, s := range a.stations {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// callable is false until the station's token for this one has arrived. Callers hold mu.
func (a *Auth) callable(id string) bool {
	s := a.station(id)
	return s != nil && s.PeerToken != ""
}

// waiting reports whether a queue has something a pass or a timer could send. Callers hold mu.
func (a *Auth) waiting(id string, q *outbox) bool {
	return !q.busy && !q.held && len(q.Changes) > 0 && a.callable(id)
}

// DeliverDue makes one pass over the queues that are due and returns when its attempts have ended.
func (a *Auth) DeliverDue(ctx context.Context) {
	var wg sync.WaitGroup
	a.pass(ctx, &wg)
	wg.Wait()
}

func (a *Auth) pass(ctx context.Context, wg *sync.WaitGroup) {
	a.finishRemoval()
	a.startDue(ctx, wg)
}

// startDue sends each due queue on its own goroutine, so one station never holds up another.
func (a *Auth) startDue(ctx context.Context, wg *sync.WaitGroup) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	for id, q := range a.spread.out {
		if !a.waiting(id, q) || now.Before(q.retryAt) {
			continue
		}
		q.busy = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.drain(ctx, id, q)
		}()
	}
}

// drainQueued sends one station's queue now, whatever its backoff. With wait it first sits out a drain already under way.
func (a *Auth) drainQueued(ctx context.Context, id string, wait bool) {
	for ctx.Err() == nil {
		a.mu.Lock()
		q := a.spread.out[id]
		if q == nil || !q.busy && !a.waiting(id, q) {
			a.mu.Unlock()
			return
		}
		if !q.busy {
			q.busy = true
			a.mu.Unlock()
			a.drain(ctx, id, q)
			return
		}
		if q.idle == nil {
			q.idle = make(chan struct{})
		}
		idle := q.idle
		a.mu.Unlock()
		if !wait {
			return
		}
		select {
		case <-idle:
		case <-ctx.Done():
		}
	}
}

// drain sends a queue oldest first until it is empty or a change does not get through.
func (a *Auth) drain(ctx context.Context, id string, q *outbox) {
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		q.busy = false
		if q.idle != nil {
			close(q.idle)
			q.idle = nil
		}
		// The spreader may have to time a retry, or send what arrived meanwhile.
		a.wakeSpreader()
	}()
	for ctx.Err() == nil {
		a.mu.Lock()
		s := a.station(id)
		if !a.callable(id) || a.spread.out[id] != q || len(q.Changes) == 0 {
			a.mu.Unlock()
			return
		}
		head, dns, token, heard := q.Changes[0], s.NodeName, s.PeerToken, q.heard
		a.mu.Unlock()

		callCtx, cancel := context.WithTimeout(ctx, deliverBudget)
		status, answer, err := a.callStation(callCtx, http.MethodPost, dns, token, "/api/v1"+changesPath, head)
		cancel()
		if ctx.Err() != nil && err != nil {
			return // stopping says nothing about the station
		}
		if err == nil && status == http.StatusGone {
			a.PeerRefused(id, token, answer)
		}

		a.mu.Lock()
		delivered := err == nil && status >= 200 && status < 300
		// Any other failure counts as offline.
		refused := err == nil && (status == http.StatusBadRequest || status == http.StatusUnprocessableEntity || status == http.StatusInternalServerError)
		switch {
		case a.spread.out[id] != q:
		case delivered:
			q.Changes = q.Changes[1:]
			q.refused, q.wait, q.retryAt = false, 0, time.Time{}
			// An unsaved removal only sends it again after a restart, and the station skips a repeat.
			_ = a.saveChanges()
		case !refused && q.heard != heard: // heard from during the call, so still due
		default:
			q.refused, q.held = refused, status == http.StatusUnprocessableEntity
			q.wait = min(max(a.spread.first, 2*q.wait), a.spread.longest)
			q.retryAt = a.now().Add(q.wait)
		}
		a.mu.Unlock()
		if !delivered {
			return
		}
	}
}

// nextRetry is how long until the earliest backed-off queue is due.
func (a *Auth) nextRetry() (time.Duration, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var at time.Time
	for id, q := range a.spread.out {
		if !a.waiting(id, q) || q.retryAt.IsZero() {
			continue
		}
		if at.IsZero() || q.retryAt.Before(at) {
			at = q.retryAt
		}
	}
	return at.Sub(a.now()), !at.IsZero()
}

// RunSpreader delivers queued changes until ctx ends.
func (a *Auth) RunSpreader(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		// No pass runs in New, whose caller has yet to wire what the cleanup reads.
		a.pass(ctx, &wg)
		var retry <-chan time.Time
		var timer *time.Timer
		if d, ok := a.nextRetry(); ok {
			timer = time.NewTimer(d)
			retry = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case <-a.spread.wake:
		case <-retry:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

// serveStationChange applies the next change of the station that sent it, once.
func (a *Auth) serveStationChange(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	from, ok := StationID(r)
	if !ok {
		fail(http.StatusForbidden, "only a paired station sends changes")
		return
	}
	var c change
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxChangeBytes)).Decode(&c); err != nil || c.Epoch == "" || c.Seq == 0 || c.Kind == "" {
		fail(http.StatusBadRequest, `expected {"epoch": "…", "seq": 1, "kind": "…", "payload": …}`)
		return
	}
	a.mu.Lock()
	one := a.spread.receiving[from]
	if one == nil {
		one = &sync.Mutex{}
		a.spread.receiving[from] = one
	}
	a.mu.Unlock()
	one.Lock()
	defer one.Unlock()

	a.mu.Lock()
	s, last, apply := a.station(from), a.spread.applied[from], a.spread.handlers[c.Kind]
	a.mu.Unlock()
	switch {
	case s == nil:
		fail(http.StatusForbidden, "only a paired station sends changes")
		return
	case c.Epoch == last.Epoch && c.Seq <= last.Seq: // a repeat, answered before the kind so it never holds the sender's queue
	case apply == nil:
		fail(http.StatusUnprocessableEntity, "this station does not know that kind of change; update Admiral on it")
		return
	default:
		if err := apply(r.Context(), from, c.Payload); err != nil {
			fail(http.StatusInternalServerError, "could not apply the change")
			return
		}
		if err := a.recordApplied(from, lastApplied{c.Epoch, c.Seq}); err != nil {
			fail(http.StatusInternalServerError, "could not save the change as applied")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Auth) recordApplied(from string, next lastApplied) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.station(from) == nil { // removed while applying
		return nil
	}
	last, had := a.spread.applied[from]
	a.spread.applied[from] = next
	err := a.saveChanges()
	if err != nil {
		delete(a.spread.applied, from)
		if had {
			a.spread.applied[from] = last
		}
	}
	return err
}
