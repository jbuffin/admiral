package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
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

// ApplyChange applies a change a station sent; an error leaves it to be sent again.
// A restart between applying and recording applies it twice, so it must tolerate that.
type ApplyChange func(ctx context.Context, from string, payload json.RawMessage) error

type change struct {
	Seq     uint64          `json:"seq"`
	Kind    string          `json:"kind"`
	Payload json.RawMessage `json:"payload"`
}

// outbox is what is left to send one station. Only Last and Changes outlive a restart.
type outbox struct {
	// Last is the newest number given out, kept when the queue empties.
	Last    uint64    `json:"last"`
	Changes []*change `json:"changes"`

	busy    bool
	held    bool // the station does not know the head's kind
	wait    time.Duration
	retryAt time.Time
	heard   uint64
}

type spreader struct {
	out     map[string]*outbox
	applied map[string]uint64 // by sender
	// receiving makes one sender's changes apply one at a time.
	receiving     map[string]*sync.Mutex
	handlers      map[string]ApplyChange
	first, longer time.Duration
	wake          chan struct{}
}

func newSpreader() spreader {
	return spreader{out: map[string]*outbox{}, applied: map[string]uint64{}, receiving: map[string]*sync.Mutex{},
		handlers: map[string]ApplyChange{}, first: defaultFirstWait, longer: defaultLongestWait, wake: make(chan struct{}, 1)}
}

type changesStore struct {
	Out     map[string]*outbox `json:"out"`
	Applied map[string]uint64  `json:"applied"`
}

// WithBackoff sets the first wait before an offline station is tried again, and the longest.
func WithBackoff(first, longest time.Duration) Option {
	return func(a *Auth) { a.spread.first, a.spread.longer = first, longest }
}

// HandleChange registers what applies changes of a kind.
func (a *Auth) HandleChange(kind string, apply ApplyChange) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.spread.handlers[kind] = apply
}

func (a *Auth) loadChanges() error {
	b, err := os.ReadFile(filepath.Join(a.home, changesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	f := changesStore{Out: a.spread.out, Applied: a.spread.applied}
	return json.Unmarshal(b, &f)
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
		if !slices.ContainsFunc(a.stations, func(s *stationRecord) bool { return s.ID == stationID }) {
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
	for _, id := range ids {
		q := a.spread.out[id]
		if q == nil {
			q = &outbox{}
			a.spread.out[id] = q
		}
		q.Last++
		q.Changes = append(q.Changes, &change{q.Last, kind, raw})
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

// forgetStation drops what is queued for a removed station and both numberings with it. Callers hold mu.
func (a *Auth) forgetStation(id string) error {
	return a.resetStation(id, nil)
}

// renumberStation starts both numberings again for a station paired anew, keeping what is still to be sent. Callers hold mu.
func (a *Auth) renumberStation(id string) error {
	next := &outbox{}
	if q := a.spread.out[id]; q != nil {
		for _, c := range q.Changes {
			next.Last++
			next.Changes = append(next.Changes, &change{next.Last, c.Kind, c.Payload})
		}
	}
	if next.Last == 0 {
		next = nil
	}
	return a.resetStation(id, next)
}

// A new outbox, never an edited one, so a delivery in flight cannot take a change off it. Callers hold mu.
func (a *Auth) resetStation(id string, next *outbox) error {
	q, hadQueue := a.spread.out[id]
	seq, hadApplied := a.spread.applied[id]
	if !hadQueue && !hadApplied {
		return nil
	}
	delete(a.spread.out, id)
	delete(a.spread.applied, id)
	if next != nil {
		a.spread.out[id] = next
	}
	err := a.saveChanges()
	if err != nil {
		delete(a.spread.out, id)
		if hadQueue {
			a.spread.out[id] = q
		}
		if hadApplied {
			a.spread.applied[id] = seq
		}
	}
	return err
}

// heardFrom makes a station's queue due at once. Callers hold mu.
func (a *Auth) heardFrom(id string) {
	q := a.spread.out[id]
	if q == nil {
		return
	}
	q.heard++
	q.held, q.wait, q.retryAt = false, 0, time.Time{}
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

// DeliverDue makes one pass over the queues that are due and returns when its attempts have ended.
func (a *Auth) DeliverDue(ctx context.Context) {
	var wg sync.WaitGroup
	a.startDue(ctx, &wg)
	wg.Wait()
}

// startDue sends each due queue on its own goroutine, so one station never holds up another.
func (a *Auth) startDue(ctx context.Context, wg *sync.WaitGroup) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	for id, q := range a.spread.out {
		if q.busy || q.held || len(q.Changes) == 0 || now.Before(q.retryAt) || a.station(id) == nil {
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

// drain sends a queue oldest first until it is empty or a change does not get through.
func (a *Auth) drain(ctx context.Context, id string, q *outbox) {
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		q.busy = false
		// The spreader may have to time a retry, or send what arrived meanwhile.
		a.wakeSpreader()
	}()
	for ctx.Err() == nil {
		a.mu.Lock()
		s := a.station(id)
		if s == nil || a.spread.out[id] != q || len(q.Changes) == 0 {
			a.mu.Unlock()
			return
		}
		head, dns, token, heard := q.Changes[0], s.NodeName, s.PeerToken, q.heard
		a.mu.Unlock()

		callCtx, cancel := context.WithTimeout(ctx, deliverBudget)
		status, _, err := a.callStation(callCtx, http.MethodPost, dns, token, "/api/v1"+changesPath, head)
		cancel()
		if ctx.Err() != nil && err != nil {
			return // stopping says nothing about the station
		}

		a.mu.Lock()
		delivered := err == nil && status >= 200 && status < 300
		switch {
		case a.spread.out[id] != q:
		case delivered:
			q.Changes = q.Changes[1:]
			q.wait, q.retryAt = 0, time.Time{}
			// An unsaved removal only sends it again after a restart, and the station skips a repeat.
			_ = a.saveChanges()
		case q.heard != heard: // heard from during the call, so still due
		case err == nil && status == http.StatusUnprocessableEntity:
			q.held = true
		default:
			q.wait = min(max(a.spread.first, 2*q.wait), a.spread.longer)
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
		if q.busy || q.held || len(q.Changes) == 0 || q.retryAt.IsZero() || a.station(id) == nil {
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
		a.startDue(ctx, &wg)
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

func isChangeDelivery(r *http.Request) bool {
	return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, changesPath)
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
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxChangeBytes)).Decode(&c); err != nil || c.Seq == 0 || c.Kind == "" {
		fail(http.StatusBadRequest, `expected {"seq": 1, "kind": "…", "payload": …}`)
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
	var pairing string
	if s != nil {
		pairing = s.TokenHash
	}
	a.mu.Unlock()
	switch {
	case s == nil:
		fail(http.StatusForbidden, "only a paired station sends changes")
		return
	case c.Seq <= last: // a repeat, answered before the kind so it never holds the sender's queue
	case apply == nil:
		fail(http.StatusUnprocessableEntity, "this station does not know that kind of change; update Admiral on it")
		return
	default:
		if err := apply(r.Context(), from, c.Payload); err != nil {
			fail(http.StatusInternalServerError, "could not apply the change")
			return
		}
		if err := a.recordApplied(from, pairing, c.Seq); err != nil {
			fail(http.StatusInternalServerError, "could not save the change as applied")
			return
		}
	}
	// Only now: see authenticateStation.
	a.mu.Lock()
	a.heardFrom(from)
	a.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (a *Auth) recordApplied(from, pairing string, seq uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	// Paired anew or removed while applying: the number belongs to the old pairing.
	if s := a.station(from); s == nil || s.TokenHash != pairing {
		return nil
	}
	last, had := a.spread.applied[from]
	a.spread.applied[from] = seq
	err := a.saveChanges()
	if err != nil {
		delete(a.spread.applied, from)
		if had {
			a.spread.applied[from] = last
		}
	}
	return err
}
