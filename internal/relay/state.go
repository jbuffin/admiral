package relay

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/tailscale"
)

// A station is offline once it has had no subscription for OfflineAfter and fails the version probe then (an answer
// starts the wait over), at once when it shares no API version with this one, or from the start when its ships were
// stored. Only a ships message brings it back. A station offline because its name cannot be looked up gets no offline
// line until a probe fails for another reason.

type outage struct{ stop func() }

// Offline is the paired stations that are offline now, by station ID.
func (r *Relay) Offline() map[string]server.OfflineStation {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]server.OfflineStation{}
	// As Ships: the stored ships it lists before Run are not from a station heard from.
	if r.feeds == nil {
		for id, st := range r.stored {
			out[id] = server.OfflineStation{Seen: st.Seen}
		}
		return out
	}
	for id, f := range r.feeds {
		if f.offline {
			out[id] = server.OfflineStation{Seen: f.seen, Reason: f.why()}
		}
	}
	return out
}

// why is the reason an offline station shows; called with Relay.mu held.
func (f *stationFeed) why() string { return cmp.Or(f.reason, f.lookup) }

func lookupReason(err error) string {
	var lookup *tailscale.LookupError
	if errors.As(err, &lookup) {
		return lookup.Error()
	}
	return ""
}

// noteProbe keeps or clears the lookup reason, and adds the offline line it held back once the station is looked up
// and still does not answer.
func (r *Relay) noteProbe(ctx context.Context, f *stationFeed, err error) {
	r.mu.Lock()
	changed, due := false, false
	at := r.clock()
	if ctx.Err() == nil && r.feeds[f.station.ID] == f {
		before := f.why()
		f.lookup = lookupReason(err)
		changed = f.offline && f.why() != before
		if err != nil && f.lookup == "" && f.lineHeld {
			f.lineHeld, due = false, true
		}
	}
	r.mu.Unlock()
	if due {
		r.wentOffline(f, at)
	}
	if changed {
		r.changed()
	}
}

// probe asks the station's version; reason is set when it answers with no API version shared with this one. The route
// is unversioned because such a station may serve no /api/v1 one.
func (r *Relay) probe(ctx context.Context, f *stationFeed) (reason string, err error) {
	s := r.stationOf(f)
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(s.URL, "/")+"/api/version", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	res, err := r.client().Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusGone && r.Refused != nil {
		body, err := io.ReadAll(io.LimitReader(res.Body, 4<<10))
		if err == nil {
			r.Refused(s.ID, s.Token, body)
		}
	}
	if res.StatusCode != http.StatusOK {
		return "", errors.New(res.Status)
	}
	var v struct {
		APIVersions  []int    `json:"api_versions"`
		Capabilities []string `json:"capabilities"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&v); err != nil {
		return "", err
	}
	var self string
	if r.SelfName != nil {
		self = r.SelfName()
	}
	reason = server.OtherVersionReason(server.APIVersions, v.APIVersions, self, s.Name)
	// With no API version shared, nothing it says it does reaches this station.
	if reason != "" {
		v.Capabilities = nil
	}
	dropped := false
	r.mu.Lock()
	if r.feeds[s.ID] == f {
		dropped = slices.ContainsFunc(f.capabilities, func(c string) bool { return !slices.Contains(v.Capabilities, c) })
		f.capabilities = v.Capabilities
	}
	r.mu.Unlock()
	// An expiry's probe refuses no version, so a lost capability reports itself.
	if dropped {
		r.changed()
	}
	return reason, nil
}

// startOutage starts the wait before f's station counts as offline, unless it is running or has run out.
func (r *Relay) startOutage(ctx context.Context, f *stationFeed) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.feeds[f.station.ID] == f && !f.offline && f.outage == nil {
		r.waitOutage(ctx, f)
	}
}

// waitOutage is called with r.mu held.
func (r *Relay) waitOutage(ctx context.Context, f *stationFeed) {
	after := r.OfflineAfter
	if after == 0 {
		after = defaultOffline
	}
	o := &outage{}
	f.outage = o
	expire := func() { r.expire(ctx, f, o) }
	if r.AfterFunc != nil {
		o.stop = r.AfterFunc(after, expire)
		return
	}
	timer := time.AfterFunc(after, expire)
	o.stop = func() { timer.Stop() }
}

// expire marks the station offline, unless it still answers the probe, which starts the wait over.
func (r *Relay) expire(ctx context.Context, f *stationFeed, o *outage) {
	if ctx.Err() != nil {
		return
	}
	_, err := r.probe(ctx, f)
	r.mu.Lock()
	at := r.clock()
	current := ctx.Err() == nil && r.feeds[f.station.ID] == f && f.outage == o
	held := false
	if current && err == nil {
		r.waitOutage(ctx, f)
	} else if current {
		f.outage, f.offline = nil, true
		f.lookup = lookupReason(err)
		held = f.lookup != ""
		f.lineHeld = held
		r.keep(f, true)
	}
	r.mu.Unlock()
	if current && err != nil {
		if !held {
			r.wentOffline(f, at)
		}
		call(r.AttentionChanged)
		r.changed()
	}
}

// wentOffline tells the offline hook once per outage; the caller holds no lock.
func (r *Relay) wentOffline(f *stationFeed, at time.Time) {
	if r.WentOffline != nil {
		s := r.stationOf(f)
		r.WentOffline(s.ID, s.Name, at)
	}
}

// stationOf copies the feed's station under the lock, since a rename writes it.
func (r *Relay) stationOf(f *stationFeed) auth.PairedStation {
	r.mu.Lock()
	defer r.mu.Unlock()
	return f.station
}

// stopOutage is called with Relay.mu held.
func (f *stationFeed) stopOutage() {
	if f.outage != nil {
		f.outage.stop()
		f.outage = nil
	}
}

func (r *Relay) refuseVersion(f *stationFeed, reason string) {
	r.mu.Lock()
	changed := r.feeds[f.station.ID] == f && f.reason != reason
	wasOffline := changed && f.offline
	at := r.clock()
	due := changed && (!f.offline || f.lineHeld)
	if changed {
		f.lineHeld = false
		f.stopOutage()
		f.offline, f.reason = true, reason
		r.keep(f, true)
	}
	r.mu.Unlock()
	if due {
		r.wentOffline(f, at)
	}
	if changed && !wasOffline {
		call(r.AttentionChanged)
	}
	if changed {
		r.changed()
	}
}

func (r *Relay) reasonOf(f *stationFeed) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return f.reason
}

// sameVersion drops the reason of a station that was on another API version; it stays offline until it returns.
func (r *Relay) sameVersion(f *stationFeed) {
	r.mu.Lock()
	changed := r.feeds[f.station.ID] == f && f.reason != ""
	if changed {
		f.reason = ""
	}
	r.mu.Unlock()
	if changed {
		r.changed()
	}
}

func (r *Relay) saw(f *stationFeed) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f.seen = r.clock()
}
