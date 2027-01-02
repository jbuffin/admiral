package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/chat"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/ships"
)

// The detector must read the records the ships service really writes: exit_code and signal on an ended line, the reason of
// an unmoored one and the returned flag of a stopped one.
func TestTheShipCardRunnerReadsTheOutcomeLogsRealRecordShapes(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	w := outcomes.New(filepath.Join(dir, "outcomes"), func(string, ...any) {})
	w.Now = func() time.Time { return at }
	zero, kill := 0, "KILL"
	for _, r := range []outcomes.Record{
		{Ship: "clean", Event: "ended", Fields: map[string]any{"exit_code": zero}},
		{Ship: "reported", Event: "ended", Fields: map[string]any{"exit_code": zero, "report": json.RawMessage(`{"version":2,"prs":[],"result":"done"}`)}},
		{Ship: "killed", Event: "ended", Fields: map[string]any{"signal": kill}},
		{Ship: "failed", Event: "ended", Fields: map[string]any{"exit_code": 1}},
		{Ship: "merged", Event: "unmoored", Fields: map[string]any{"reason": "merged", "returning": true, "prs": []map[string]string{{"url": "u", "state": "MERGED"}}}},
		{Ship: "back", Event: "stopped", Fields: map[string]any{"returned": true}},
		{Ship: "scouted", Event: "stopped", Fields: map[string]any{"scout": true}},
		{Ship: "halted", Event: "stopped"},
	} {
		w.Enqueue(r, nil)
	}
	w.Close()

	r := newShipCardRunner(dir, func(string, chat.ShipCard) error { return nil }, nil, nil)
	got := r.records(at.Add(time.Minute))
	want := []chat.ShipRecord{
		{At: at, Ship: "clean", Event: "ended", Clean: true},
		{At: at, Ship: "reported", Event: "ended", Clean: true, ReportResult: "done"},
		{At: at, Ship: "killed", Event: "ended"},
		{At: at, Ship: "failed", Event: "ended"},
		{At: at, Ship: "merged", Event: "unmoored", Reason: "merged", Returning: true},
		{At: at, Ship: "back", Event: "stopped", Returned: true},
		{At: at, Ship: "scouted", Event: "stopped", Scout: true},
		{At: at, Ship: "halted", Event: "stopped"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("records = %+v, want %+v", got, want)
	}
}

// A pass is asked for as soon as a record is queued, so it must wait for the writer or it reads a log without it.
func TestAShipCardPassReadsTheRecordsQueuedBeforeIt(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	snap := []ships.Ship{{Session: "calm-otter", Fleet: "work", FirstLaunched: at.Format(time.RFC3339), Status: ships.StatusMoored}}
	var got []string
	r := newShipCardRunner(dir, func(_ string, c chat.ShipCard) error {
		got = append(got, c.Result)
		return nil
	}, func() []ships.Ship { return snap }, nil)
	r.now = func() time.Time { return at.Add(time.Minute) }
	r.pass() // seeds
	snap = nil
	r.flush = func() {
		w := outcomes.New(filepath.Join(dir, "outcomes"), func(string, ...any) {})
		w.Now = func() time.Time { return at.Add(time.Minute) }
		w.Enqueue(outcomes.Record{Ship: "calm-otter", Event: "unmoored", Fields: map[string]any{"reason": "closed"}}, nil)
		w.Close()
	}
	r.pass()
	if !slices.Equal(got, []string{"sailed_off"}) {
		t.Errorf("cards = %v, want [sailed_off]", got)
	}
}

// A clean-exited ship's report file is gone by the time it is moored, so the result must come from its ended record.
func TestAMooredShipsReportTurnCarriesTheResultFromItsEndedRecord(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	w := outcomes.New(filepath.Join(dir, "outcomes"), func(string, ...any) {})
	w.Now = func() time.Time { return at.Add(time.Minute) }
	zero := 0
	w.Enqueue(outcomes.Record{Ship: "calm-otter", Event: "ended", Fields: map[string]any{"exit_code": zero, "report": json.RawMessage(`{"version":2,"prs":[{"url":"https://github.com/acme/api/pull/7"}],"result":"done"}`)}}, nil)
	w.Close()

	quick := ships.Ship{Session: "calm-otter", Name: "Calm Otter", Fleet: "work", Via: "admiralbot", FirstLaunched: at.Format(time.RFC3339), Status: ships.StatusUnderway}
	snap := []ships.Ship{quick}
	var got []string
	r := newShipCardRunner(dir, func(string, chat.ShipCard) error { return nil }, func() []ships.Ship { return snap }, nil)
	r.cards.QueueReports(shipReportHook(func(fleet string, c chat.ShipCard, result string) error {
		got = append(got, c.Result+":"+result)
		return nil
	}, func(string) string { return "" }))
	r.now = func() time.Time { return at.Add(2 * time.Minute) }
	idle := ships.Ship{Session: "idle-gull", Fleet: "home", FirstLaunched: at.Format(time.RFC3339), Status: ships.StatusUnderway}
	snap = []ships.Ship{idle}
	r.pass()
	quick.Status, quick.PRs = ships.StatusMoored, []moor.PR{{URL: "https://github.com/acme/api/pull/7"}}
	snap = []ships.Ship{idle, quick}
	r.pass()
	if !slices.Equal(got, []string{"moored:done"}) {
		t.Errorf("report turns = %v, want [moored:done]", got)
	}
}

func TestTheShipCardRunnerReadsAnEndedRecordsResult(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	w := outcomes.New(filepath.Join(dir, "outcomes"), func(string, ...any) {})
	w.Now = func() time.Time { return at }
	w.Enqueue(outcomes.Record{Ship: "scouted", Event: "ended", Fields: map[string]any{"signal": "KILL", "result": "failed"}}, nil)
	w.Enqueue(outcomes.Record{Ship: "plain", Event: "ended", Fields: map[string]any{"signal": "KILL"}}, nil)
	w.Close()

	r := newShipCardRunner(dir, func(string, chat.ShipCard) error { return nil }, nil, nil)
	got := r.records(at.Add(time.Minute))
	want := []chat.ShipRecord{
		{At: at, Ship: "scouted", Event: "ended", Result: "failed"},
		{At: at, Ship: "plain", Event: "ended"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("records = %+v, want %+v", got, want)
	}
}

const (
	wireHere  = "11111111111111111111111111111111"
	wireThere = "22222222222222222222222222222222"
)

// farRunner is a card runner that follows one paired station whose list and records the test sets.
type farRunner struct {
	*shipCardRunner
	t       *testing.T
	posted  chan string
	calls   chan string
	mu      sync.Mutex
	local   []ships.Ship
	far     []ships.Ship
	answers map[string]farAnswer
	partial bool // the station's list is not whole
	at      time.Time
}

type farAnswer struct {
	lines []string
	err   error
}

func newFarRunner(t *testing.T, home string) *farRunner {
	t.Helper()
	f := &farRunner{t: t, posted: make(chan string, 100), calls: make(chan string, 100), answers: map[string]farAnswer{},
		at: time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)}
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "home", Name: "Home"}}}
	f.shipCardRunner = newShipCardRunner(home, func(_ string, c chat.ShipCard) error {
		f.posted <- c.Ship + ":" + c.Result
		return nil
	}, func() []ships.Ship {
		f.mu.Lock()
		defer f.mu.Unlock()
		return slices.Clone(f.local)
	}, nil)
	f.now = func() time.Time {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.at
	}
	f.cards.LaunchingStation(&chat.Service{StationID: wireHere, Config: func() *config.Config { return cfg }, Home: t.TempDir()})
	f.follow(func() []chat.CrossedStation {
		f.mu.Lock()
		defer f.mu.Unlock()
		return []chat.CrossedStation{{ID: wireThere, Name: "Studio", Whole: !f.partial, Ships: slices.Clone(f.far)}}
	}, func(_ context.Context, station, ship string) ([]json.RawMessage, error) {
		f.mu.Lock()
		a, status := f.answers[ship], ""
		for _, s := range f.far {
			if s.Session == ship {
				status = s.Status
			}
		}
		f.mu.Unlock()
		f.calls <- ship + ":" + status
		var out []json.RawMessage
		for _, l := range a.lines {
			out = append(out, json.RawMessage(l))
		}
		return out, a.err
	})
	return f
}

func (f *farRunner) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// round is one fetch of the station's records and the pass that reads them.
func (f *farRunner) round(after time.Duration) {
	f.t.Helper()
	f.set(func() { f.at = f.at.Add(after) })
	f.fetch(f.t.Context())
	f.pass()
}

func (f *farRunner) cardsPosted() []string {
	var out []string
	for {
		select {
		case c := <-f.posted:
			out = append(out, c)
		default:
			slices.Sort(out)
			return out
		}
	}
}

func farShip(name, status string) ships.Ship {
	return ships.Ship{Session: name, Name: name, Fleet: "theirs", Status: status, FirstLaunched: "2026-11-17T10:00:00Z",
		LaunchingStation: wireHere, LaunchingFleet: "home", Station: wireThere}
}

func endedLine(ship string) string {
	return `{"ts":"2026-11-17T10:00:30Z","ship":"` + ship + `","event":"ended","exit_code":0,"signal":null}`
}

func TestACrossedShipWhoseRecordsWereNeverReadWaitsAlone(t *testing.T) {
	t.Parallel()
	f := newFarRunner(t, t.TempDir())
	f.round(0)
	f.answers["far-gull"] = farAnswer{err: errors.New("offline")}
	f.far = []ships.Ship{farShip("far-gull", ships.StatusMoored), farShip("far-tern", ships.StatusMoored)}
	f.round(time.Minute)
	if got := f.cardsPosted(); !slices.Equal(got, []string{"far-tern:moored"}) {
		t.Errorf("cards = %v, want far-tern's alone", got)
	}
	f.set(func() { f.answers["far-gull"] = farAnswer{} })
	f.round(time.Minute)
	if got := f.cardsPosted(); !slices.Equal(got, []string{"far-gull:moored"}) {
		t.Errorf("cards = %v, want far-gull's once its records are read", got)
	}
}

func TestAFailedReadOfRecordsKeepsTheLastAnswer(t *testing.T) {
	t.Parallel()
	f := newFarRunner(t, t.TempDir())
	f.round(0)
	f.far = []ships.Ship{farShip("far-gull", ships.StatusUnderway)}
	f.round(time.Minute)
	f.set(func() { f.far, f.answers["far-gull"] = nil, farAnswer{lines: []string{endedLine("far-gull")}} })
	f.fetch(t.Context()) // no pass yet: only the cache holds the answer
	f.set(func() { f.answers["far-gull"] = farAnswer{err: errors.New("offline")} })
	f.round(time.Second)
	f.round(time.Hour)
	if got := f.cardsPosted(); !slices.Equal(got, []string{"far-gull:sailed_off"}) {
		t.Errorf("cards = %v, want far-gull sailed off", got)
	}
}

func TestAFailedReadAfterAStatusChangeHoldsThatShipsCardAlone(t *testing.T) {
	t.Parallel()
	f := newFarRunner(t, t.TempDir())
	f.round(0)
	f.far = []ships.Ship{farShip("far-gull", ships.StatusUnderway), farShip("far-tern", ships.StatusUnderway)}
	f.round(time.Minute)
	f.set(func() {
		f.far = []ships.Ship{farShip("far-gull", ships.StatusMoored), farShip("far-tern", ships.StatusMoored)}
		f.answers["far-gull"] = farAnswer{err: errors.New("offline")}
	})
	f.round(time.Minute)
	f.round(time.Minute)
	if got := f.cardsPosted(); !slices.Equal(got, []string{"far-tern:moored"}) {
		t.Errorf("cards = %v, want far-tern's alone", got)
	}
	f.set(func() { f.answers["far-gull"] = farAnswer{} })
	f.round(time.Minute)
	if got := f.cardsPosted(); !slices.Equal(got, []string{"far-gull:moored"}) {
		t.Errorf("cards = %v, want far-gull's once its records are read", got)
	}
}

func TestRecordsReadBeforeAStatusChangeAreNotServedWhenTheShipReturnsToThatStatus(t *testing.T) {
	t.Parallel()
	f := newFarRunner(t, t.TempDir())
	f.round(0)
	f.far = []ships.Ship{farShip("far-gull", ships.StatusAnchored)}
	f.round(time.Minute)
	f.set(func() {
		f.far, f.answers["far-gull"] = []ships.Ship{farShip("far-gull", ships.StatusUnderway)}, farAnswer{err: errors.New("offline")}
	})
	f.round(time.Minute)
	f.set(func() { f.far = []ships.Ship{farShip("far-gull", ships.StatusAnchored)} })
	served := func() bool {
		_, ok := f.crossed()[0].Records["far-gull"]
		return ok
	}
	if served() {
		t.Error("the records of the first time the ship anchored are served for the second")
	}
	f.set(func() { f.answers["far-gull"] = farAnswer{} })
	f.round(time.Minute)
	if !served() {
		t.Error("no records are served after a good read")
	}
}

func TestAReusedNameIsNotReadByItsEarlierShipsRecords(t *testing.T) {
	t.Parallel()
	f := newFarRunner(t, t.TempDir())
	f.round(0)
	f.far = []ships.Ship{farShip("far-gull", ships.StatusMoored)}
	f.round(time.Minute)
	f.cardsPosted()
	next := farShip("far-gull", ships.StatusMoored)
	next.FirstLaunched = "2026-11-17T12:00:00Z"
	f.set(func() { f.far, f.answers["far-gull"] = []ships.Ship{next}, farAnswer{err: errors.New("offline")} })
	f.round(2 * time.Hour)
	if got := f.cardsPosted(); len(got) != 0 {
		t.Errorf("cards = %v, want none until the new ship's records are read", got)
	}
}

func TestACrossedShipThatAnchoredOrWasLostStillGetsItsLaterCards(t *testing.T) {
	t.Parallel()
	for _, trouble := range []string{ships.StatusAnchored, ships.StatusLost} {
		t.Run(trouble, func(t *testing.T) {
			t.Parallel()
			f := newFarRunner(t, t.TempDir())
			f.round(0)
			step := func(status string, want ...string) {
				t.Helper()
				f.set(func() { f.far = []ships.Ship{farShip("far-gull", status)} })
				f.round(time.Minute)
				if got := f.cardsPosted(); !slices.Equal(got, want) {
					t.Errorf("%s: cards = %v, want %v", status, got, want)
				}
			}
			step(ships.StatusUnderway)
			step(trouble, "far-gull:"+trouble)
			step(ships.StatusUnderway)
			step(ships.StatusMoored, "far-gull:moored")
			f.set(func() {
				f.far = nil
				f.answers["far-gull"] = farAnswer{lines: []string{`{"ts":"2026-11-17T10:00:45Z","ship":"far-gull","event":"unmoored","reason":"merged"}`}}
			})
			f.round(time.Minute)
			f.round(time.Hour)
			if got := f.cardsPosted(); !slices.Equal(got, []string{"far-gull:sailed_off"}) {
				t.Errorf("cards after the merge = %v, want far-gull sailed off", got)
			}
		})
	}
}

func TestACrossedShipThatLeftTheListWhileLostStillPostsItsEnd(t *testing.T) {
	t.Parallel()
	f := newFarRunner(t, t.TempDir())
	f.round(0)
	f.far = []ships.Ship{farShip("far-gull", ships.StatusUnderway)}
	f.round(time.Minute)
	f.set(func() { f.far = []ships.Ship{farShip("far-gull", ships.StatusLost)} })
	f.round(time.Minute)
	f.set(func() { f.far = nil })
	f.round(time.Minute)
	f.set(func() { f.answers["far-gull"] = farAnswer{lines: []string{endedLine("far-gull")}} })
	f.round(time.Minute)
	f.round(time.Hour)
	if got := f.cardsPosted(); !slices.Equal(got, []string{"far-gull:lost", "far-gull:sailed_off"}) {
		t.Errorf("cards = %v, want far-gull lost and then sailed off", got)
	}
}

func TestARecordNamingAnotherShipIsDropped(t *testing.T) {
	t.Parallel()
	f := newFarRunner(t, t.TempDir())
	f.round(0)
	f.far = []ships.Ship{farShip("far-gull", ships.StatusUnderway), farShip("far-skua", ships.StatusUnderway), farShip("far-tern", ships.StatusUnderway)}
	f.round(time.Minute)
	f.set(func() {
		f.far = nil
		f.answers["far-gull"] = farAnswer{lines: []string{endedLine("far-tern")}}
		f.answers["far-skua"] = farAnswer{lines: []string{endedLine("far-skua")}}
	})
	f.round(time.Second)
	f.round(time.Hour)
	if got := f.cardsPosted(); !slices.Equal(got, []string{"far-skua:sailed_off"}) {
		t.Errorf("cards = %v, want far-skua's alone", got)
	}
}

// wireWait reads the next value; the deadline only ends a run in which it never comes.
func wireWait[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatalf("no %s", what)
		panic("unreachable")
	}
}

func TestAStationThatNeverAnswersDoesNotDelayALocalShipsCard(t *testing.T) {
	t.Parallel()
	f := newFarRunner(t, t.TempDir())
	entered := make(chan string, 100)
	f.follow(func() []chat.CrossedStation {
		return []chat.CrossedStation{{ID: wireThere, Name: "Studio", Whole: true, Ships: []ships.Ship{farShip("far-gull", ships.StatusUnderway)}}}
	}, func(ctx context.Context, _, ship string) ([]json.RawMessage, error) {
		entered <- ship
		<-ctx.Done()
		return nil, ctx.Err()
	})
	own := ships.Ship{Session: "calm-otter", Fleet: "home", Status: ships.StatusUnderway, FirstLaunched: "2026-11-17T10:00:00Z"}
	f.local = []ships.Ship{own}
	f.pass()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); f.Run(ctx) }()
	defer func() { cancel(); <-done }()

	wireWait(t, entered, "read of the station's records")
	f.set(func() { own.Status = ships.StatusMoored; f.local = []ships.Ship{own} })
	f.Changed()
	if got := wireWait(t, f.posted, "card for the local ship"); got != "calm-otter:moored" {
		t.Errorf("card = %q, want calm-otter:moored", got)
	}
}

func TestRecordsAreReadAgainOnAStationsChangeAndEveryThirtySeconds(t *testing.T) {
	t.Parallel()
	f := newFarRunner(t, t.TempDir())
	asked, fire := make(chan time.Duration, 100), make(chan time.Time)
	f.after = func(d time.Duration) <-chan time.Time {
		asked <- d
		return fire
	}
	f.far = []ships.Ship{farShip("far-gull", ships.StatusUnderway)}
	f.pass() // so the read the first pass asks for is queued before the loop starts
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); f.Run(ctx) }()
	defer func() { cancel(); <-done }()

	readFor := func(want, what string) {
		t.Helper()
		for wireWait(t, f.calls, what) != want {
		}
	}
	readFor("far-gull:"+ships.StatusUnderway, "first read of the records")
	if d := wireWait(t, asked, "wait between reads"); d != 30*time.Second {
		t.Errorf("reads are %v apart, want 30s", d)
	}
	// The second wait begins only once the queued read is done, so no earlier read is left to see the change.
	wireWait(t, asked, "end of the read the first pass asked for")
	for len(f.calls) > 0 {
		<-f.calls
	}
	f.set(func() { f.far = []ships.Ship{farShip("far-gull", ships.StatusAnchored)} })
	f.Changed()
	readFor("far-gull:"+ships.StatusAnchored, "read after the ship's status changed")
	for len(f.calls) > 0 {
		<-f.calls
	}
	ctx30, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	select {
	case fire <- time.Time{}:
	case <-ctx30.Done():
		t.Fatal("the runner is not waiting for its next read")
	}
	wireWait(t, f.calls, "read when thirty seconds passed")
}

func TestAShipThatEndedWhileItsStationWasOutOfSightIsStillCardedOnce(t *testing.T) {
	t.Parallel()
	for name, gap := range map[string]func(t *testing.T, home string, f *farRunner) *farRunner{
		"this station restarted": func(t *testing.T, home string, _ *farRunner) *farRunner {
			return newFarRunner(t, home)
		},
		"the station's list was not whole": func(_ *testing.T, _ string, f *farRunner) *farRunner {
			f.set(func() { f.partial, f.far = true, nil })
			f.round(time.Minute)
			f.set(func() { f.partial = false })
			return f
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			f := newFarRunner(t, home)
			f.round(0)
			f.far = []ships.Ship{farShip("far-gull", ships.StatusUnderway)}
			f.round(time.Minute)
			f = gap(t, home, f)
			f.set(func() { f.far, f.answers["far-gull"] = nil, farAnswer{lines: []string{endedLine("far-gull")}} })
			f.round(time.Minute)
			f.round(time.Hour)
			f.round(time.Hour)
			if got := f.cardsPosted(); !slices.Equal(got, []string{"far-gull:sailed_off"}) {
				t.Errorf("cards = %v, want far-gull sailed off, once", got)
			}
		})
	}
}

// A crossed ship's live report is on its own station; a local ship may have the same session here.
func TestACrossedShipsReportTurnNeverTakesThisStationsLiveReport(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ station, want string }{
		"a local ship":   {"", "done"},
		"a crossed ship": {wireThere, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := "never queued"
			hook := shipReportHook(func(_ string, _ chat.ShipCard, result string) error {
				got = result
				return nil
			}, func(string) string { return "done" })
			if err := hook("home", chat.ShipCard{Ship: "calm-otter", Station: tc.station}); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("report result = %q, want %q", got, tc.want)
			}
		})
	}
}
