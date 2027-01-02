package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/chat"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/ships"
)

const (
	// shipCardLookback bounds the log a pass reads; a voyage's own state decides what is still pending.
	shipCardLookback = 14 * 24 * time.Hour
	shipCardTick     = 5 * time.Second
	// crossedRecordsEvery is how often a paired station is asked for its ships' records when nothing changed.
	crossedRecordsEvery = 30 * time.Second
)

// shipCardRunner feeds the ship snapshot and the outcome log to the chat's ship card detector.
type shipCardRunner struct {
	cards   *chat.ShipCards
	list    func() []ships.Ship
	dir     string
	ready   <-chan struct{}
	now     func() time.Time
	flush   func() // returns once the log holds every record queued before the call
	changed chan struct{}
	cached  map[string]cachedRecords
	logf    func(format string, args ...any)
	lastErr string

	stations func() []chat.CrossedStation
	outcomes func(ctx context.Context, station, ship string) ([]json.RawMessage, error)
	after    func(time.Duration) <-chan time.Time
	refetch  chan struct{}
	listed   string // the crossed ships of the last pass and their statuses; only pass reads it
	mu       sync.Mutex
	far      map[farShipKey]farRecords
}

type farShipKey struct{ station, ship string }

// farRecords is a crossed ship's records as last read, and what it was listed as then.
type farRecords struct {
	listing farListing
	recs    []chat.ShipRecord
}

// farListing is a crossed ship's launch stamp and status; the stamp tells a reused name from the ship before it.
type farListing struct{ stamp, status string }

func listingOf(sh ships.Ship) farListing {
	return farListing{cmp.Or(sh.FirstLaunched, sh.Launched), sh.Status}
}

type cachedRecords struct {
	size  int64
	mtime time.Time
	recs  []chat.ShipRecord
}

func newShipCardRunner(home string, post func(fleet string, c chat.ShipCard) error, list func() []ships.Ship, ready <-chan struct{}) *shipCardRunner {
	return &shipCardRunner{cards: chat.NewShipCards(home, post), list: list, dir: filepath.Join(home, "outcomes"), ready: ready, now: time.Now,
		changed: make(chan struct{}, 1), cached: map[string]cachedRecords{},
		after: time.After, refetch: make(chan struct{}, 1), far: map[farShipKey]farRecords{},
		logf: func(format string, args ...any) { fmt.Fprintf(os.Stderr, "admiral: "+format+"\n", args...) }}
}

// follow makes the runner card the ships this station launched on paired stations.
func (r *shipCardRunner) follow(stations func() []chat.CrossedStation, outcomes func(context.Context, string, string) ([]json.RawMessage, error)) {
	r.stations, r.outcomes = stations, outcomes
}

// Changed asks for a pass soon; it never blocks.
func (r *shipCardRunner) Changed() { wake(r.changed) }

func wake(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Run passes on every change and every few seconds, so a sail-off settles when its grace ends. It waits for the
// service's first listing: a pass over an empty list would seed nothing and then post a card for every ship already moored.
func (r *shipCardRunner) Run(ctx context.Context) {
	if r.ready != nil {
		select {
		case <-r.ready:
		case <-ctx.Done():
			return
		}
	}
	if r.outcomes != nil {
		go r.fetchLoop(ctx) // off the pass loop: a slow station must not delay this station's cards
	}
	tick := time.NewTicker(shipCardTick)
	defer tick.Stop()
	for {
		r.pass()
		select {
		case <-ctx.Done():
			return
		case <-r.changed:
		case <-tick.C:
		}
	}
}

func (r *shipCardRunner) pass() {
	if r.flush != nil {
		r.flush()
	}
	now := r.now()
	err := r.cards.Observe(r.list(), r.records(now), now, r.crossed()...)
	switch {
	case err == nil:
		r.lastErr = ""
	case err.Error() != r.lastErr:
		r.lastErr = err.Error()
		r.logf("ship cards: %v", err)
	}
}

func (r *shipCardRunner) fetchLoop(ctx context.Context) {
	for {
		r.fetch(ctx)
		r.Changed()
		select {
		case <-ctx.Done():
			return
		case <-r.refetch:
		case <-r.after(crossedRecordsEvery):
		}
	}
}

// crossed is what the paired stations list, each with the records read of its ships, and asks for a fetch when that list
// changed. A listed ship's records are left out until they were read for its present status: older ones would miss its end.
func (r *shipCardRunner) crossed() []chat.CrossedStation {
	if r.stations == nil {
		return nil
	}
	stations := r.stations()
	var listed strings.Builder
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range stations {
		st := &stations[i]
		present := map[string]farListing{}
		for _, sh := range st.Ships {
			if r.cards.Crossed(sh) {
				l := listingOf(sh)
				present[sh.Session] = l
				listed.WriteString(st.ID + "/" + sh.Session + "@" + l.stamp + "=" + l.status + ";")
			}
		}
		st.Records = map[string][]chat.ShipRecord{}
		for k, f := range r.far {
			if k.station != st.ID {
				continue
			}
			if now, on := present[k.ship]; !on || now == f.listing {
				st.Records[k.ship] = slices.Clone(f.recs)
			} else {
				r.far[k] = farRecords{recs: f.recs} // matches no listing again until a good read
			}
		}
	}
	if s := listed.String(); s != r.listed {
		r.listed = s
		wake(r.refetch)
	}
	return stations
}

// fetch reads the records of every crossed ship that is listed or still owed a card, one station beside another.
// A failed read keeps the last answer, which is not one for a status the ship has taken since.
func (r *shipCardRunner) fetch(ctx context.Context) {
	if r.stations == nil {
		return
	}
	open := r.cards.OpenCrossed()
	wanted := map[farShipKey]bool{}
	var wg sync.WaitGroup
	for _, st := range r.stations() {
		want := map[string]farListing{} // by session; zero for a ship that has left the list
		for _, s := range open[st.ID] {
			want[s] = farListing{}
		}
		for _, sh := range st.Ships {
			if r.cards.Crossed(sh) {
				want[sh.Session] = listingOf(sh)
			}
		}
		for ship := range want {
			wanted[farShipKey{st.ID, ship}] = true
		}
		wg.Go(func() {
			for _, ship := range slices.Sorted(maps.Keys(want)) {
				recs, err := r.farRecords(ctx, st.ID, ship)
				if err != nil {
					continue // the last answer stands
				}
				r.mu.Lock()
				r.far[farShipKey{st.ID, ship}] = farRecords{want[ship], recs}
				r.mu.Unlock()
			}
		})
	}
	wg.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	maps.DeleteFunc(r.far, func(k farShipKey, _ farRecords) bool { return !wanted[k] })
}

func (r *shipCardRunner) farRecords(ctx context.Context, station, ship string) ([]chat.ShipRecord, error) {
	raws, err := r.outcomes(ctx, station, ship)
	if err != nil {
		return nil, err
	}
	var lines bytes.Buffer
	for _, raw := range raws {
		if json.Compact(&lines, raw) == nil {
			lines.WriteByte('\n')
		}
	}
	return slices.DeleteFunc(parseShipRecords(lines.Bytes()), func(rec chat.ShipRecord) bool { return rec.Ship != ship }), nil
}

// records is the log's records of the lookback.
func (r *shipCardRunner) records(now time.Time) []chat.ShipRecord {
	files, err := outcomes.MonthFiles(r.dir)
	if err != nil {
		return nil
	}
	since := now.Add(-shipCardLookback)
	var out []chat.ShipRecord
	kept := map[string]cachedRecords{}
	for _, f := range files {
		if end := f.End(); !end.IsZero() && !end.After(since) {
			continue
		}
		info, err := os.Stat(f.Path)
		if err != nil {
			continue
		}
		c, ok := r.cached[f.Path]
		if !ok || c.size != info.Size() || !c.mtime.Equal(info.ModTime()) {
			data, err := os.ReadFile(f.Path)
			if err != nil {
				continue
			}
			c = cachedRecords{size: info.Size(), mtime: info.ModTime(), recs: parseShipRecords(data)}
		}
		kept[f.Path] = c
		for _, rec := range c.recs {
			if !rec.At.Before(since) {
				out = append(out, rec)
			}
		}
	}
	r.cached = kept
	return out
}

func parseShipRecords(data []byte) []chat.ShipRecord {
	var out []chat.ShipRecord
	br := bufio.NewReaderSize(bytes.NewReader(data), 64<<10)
	for {
		line, err := outcomes.ReadLine(br)
		if len(line) > 0 && line[0] == '{' {
			var raw struct {
				TS        time.Time       `json:"ts"`
				Ship      string          `json:"ship"`
				Event     string          `json:"event"`
				Reason    string          `json:"reason"`
				ExitCode  *int            `json:"exit_code"`
				Signal    *string         `json:"signal"`
				Returned  bool            `json:"returned"`
				Scout     bool            `json:"scout"`
				Report    json.RawMessage `json:"report"`
				Returning bool            `json:"returning"`
				Result    string          `json:"result"`
			}
			if json.Unmarshal(line, &raw) == nil && raw.Ship != "" {
				out = append(out, chat.ShipRecord{At: raw.TS, Ship: raw.Ship, Event: raw.Event, Reason: raw.Reason,
					Clean: raw.Event == "ended" && raw.Signal == nil && raw.ExitCode != nil && *raw.ExitCode == 0, Returned: raw.Returned, Scout: raw.Scout, Result: raw.Result, Returning: raw.Returning, ReportResult: moor.ParseReport(raw.Report).Result})
			}
		}
		if err != nil {
			return out
		}
	}
}

// shipReportHook queues a card's report turn with the result its ended record carried, and the live report's when it did not.
func shipReportHook(enqueue func(fleet string, c chat.ShipCard, reportResult string) error, live func(session string) string) func(string, chat.ShipCard) error {
	return func(fleet string, c chat.ShipCard) error {
		result := c.ReportResult
		if result == "" && c.Station == "" {
			result = live(c.Ship)
		}
		return enqueue(fleet, c, result)
	}
}
