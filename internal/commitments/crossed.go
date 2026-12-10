package commitments

import (
	"bytes"
	"context"

	"github.com/jbuffin/admiral/internal/ledger"
)

// crossedKey is a crossed ship by the station it runs on and its session.
type crossedKey struct{ station, ship string }

// crossedAnswer is what the ship's station last said of it, kept raw to see a change.
type crossedAnswer struct {
	raw []byte
	log *shipLog
}

// crossedLoop reads the crossed ships' records on its own timer so a slow or offline station never holds the tick.
func (r *Runner) crossedLoop(ctx context.Context) {
	for ctx.Err() == nil {
		if r.PollCrossed(ctx) {
			r.Changed()
		}
		select {
		case <-ctx.Done():
			return
		case <-r.Clock.After(pollEvery):
		}
	}
}

// PollCrossed asks each station once for the records of the crossed ships open triggers name, and reports whether any
// answer changed. A station that can't answer keeps its last answer, so an offline station judges nothing new.
func (r *Runner) PollCrossed(ctx context.Context) bool {
	if r.CrossedLog == nil {
		return false
	}
	var wanted []crossedKey
	seen := map[crossedKey]bool{}
	for _, fleet := range r.Fleets() {
		list, err := r.Ledger.Commitments(fleet)
		if err != nil {
			continue
		}
		for _, c := range list {
			if c.Trigger.Station == "" || c.Waiting || (c.Trigger.Kind != ledger.TriggerShipSailed && c.Trigger.Kind != ledger.TriggerShipAnchored) {
				continue
			}
			k := crossedKey{c.Trigger.Station, c.Trigger.Subject}
			if !seen[k] {
				seen[k] = true
				wanted = append(wanted, k)
			}
		}
	}
	answers := map[crossedKey]crossedAnswer{}
	changed := false
	for _, k := range wanted {
		r.gmu.Lock()
		prev, had := r.crossed[k]
		r.gmu.Unlock()
		lines, err := r.CrossedLog(ctx, k.station, k.ship)
		if err != nil {
			if had {
				answers[k] = prev
			}
			continue
		}
		a := crossedAnswer{log: &shipLog{byShip: map[string][]rec{}}}
		for _, line := range lines {
			a.raw = append(append(a.raw, line...), '\n')
			a.log.add(line)
		}
		// The station names the ship it was asked about; a record of any other is not this trigger's.
		a.log.byShip = map[string][]rec{k.ship: a.log.byShip[k.ship]}
		changed = changed || !had || !bytes.Equal(prev.raw, a.raw)
		answers[k] = a
	}
	r.gmu.Lock()
	r.crossed = answers
	r.gmu.Unlock()
	return changed
}

// crossedLog is the last records the ship's station gave, or nil before any answer.
func (r *Runner) crossedLog(c ledger.Commitment) *shipLog {
	r.gmu.Lock()
	defer r.gmu.Unlock()
	a, ok := r.crossed[crossedKey{c.Trigger.Station, c.Trigger.Subject}]
	if !ok {
		return nil
	}
	return a.log
}
