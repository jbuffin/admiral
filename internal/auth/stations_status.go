package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/stationload"
	"github.com/jbuffin/admiral/internal/tailscale"
)

const (
	capStatus = "station-status"
	capLoad   = stationload.Capability
	// The whole listing, so one silent station never holds the page up.
	statusDeadline = 2500 * time.Millisecond
	capFleetRelay  = "fleet-relay"
	maxFleets      = 100
	// A palette index is a counter the page wraps, so this only refuses nonsense.
	maxColorIndex = 1 << 16
)

// Summary is what this Mac tells the group about itself.
type Summary struct {
	Version string         `json:"version"`
	Ships   int            `json:"ships"`
	Fleets  []FleetSummary `json:"fleets"`
}

// FleetSummary names one configured fleet and how its station colors it.
type FleetSummary struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Color      string `json:"color,omitempty"`
	Ink        string `json:"ink,omitempty"`
	ColorIndex *int   `json:"color_index,omitempty"`
	// CanLaunch is nil when the station that listed the fleet did not say.
	CanLaunch *bool `json:"can_launch,omitempty"`
}

var hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// UnmarshalJSON drops a bad color field alone: another station chooses it, and it must not hide the fleet.
func (f *FleetSummary) UnmarshalJSON(data []byte) error {
	var got struct {
		Key        string          `json:"key"`
		Name       string          `json:"name"`
		Color      json.RawMessage `json:"color"`
		Ink        json.RawMessage `json:"ink"`
		ColorIndex json.RawMessage `json:"color_index"`
		CanLaunch  json.RawMessage `json:"can_launch"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		return err
	}
	hex := func(raw json.RawMessage) string {
		var s string
		if json.Unmarshal(raw, &s) != nil || !hexColor.MatchString(s) {
			return ""
		}
		return s
	}
	*f = FleetSummary{Key: got.Key, Name: got.Name, Color: hex(got.Color), Ink: hex(got.Ink)}
	var index *int
	if json.Unmarshal(got.ColorIndex, &index) == nil && index != nil && *index >= 0 && *index <= maxColorIndex {
		f.ColorIndex = index
	}
	var can *bool
	if json.Unmarshal(got.CanLaunch, &can) == nil {
		f.CanLaunch = can
	}
	return nil
}

func sameFleet(a, b FleetSummary) bool {
	same := samePointed(a.ColorIndex, b.ColorIndex) && samePointed(a.CanLaunch, b.CanLaunch)
	a.ColorIndex, b.ColorIndex, a.CanLaunch, b.CanLaunch = nil, nil, nil, nil
	return same && a == b
}

func samePointed[T comparable](a, b *T) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// WithSummary gives this Mac's own summary.
func WithSummary(summary func() Summary) Option { return func(a *Auth) { a.summary = summary } }

// WithCapabilities gives the capabilities this station advertises, which a listing checks each station for.
func WithCapabilities(names []string) Option { return func(a *Auth) { a.capabilities = names } }

// WithStatusDeadline bounds how long listing the stations waits for them.
func WithStatusDeadline(d time.Duration) Option { return func(a *Auth) { a.statusWait = d } }

// stationStatus is what a listing says a station is doing.
type stationStatus struct {
	Online bool `json:"online"`
	Summary
	Missing []string `json:"missing"`
	// Reason is why an offline station cannot be used or reached.
	Reason string `json:"reason,omitempty"`
}

func (a *Auth) ownSummary() Summary {
	var s Summary
	if a.summary != nil {
		s = a.summary()
	}
	if s.Fleets == nil {
		s.Fleets = []FleetSummary{}
	}
	return s
}

// A station asks this of the others; a person reads the listing instead.
func (a *Auth) serveStationSummary(w http.ResponseWriter, r *http.Request) {
	if _, ok := StationID(r); !ok {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only a paired station reads the summary"})
		return
	}
	writeJSON(w, http.StatusOK, a.ownSummary())
}

// probe is one station's answer; summary is nil when it lacks the route or the route failed.
type probe struct {
	version string
	missing []string
	summary *Summary
}

func (a *Auth) getStation(ctx context.Context, dns, token, path string, into any) error {
	status, raw, err := a.callStation(ctx, http.MethodGet, dns, token, path, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return errors.New(http.StatusText(status))
	}
	return json.Unmarshal(raw, into)
}

type stationVersion struct {
	Version      string   `json:"version"`
	APIVersions  []int    `json:"api_versions"`
	Capabilities []string `json:"capabilities"`
}

// otherVersion is a station that answered, sharing no API version with this one.
type otherVersion struct{ theirs []int }

func (otherVersion) Error() string { return "no shared API version" }

// The version first: a station on another API version may serve no /api/v1 route.
func (a *Auth) askVersion(ctx context.Context, dns, token string) (stationVersion, error) {
	var v stationVersion
	if err := a.getStation(ctx, dns, token, "/api/version", &v); err != nil {
		return v, err
	}
	if !slices.ContainsFunc(v.APIVersions, func(n int) bool { return slices.Contains(a.apiVersions, n) }) {
		return v, otherVersion{v.APIVersions}
	}
	return v, nil
}

func (a *Auth) askStation(ctx context.Context, dns, token string) (probe, error) {
	v, err := a.askVersion(ctx, dns, token)
	if err != nil {
		return probe{}, err
	}
	p := probe{version: cleanName(v.Version), missing: []string{}}
	// station-status and station-load are probed even when this station does not advertise them.
	for _, c := range slices.Concat([]string{capStatus, capLoad}, a.capabilities, []string{capFleetRelay}) {
		if !slices.Contains(v.Capabilities, c) && !slices.Contains(p.missing, c) {
			p.missing = append(p.missing, c)
		}
	}
	if slices.Contains(p.missing, capStatus) {
		return p, nil
	}
	var s Summary
	if err := a.getStation(ctx, dns, token, "/api/v1/stations/summary", &s); err != nil {
		return p, nil // it answered, so it is online with what it last said
	}
	// The other station chooses all of this, and it is kept on disk here.
	s.Ships = max(s.Ships, 0)
	s.Fleets = s.Fleets[:min(len(s.Fleets), maxFleets)]
	for i, f := range s.Fleets {
		s.Fleets[i].Key, s.Fleets[i].Name = cleanName(f.Key), cleanName(f.Name)
	}
	p.summary = &s
	return p, nil
}

// askStations is what each station answered, and why each one on another API version or not looked up cannot be used.
func (a *Auth) askStations(ctx context.Context) (map[string]probe, map[string]string) {
	ctx, cancel := context.WithTimeout(ctx, a.statusWait)
	defer cancel()
	a.mu.Lock()
	var ask []stationRecord
	for _, s := range a.stations {
		if s.PeerToken != "" {
			ask = append(ask, *s)
		}
	}
	a.mu.Unlock()
	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)
	self := a.Self().Name
	answers, reasons := map[string]probe{}, map[string]string{}
	for _, s := range ask {
		wg.Go(func() {
			p, err := a.askStation(ctx, s.NodeName, s.PeerToken)
			if other := (otherVersion{}); errors.As(err, &other) {
				mu.Lock()
				reasons[s.ID] = server.OtherVersionReason(a.apiVersions, other.theirs, self, s.Name)
				mu.Unlock()
			}
			if lookup := (*tailscale.LookupError)(nil); errors.As(err, &lookup) {
				mu.Lock()
				reasons[s.ID] = lookup.Error()
				mu.Unlock()
			}
			if err != nil {
				return
			}
			mu.Lock()
			answers[s.ID] = p
			mu.Unlock()
			a.keepAnswer(s, p)
		})
	}
	wg.Wait()
	return answers, reasons
}

// keepAnswer saves what a station said, so it still shows while the station is offline.
func (a *Auth) keepAnswer(asked stationRecord, p probe) {
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.station(asked.ID)
	if old == nil || old.PeerToken != asked.PeerToken { // removed or paired anew since it was asked
		return
	}
	rec := *old
	rec.Version = p.version
	if p.summary != nil {
		rec.Ships, rec.Fleets = p.summary.Ships, p.summary.Fleets
	}
	now := a.now()
	// Only a change or a minute's age is worth a write.
	if rec.Version == old.Version && rec.Ships == old.Ships && slices.EqualFunc(rec.Fleets, old.Fleets, sameFleet) && now.Sub(old.LastSeen) < time.Minute {
		return
	}
	rec.LastSeen = now
	list := slices.Clone(a.stations)
	list[slices.Index(list, old)] = &rec
	_ = a.setStations(list)
}
