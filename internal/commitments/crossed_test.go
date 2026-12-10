package commitments_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/commitments"
	"github.com/jbuffin/admiral/internal/ledger"
)

const farStation = "22222222222222222222222222222222"

// crossedTrigger names saltpaw on farStation, as the chat stores a promise on a ship the fleet launched there.
func crossedTrigger(kind string) ledger.Commitment {
	c := shipTrigger(kind)
	c.Trigger.Station = farStation
	return c
}

// farLog is the outcome log farStation keeps of the ships this station launched there.
type farLog struct {
	mu      sync.Mutex
	lines   []json.RawMessage
	offline bool
	asked   []string
}

func (f *farLog) read(_ context.Context, station, ship string) ([]json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, station+" "+ship)
	if f.offline || station != farStation {
		return nil, errors.New("unreachable")
	}
	var out []json.RawMessage
	for _, l := range f.lines {
		var rec struct{ Ship string }
		if json.Unmarshal(l, &rec) == nil && rec.Ship == ship {
			out = append(out, l)
		}
	}
	return out, nil
}

func (f *farLog) event(ship, event string, at time.Time, fields map[string]any) {
	line := map[string]any{"v": 1, "ts": stamp(at), "ship": ship, "event": event}
	for k, v := range fields {
		line[k] = v
	}
	raw, _ := json.Marshal(line)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lines = append(f.lines, raw)
}

func (f *farLog) launched(ship string, at time.Time) {
	f.event(ship, "launched", at, map[string]any{"fleet": "alpha", "launched": stamp(at)})
}

func (f *farLog) setOffline(off bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.offline = off
}

func crossedRig(t *testing.T) (*rig, *farLog) {
	g, far := newRig(t), &farLog{}
	g.r.CrossedLog = far.read
	return g, far
}

// poll asks the far station, then ticks.
func (g *rig) poll() {
	g.t.Helper()
	g.r.PollCrossed(context.Background())
	g.tick()
}

func TestASailedTriggerOnACrossedShipFiresWhenItsStationLogsItSailingOff(t *testing.T) {
	g, far := crossedRig(t)
	far.launched("saltpaw", t0.Add(-time.Hour))
	c := g.add(crossedTrigger(ledger.TriggerShipSailed))
	g.poll()
	g.wantWaiting(c.ID)
	far.event("saltpaw", "ended", t0, map[string]any{"exit_code": 0, "signal": nil})
	g.poll()
	g.wantWaiting(c.ID) // a moor may still follow
	g.clk.set(t0.Add(commitments.SettleGrace))
	g.poll()
	g.wantCard(c.ID, commitments.OutcomeReminded)
}

func TestASailedTriggerOnACrossedShipFiresWhenItsMooredPRMerges(t *testing.T) {
	g, far := crossedRig(t)
	far.launched("saltpaw", t0.Add(-time.Hour))
	far.event("saltpaw", "ended", t0.Add(-50*time.Minute), map[string]any{"exit_code": 0, "signal": nil})
	far.event("saltpaw", "moored", t0.Add(-50*time.Minute), nil)
	c := g.add(crossedTrigger(ledger.TriggerShipSailed))
	g.poll()
	g.wantWaiting(c.ID)
	far.event("saltpaw", "unmoored", t0, map[string]any{"reason": "merged"})
	g.poll()
	g.wantCard(c.ID, commitments.OutcomeReminded)
}

func TestAnAnchoredTriggerOnACrossedShipFiresWhenItsStationLogsAnError(t *testing.T) {
	g, far := crossedRig(t)
	far.launched("saltpaw", t0.Add(-time.Hour))
	c := g.add(crossedTrigger(ledger.TriggerShipAnchored))
	g.poll()
	g.wantWaiting(c.ID)
	far.event("saltpaw", "ended", t0, map[string]any{"exit_code": 1, "signal": nil})
	g.poll()
	g.wantCard(c.ID, commitments.OutcomeReminded)
	g.poll()
	if n := len(g.cardsOf(c.ID, commitments.OutcomeReminded)); n != 1 {
		t.Errorf("%d reminded cards, want the commitment to fire once", n)
	}
}

func TestAnAnchoredTriggerOnACrossedShipDropsWhenTheShipSailsOff(t *testing.T) {
	g, far := crossedRig(t)
	far.launched("saltpaw", t0.Add(-time.Hour))
	far.event("saltpaw", "ended", t0.Add(-time.Minute), map[string]any{"exit_code": 0, "signal": nil})
	c := g.add(crossedTrigger(ledger.TriggerShipAnchored))
	g.poll()
	if card := g.wantCard(c.ID, commitments.OutcomeDropped); card.Why != "the ship sailed off, so it will not anchor" {
		t.Errorf("dropped because %q, want the ship sailed off", card.Why)
	}
}

func TestAStoppedOrDismissedCrossedShipDropsEitherTrigger(t *testing.T) {
	for _, end := range []string{"stopped", "dismissed"} {
		for _, kind := range []string{ledger.TriggerShipSailed, ledger.TriggerShipAnchored} {
			t.Run(end+" "+kind, func(t *testing.T) {
				g, far := crossedRig(t)
				far.launched("saltpaw", t0.Add(-time.Hour))
				far.event("saltpaw", "ended", t0.Add(-time.Minute), map[string]any{"exit_code": nil, "signal": "KILL"})
				far.event("saltpaw", end, t0.Add(-time.Minute), nil)
				c := g.add(crossedTrigger(kind))
				g.poll()
				g.wantCard(c.ID, commitments.OutcomeDropped)
			})
		}
	}
}

func TestACrossedShipWokenStillFiresItsTrigger(t *testing.T) {
	g, far := crossedRig(t)
	far.launched("saltpaw", t0.Add(-time.Hour))
	c := g.add(crossedTrigger(ledger.TriggerShipAnchored))
	far.event("saltpaw", "ended", t0.Add(-50*time.Minute), map[string]any{"exit_code": 0, "signal": nil})
	far.event("saltpaw", "moored", t0.Add(-50*time.Minute), nil)
	far.event("saltpaw", "woken", t0.Add(-10*time.Minute), map[string]any{"round": 2, "launched": stamp(t0.Add(-10 * time.Minute))})
	g.poll()
	g.wantWaiting(c.ID)
	far.event("saltpaw", "ended", t0, map[string]any{"exit_code": 1, "signal": nil})
	g.poll()
	g.wantCard(c.ID, commitments.OutcomeReminded)
}

func TestALaterShipOfTheSameNameDoesNotJudgeACrossedTrigger(t *testing.T) {
	g, far := crossedRig(t)
	far.launched("saltpaw", t0.Add(-time.Minute))
	far.event("saltpaw", "ended", t0, map[string]any{"exit_code": 1, "signal": nil})
	c := g.add(crossedTrigger(ledger.TriggerShipAnchored))
	g.clk.set(t0.Add(time.Hour))
	g.poll()
	g.wantWaiting(c.ID)
}

func TestAnUnreachableStationKeepsItsLastAnswerAndJudgesNothingNew(t *testing.T) {
	g, far := crossedRig(t)
	far.launched("saltpaw", t0.Add(-time.Hour))
	far.setOffline(true)
	c := g.add(crossedTrigger(ledger.TriggerShipSailed))
	g.poll()
	g.wantWaiting(c.ID)
	far.setOffline(false)
	far.event("saltpaw", "ended", t0, map[string]any{"exit_code": 0, "signal": nil})
	g.poll() // the clean end is seen, and the settle has not passed
	far.setOffline(true)
	g.clk.set(t0.Add(commitments.SettleGrace))
	g.poll()
	g.wantCard(c.ID, commitments.OutcomeReminded)
	far.mu.Lock()
	defer far.mu.Unlock()
	for _, a := range far.asked {
		if a != farStation+" saltpaw" {
			t.Errorf("the runner asked for %q, want only saltpaw on its own station", a)
		}
	}
}

func TestAFarStationsRecordsNeverJudgeATriggerOnALocalShip(t *testing.T) {
	g, far := crossedRig(t)
	g.launched("saltpaw", t0.Add(-time.Hour))
	far.launched("saltpaw", t0.Add(-time.Hour))
	far.event("saltpaw", "ended", t0, map[string]any{"exit_code": 1, "signal": nil})
	c := g.add(shipTrigger(ledger.TriggerShipAnchored))
	g.poll()
	g.wantWaiting(c.ID) // the local log says nothing yet, whatever the far station logs
	g.endedError("saltpaw", t0.Add(time.Minute))
	g.clk.set(t0.Add(time.Hour))
	g.poll()
	g.wantCard(c.ID, commitments.OutcomeReminded)
}

func TestRunAsksTheFarStationOnItsOwn(t *testing.T) {
	g, far := crossedRig(t)
	far.launched("saltpaw", t0.Add(-time.Hour))
	far.event("saltpaw", "ended", t0.Add(-time.Minute), map[string]any{"exit_code": 1, "signal": nil})
	c := g.add(crossedTrigger(ledger.TriggerShipAnchored))
	g.startRun()
	g.wantCard(c.ID, commitments.OutcomeReminded)
}
