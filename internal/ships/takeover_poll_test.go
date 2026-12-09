package ships

// A moored ship gives way to a later ship on another station, and no round starts until stations settle.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/server"
)

const (
	firstEarly = "2026-12-01T10:00:00Z"
	firstLate  = "2026-12-02T10:00:00Z"
	hostWait   = "Waiting for Admiral's terminal host"
)

// peerStation is the paired station Studio Mac as the relay shows it: its ships, whether it has listed, whether it is offline.
type peerStation struct {
	mu      sync.Mutex
	ships   []map[string]any
	listed  bool
	offline bool
}

func (p *peerStation) set(listed, offline bool, ships ...map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.listed, p.offline, p.ships = listed, offline, ships
}

func (p *peerStation) raw() []json.RawMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []json.RawMessage
	for _, sh := range p.ships {
		b, _ := json.Marshal(sh)
		out = append(out, b)
	}
	return out
}

func (p *peerStation) wire(s *Service) {
	s.StationShips = p.raw
	s.StationListing = func(string) ([]json.RawMessage, bool) {
		p.mu.Lock()
		listed := p.listed
		p.mu.Unlock()
		return p.raw(), listed
	}
	s.StationOffline = func() map[string]server.OfflineStation {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.offline {
			return map[string]server.OfflineStation{thereID: {Reason: "disconnected"}}
		}
		return nil
	}
	s.PairedStations = func() map[string]string { return map[string]string{thereID: "Studio Mac"} }
}

// settledPeer is a station that has listed the given ships.
func settledPeer(f *mooredFixture, ships ...map[string]any) *peerStation {
	p := &peerStation{}
	p.wire(f.s)
	p.set(true, false, ships...)
	return p
}

func peerShip(name, first string, prs ...string) map[string]any {
	var carried []map[string]any
	for _, u := range prs {
		carried = append(carried, map[string]any{"url": u})
	}
	return map[string]any{"name": name, "session": strings.ToLower(name), "fleet": "work", "status": StatusMoored,
		"first_launched": first, "launched": first, "prs": carried, "station": thereID}
}

// moorStamped moors a ship that can be woken, first launched at stamp.
func (f *mooredFixture) moorStamped(t *testing.T, name, stamp string, prs ...string) string {
	t.Helper()
	session := strings.ToLower(name)
	rec := moor.Record{Name: name, Session: session, Fleet: "work", Harness: "claude", Checkout: "/src/widgets", PRs: prs,
		Resume: resumeText, Launched: stamp, FirstLaunched: stamp, MooredAt: time.Now().Add(-30 * time.Minute).UTC().Truncate(time.Second)}
	if err := moor.Write(f.home, rec); err != nil {
		t.Fatal(err)
	}
	return session
}

// notices are the bodies of the Inbox notices Admiral wrote on this station.
func (f *mooredFixture) notices(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(f.home, "inbox", "_admiral", "notice-*.json"))
	var out []string
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var n struct {
			Notice struct {
				Body string `json:"body"`
			} `json:"notice"`
		}
		if err := json.Unmarshal(b, &n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n.Notice.Body)
	}
	return out
}

func recordPRs(t *testing.T, f *mooredFixture) []string {
	t.Helper()
	recs := f.records(t)
	if len(recs) != 1 {
		t.Fatalf("moored records = %+v, want one", recs)
	}
	return recs[0].PRs
}

func TestAMooredShipDropsAPRALaterShipOnAnotherStationCarries(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{}
	g.set(prSeven, reviewed())
	g.set(prNine, moor.Status{State: "OPEN"})
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	settledPeer(f, peerShip("Dory", firstLate, prSeven))
	f.moorStamped(t, "Nelson", firstEarly, prSeven, prNine)

	f.s.PollMoored(context.Background())

	if got := recordPRs(t, f); !slices.Equal(got, []string{prNine}) {
		t.Errorf("moored PRs = %v, want only %s", got, prNine)
	}
	if sh, _ := f.ship(t, "Nelson"); sh.Waiting != "" {
		t.Errorf("waiting = %q, want no round for the review on the PR Dory took", sh.Waiting)
	}
	notes := f.notices(t)
	if len(notes) != 1 || !strings.Contains(notes[0], "Dory") || !strings.Contains(notes[0], "Studio Mac") || !strings.Contains(notes[0], prSeven) {
		t.Errorf("notices = %q, want one naming Dory, Studio Mac and %s", notes, prSeven)
	}
}

func TestAMooredShipWithOnlyTheTakenPRSailsOffAsTakenOver(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{}
	g.set(prSeven, reviewed())
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	settledPeer(f, peerShip("Dory", firstLate, prSeven))
	session := f.moorStamped(t, "Nelson", firstEarly, prSeven)

	f.s.PollMoored(context.Background())

	if recs := f.records(t); len(recs) != 0 {
		t.Errorf("moored records = %+v, want the ship sailed off", recs)
	}
	ev := f.events(t, session, "unmoored")
	if len(ev) != 1 || ev[0]["reason"] != "taken_over" {
		t.Errorf("unmoored events = %v, want one with reason taken_over", ev)
	}
	if notes := f.notices(t); len(notes) != 1 {
		t.Errorf("notices = %q, want one", notes)
	}
}

func TestTheDropNeedsNoGitHubClient(t *testing.T) {
	t.Parallel()
	for name, wire := range map[string]func(*mooredFixture){
		"no client for the fleet": func(*mooredFixture) {},
		"no client factory":       func(f *mooredFixture) { f.s.GitHub = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := mooredService(t, nil)
			wire(f)
			settledPeer(f, peerShip("Dory", firstLate, prSeven))
			session := f.moorStamped(t, "Nelson", firstEarly, prSeven)

			f.s.PollMoored(context.Background())

			if ev := f.events(t, session, "unmoored"); len(ev) != 1 || ev[0]["reason"] != "taken_over" {
				t.Errorf("unmoored events = %v, want one with reason taken_over", ev)
			}
		})
	}
}

func TestTheNoticeEscapesMarkdownInAPeersNames(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{}
	g.set(prSeven, moor.Status{State: "OPEN"})
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	const shipName, station = "Dory*_[x]`<b>", "Studio*_[Mac]"
	p := settledPeer(f, peerShip(shipName, firstLate, prSeven))
	f.s.PairedStations = func() map[string]string { return map[string]string{thereID: station} }
	p.ships[0]["session"] = "dory"
	f.moorStamped(t, "Nelson", firstEarly, prSeven)

	f.s.PollMoored(context.Background())

	notes := f.notices(t)
	if len(notes) != 1 {
		t.Fatalf("notices = %q, want one", notes)
	}
	body := notes[0]
	for i, c := range body {
		if strings.ContainsRune("*_[]`<>", c) && (i == 0 || body[i-1] != '\\') {
			t.Errorf("notice %q has an unescaped %q at %d: a peer's name must not render as markdown", body, c, i)
		}
	}
}

func TestNoRoundStartsWhileAPairedStationIsUnsettled(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{}
	g.set(prSeven, reviewed())
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	p := &peerStation{}
	p.wire(f.s)
	p.set(false, false) // paired, not yet listed on this connection, not offline
	f.moorStamped(t, "Nelson", firstEarly, prSeven)

	f.s.PollMoored(context.Background())

	sh, _ := f.ship(t, "Nelson")
	if sh.Waiting != "" {
		t.Errorf("waiting = %q while a station is unsettled, want no round tried", sh.Waiting)
	}
	if sh.PolledAt == "" || len(sh.PRs) != 1 || sh.PRs[0].Review == "" && sh.PRs[0].State != "OPEN" {
		t.Errorf("ship = %+v, want its PR state still polled and stored during the hold", sh)
	}

	p.set(true, false)
	f.s.PollMoored(context.Background())
	if sh, _ := f.ship(t, "Nelson"); sh.Waiting != hostWait {
		t.Errorf("waiting = %q once the station listed, want the round tried (%q)", sh.Waiting, hostWait)
	}
}

func TestAnOfflineStationDoesNotHoldRounds(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{}
	g.set(prSeven, reviewed())
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	p := &peerStation{}
	p.wire(f.s)
	p.set(false, true)
	f.moorStamped(t, "Nelson", firstEarly, prSeven)

	f.s.PollMoored(context.Background())

	if sh, _ := f.ship(t, "Nelson"); sh.Waiting != hostWait {
		t.Errorf("waiting = %q with the station counted offline, want the round tried (%q)", sh.Waiting, hostWait)
	}
}

// kicked says whether a poll was asked for since the last call.
func kicked(f *mooredFixture) bool {
	select {
	case <-f.s.kickChan():
		return true
	default:
		return false
	}
}

func TestTheMooredPollIsKickedWhenAStationSettlesOrPeerPRsChange(t *testing.T) {
	t.Parallel()
	f := mooredService(t, map[string]*pollGitHub{"work": {}})
	p := &peerStation{}
	p.wire(f.s)
	p.set(false, false)
	f.s.StationShipsChanged()
	kicked(f)

	f.s.StationShipsChanged()
	if kicked(f) {
		t.Error("an identical list kicked the poll: two stations would poll each other in a loop")
	}
	p.set(true, false)
	f.s.StationShipsChanged()
	if !kicked(f) {
		t.Error("a station turning settled did not kick the poll")
	}
	f.s.StationShipsChanged()
	if kicked(f) {
		t.Error("the same settled list again kicked the poll")
	}
	p.set(true, false, peerShip("Dory", firstLate, prSeven))
	f.s.StationShipsChanged()
	if !kicked(f) {
		t.Error("a new PR in a peer's list did not kick the poll")
	}
	f.s.StationShipsChanged()
	if kicked(f) {
		t.Error("the same PRs again kicked the poll")
	}
	p.set(true, false)
	f.s.StationShipsChanged()
	if !kicked(f) {
		t.Error("a peer's PR leaving its list did not kick the poll")
	}
}

func TestAStationGoingOfflineSettlesAndKicksThePoll(t *testing.T) {
	t.Parallel()
	f := mooredService(t, map[string]*pollGitHub{"work": {}})
	p := &peerStation{}
	p.wire(f.s)
	p.set(false, false)
	f.s.StationShipsChanged()
	kicked(f)

	p.set(false, true)
	f.s.StationShipsChanged()
	if !kicked(f) {
		t.Error("a station counted offline did not kick the poll")
	}
}
