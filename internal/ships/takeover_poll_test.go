package ships

// A moored ship gives way to a later ship on another station, and no round starts until stations settle.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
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
	since   time.Time // when it last had no list, once wired with window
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

// window wires the relay's unlisted-since and outage window, which cap how long an unlisted station holds a round.
func (p *peerStation) window(s *Service, d time.Duration) {
	s.OfflineWindow = func() time.Duration { return d }
	s.StationUnlisted = func(string) (time.Time, bool) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.since, !p.listed
	}
}

// unlistedFor says the station last had a list d ago.
func (p *peerStation) unlistedFor(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.since = time.Now().Add(-d)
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

type takeoverNotice struct{ Title, Body string }

// written are the Inbox notices Admiral wrote on this station, ordered by body.
func (f *mooredFixture) written(t *testing.T) []takeoverNotice {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(f.home, "inbox", "_admiral", "notice-*.json"))
	var out []takeoverNotice
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var n struct {
			Title  string `json:"title"`
			Notice struct {
				Body string `json:"body"`
			} `json:"notice"`
		}
		if err := json.Unmarshal(b, &n); err != nil {
			t.Fatal(err)
		}
		out = append(out, takeoverNotice{n.Title, n.Notice.Body})
	}
	slices.SortFunc(out, func(a, b takeoverNotice) int { return strings.Compare(a.Body, b.Body) })
	return out
}

// notices are the bodies of those notices.
func (f *mooredFixture) notices(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, n := range f.written(t) {
		out = append(out, n.Body)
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
	want := []takeoverNotice{{"A ship took over a pull request",
		"Nelson let go of " + prSeven + " because Dory on Studio Mac carries it now."}}
	if notes := f.written(t); !slices.Equal(notes, want) {
		t.Errorf("notices = %q, want %q", notes, want)
	}
}

func TestATakeoverLeavesOneNoticeForEachShipThatTookPRs(t *testing.T) {
	t.Parallel()
	const otherID = "33333333333333333333333333333333"
	// one and several are the notices for one PR and for more, from the moored ship Nelson.
	one := func(ship, station, pr string) takeoverNotice {
		return takeoverNotice{"A ship took over a pull request",
			"Nelson let go of " + pr + " because " + ship + " on " + station + " carries it now."}
	}
	several := func(ship, station string, prs ...string) takeoverNotice {
		return takeoverNotice{"A ship took over several pull requests",
			"Nelson let go of these pull requests because " + ship + " on " + station + " carries them now:\n\n- " +
				strings.Join(prs, "\n- ")}
	}
	at := func(sh map[string]any, session, station string) map[string]any {
		sh["session"], sh["station"] = session, station
		return sh
	}
	a, b, c, d := layerURL(11), layerURL(12), layerURL(13), layerURL(14)
	for name, tc := range map[string]struct {
		peers  []map[string]any
		moored []string
		want   []takeoverNotice
	}{
		"one ship takes three, listed in the moored record's order": {
			peers:  []map[string]any{peerShip("Dory", firstLate, c, a, b)},
			moored: []string{a, b, c},
			want:   []takeoverNotice{several("Dory", "Studio Mac", a, b, c)},
		},
		"two ships share three": {
			peers:  []map[string]any{peerShip("Dory", firstLate, a, c), peerShip("Marlin", firstLate, b)},
			moored: []string{a, b, c},
			want:   []takeoverNotice{several("Dory", "Studio Mac", a, c), one("Marlin", "Studio Mac", b)},
		},
		"two ships of one name on one station": {
			peers:  []map[string]any{peerShip("Dory", firstLate, a, b), at(peerShip("Dory", firstLate, c, d), "dory-2", thereID)},
			moored: []string{a, b, c, d},
			want:   []takeoverNotice{several("Dory", "Studio Mac", a, b), several("Dory", "Studio Mac", c, d)},
		},
		"one session name on two stations": {
			peers:  []map[string]any{peerShip("Dory", firstLate, a, b), at(peerShip("Dory", firstLate, c, d), "dory", otherID)},
			moored: []string{a, b, c, d},
			want:   []takeoverNotice{several("Dory", "Galley Mac", c, d), several("Dory", "Studio Mac", a, b)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := mooredService(t, nil)
			settledPeer(f, tc.peers...)
			f.s.PairedStations = func() map[string]string {
				return map[string]string{thereID: "Studio Mac", otherID: "Galley Mac"}
			}
			f.moorStamped(t, "Nelson", firstEarly, tc.moored...)

			f.s.PollMoored(context.Background())

			slices.SortFunc(tc.want, func(x, y takeoverNotice) int { return strings.Compare(x.Body, y.Body) })
			if notes := f.written(t); !slices.Equal(notes, tc.want) {
				t.Errorf("notices = %q, want %q", notes, tc.want)
			}
		})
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
	const shipName, station = "Dory*_[x]`<b>\nURGENT", "Studio*_[Mac]\n- more"
	for name, tc := range map[string]struct {
		prs   []string
		lines int
	}{
		"one PR":      {prs: []string{prSeven}, lines: 1},
		"several PRs": {prs: []string{prSeven, prNine}, lines: 4},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := mooredService(t, nil)
			p := settledPeer(f, peerShip(shipName, firstLate, tc.prs...))
			f.s.PairedStations = func() map[string]string { return map[string]string{thereID: station} }
			p.ships[0]["session"] = "dory"
			f.moorStamped(t, "Nelson", firstEarly, tc.prs...)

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
			if got := len(strings.Split(strings.TrimRight(body, "\n"), "\n")); got != tc.lines {
				t.Errorf("notice %q has %d lines, want %d: a peer's name must not add one", body, got, tc.lines)
			}
		})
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

// holdARound moors a ship whose review is due and polls once with p unsettled, so the poll holds its round.
func holdARound(t *testing.T, f *mooredFixture, g *pollGitHub, p *peerStation) {
	t.Helper()
	g.set(prSeven, reviewed())
	f.moorStamped(t, "Nelson", firstEarly, prSeven)
	p.set(false, false)
	f.s.PollMoored(context.Background())
	if sh, _ := f.ship(t, "Nelson"); sh.Waiting != "" {
		t.Fatalf("waiting = %q, want the round held", sh.Waiting)
	}
}

func TestTheMooredPollIsKickedWhenPeerPRsChange(t *testing.T) {
	t.Parallel()
	f := mooredService(t, map[string]*pollGitHub{"work": {}})
	p := &peerStation{}
	p.wire(f.s)
	p.set(true, false)
	f.s.StationShipsChanged()
	kicked(f)

	f.s.StationShipsChanged()
	if kicked(f) {
		t.Error("an identical list kicked the poll: two stations would poll each other in a loop")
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

// The relay unlists a station on a disconnect without telling anyone, and calls back only when it lists again or goes offline.
func TestAHeldRoundIsKickedWhenTheStationListsAgainWithTheSameShips(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{}
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	p := &peerStation{}
	p.wire(f.s)
	p.set(true, false)
	f.s.StationShipsChanged()
	kicked(f)

	holdARound(t, f, g, p) // the station went unlisted with no callback, and a round came due

	p.set(true, false) // the same ships, listed again
	f.s.StationShipsChanged()
	if !kicked(f) {
		t.Error("a station listing the same ships again did not kick the poll that held a round for it")
	}
	f.s.StationShipsChanged()
	if kicked(f) {
		t.Error("the same list again kicked the poll")
	}
}

func TestARelistWithNoHeldRoundKicksNothing(t *testing.T) {
	t.Parallel()
	f := mooredService(t, map[string]*pollGitHub{"work": {}})
	p := &peerStation{}
	p.wire(f.s)
	p.set(true, false)
	f.s.StationShipsChanged()
	kicked(f)

	p.set(false, false)
	p.set(true, false)
	f.s.StationShipsChanged()
	if kicked(f) {
		t.Error("a relist with nothing held kicked the poll")
	}
}

func TestAStationGoingOfflineKicksTheHeldRound(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{}
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	p := &peerStation{}
	p.wire(f.s)
	p.set(true, false)
	f.s.StationShipsChanged()
	kicked(f)
	holdARound(t, f, g, p)

	p.set(false, true)
	f.s.StationShipsChanged()
	if !kicked(f) {
		t.Error("a station counted offline did not kick the poll that held a round for it")
	}
	f.s.PollMoored(context.Background())
	if sh, _ := f.ship(t, "Nelson"); sh.Waiting != hostWait {
		t.Errorf("waiting = %q after the kick, want the round tried (%q)", sh.Waiting, hostWait)
	}
}

// logBuf is a log a poll can write while a test reads it.
type logBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestAStationUnlistedForAnOutageWindowStopsHoldingRounds(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{}
	g.set(prSeven, reviewed())
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	log := &logBuf{}
	f.s.Log = log
	p := &peerStation{}
	p.wire(f.s)
	p.set(false, false) // not offline: it still answers the version probe
	p.window(f.s, 30*time.Second)
	f.moorStamped(t, "Nelson", firstEarly, prSeven)

	p.unlistedFor(10 * time.Second)
	f.s.PollMoored(context.Background())
	if sh, _ := f.ship(t, "Nelson"); sh.Waiting != "" {
		t.Errorf("waiting = %q within the window, want the round held", sh.Waiting)
	}
	if got := log.String(); strings.Count(got, "Studio Mac") != 1 {
		t.Errorf("log = %q, want one line for the held round naming Studio Mac", got)
	}

	p.unlistedFor(31 * time.Second)
	f.s.PollMoored(context.Background())
	if sh, _ := f.ship(t, "Nelson"); sh.Waiting != hostWait {
		t.Errorf("waiting = %q past the window, want the round tried (%q)", sh.Waiting, hostWait)
	}
}

func TestARoundIsDecidedOnTheGroupAsThePollFirstReadIt(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{block: make(chan struct{})}
	g.set(prSeven, reviewed())
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	p := &peerStation{}
	p.wire(f.s)
	p.set(false, false) // just reconnected, and its old list does not carry the PR
	f.moorStamped(t, "Nelson", firstEarly, prSeven)

	done := make(chan struct{})
	go func() {
		f.s.PollMoored(context.Background())
		close(done)
	}()
	for {
		g.mu.Lock()
		n := len(g.calls)
		g.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	p.set(true, false, peerShip("Dory", firstLate, prSeven)) // it lists a later ship carrying the PR while GitHub is asked
	close(g.block)
	<-done

	if sh, _ := f.ship(t, "Nelson"); sh.Waiting != "" {
		t.Errorf("waiting = %q, want no round on a PR a later ship took while the poll ran", sh.Waiting)
	}
}

func TestAPeerShipThatOnlyReviewsAPRTakesNothing(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{}
	g.set(prSeven, moor.Status{State: "OPEN"})
	g.set(prNine, moor.Status{State: "OPEN"})
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	rev := peerShip("Dory", firstLate, prSeven)
	rev["prs"] = []map[string]any{{"url": prSeven, "reviewing": true}, {"url": prNine}}
	rev["url"] = prSeven // a review ship is launched on the PR it reviews
	settledPeer(f, rev)
	f.moorStamped(t, "Nelson", firstEarly, prSeven, prNine)

	f.s.PollMoored(context.Background())

	if got := recordPRs(t, f); !slices.Equal(got, []string{prSeven}) {
		t.Errorf("moored PRs = %v, want only %s kept: Dory reviews it and carries %s", got, prSeven, prNine)
	}
}

func TestAPartialDropIsBroadcastWithNoGitHubClient(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	f.s.GitHub = nil
	var changes int
	f.s.OnChange = func() { changes++ }
	settledPeer(f, peerShip("Dory", firstLate, prSeven))
	f.moorStamped(t, "Nelson", firstEarly, prSeven, prNine)

	f.s.PollMoored(context.Background())

	if got := recordPRs(t, f); !slices.Equal(got, []string{prNine}) {
		t.Fatalf("moored PRs = %v, want only %s", got, prNine)
	}
	if changes == 0 {
		t.Error("a partial drop sent no ships message, so this station's UI and its peers keep the dropped PR")
	}
}

func TestTheFullDropIsDecidedOnTheRecordAsItStandsNow(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	f.moorStamped(t, "Nelson", firstEarly, prSeven)
	f.s.mooredMu.Lock()
	f.s.loadMoored()
	f.s.mooredMu.Unlock()

	if _, empty, ok := f.s.rewriteWithout("nelson", []string{prNine}); empty || !ok {
		t.Errorf("a drop of a PR the record lacks: empty %v, ok %v, want a plain rewrite", empty, ok)
	}
	// the caller's copy of the record had two PRs; the cache has one now
	if _, empty, _ := f.s.rewriteWithout("nelson", []string{prSeven}); !empty {
		t.Error("a drop that leaves the fresh record with no PRs was not reported empty")
	}
	if got := recordPRs(t, f); !slices.Equal(got, []string{prSeven}) {
		t.Errorf("moored PRs = %v, want the record left for the caller to end", got)
	}
}

func TestMdEscapeNeutralizesEveryASCIIPunctuationAndLineBreak(t *testing.T) {
	t.Parallel()
	const punct = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"
	var want strings.Builder
	for _, c := range punct {
		want.WriteString("\\" + string(c))
	}
	if got := mdEscape(punct); got != want.String() {
		t.Errorf("mdEscape(punctuation) = %q, want each mark escaped: %q", got, want.String())
	}
	if got := mdEscape("http://localhost:4317/x"); strings.Contains(got, "http:") || strings.Contains(got, "//l") {
		t.Errorf("mdEscape of a dotless schema URL = %q, which still linkifies", got)
	}
	if got := mdEscape("a\r\nb\nc\u2028d\u2029e\u0085f"); got != "a  b c d e f" {
		t.Errorf("mdEscape of line breaks = %q, want each a space", got)
	}
}

func TestTheNoticeHasNoPunctuationRightAfterThePRURL(t *testing.T) {
	t.Parallel()
	g := &pollGitHub{}
	g.set(prSeven, moor.Status{State: "OPEN"})
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	settledPeer(f, peerShip("Dory\nURGENT", firstLate, prSeven))
	f.moorStamped(t, "Nelson", firstEarly, prSeven)

	f.s.PollMoored(context.Background())

	notes := f.notices(t)
	if len(notes) != 1 {
		t.Fatalf("notices = %q, want one", notes)
	}
	i := strings.Index(notes[0], prSeven)
	if i < 0 || i+len(prSeven) >= len(notes[0]) || notes[0][i+len(prSeven)] != ' ' {
		t.Errorf("notice %q, want the PR URL followed by a space: a colon would join its link", notes[0])
	}
	if strings.ContainsAny(notes[0], "\n\r") {
		t.Errorf("notice %q has a line break from a peer's ship name", notes[0])
	}
}

// sentLaunch launches a ship on wakePR with anyway, as station sent it or, with none, as made here.
func (r *wakeRig) sentLaunch(t *testing.T, station string) (name, session string) {
	t.Helper()
	body := `{"fleet":"work","harness":"claude","model":"opus","skill":{"kind":"none"},"dir":"` + r.checkout + `","anyway":true,` +
		`"source":"gh","order_id":"o9","order":{"text":"review it","title":"Review","url":"` + wakePR + `","view":"v"}}`
	rec := stationPost(r.s, station, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("launch = %d %s, want 201", rec.Code, rec.Body)
	}
	var got struct {
		Ship struct{ Name, Session string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if err := r.s.Host.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	return got.Ship.Name, got.Ship.Session
}

// mooredCarrying leaves Saltpaw moored and older than any ship launched now.
func (r *wakeRig) mooredCarrying(t *testing.T, prs ...string) {
	t.Helper()
	r.moored(t, 0)
	rec := moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "work", Harness: "claude", Checkout: r.checkout, PRs: prs,
		Launched: firstEarly, FirstLaunched: firstEarly, Resume: resumeText, MooredAt: time.Now().Add(-time.Hour).UTC().Truncate(time.Second)}
	if err := moor.Write(r.home, rec); err != nil {
		t.Fatal(err)
	}
}

// exitAndMoorSent ends the harness and moors that ship, so the mark of who sent it has to outlive the session.
func (r *wakeRig) exitAndMoorSent(t *testing.T, session string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.rec, "exit"), []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	var dead sessionhost.Session
	waitUntil(t, "the pane to die", func() bool {
		_ = r.s.Host.Sync(context.Background())
		for _, sess := range r.s.sessions() {
			if sess.Name == session && sess.PaneDead {
				dead = sess
				return true
			}
		}
		return false
	})
	if !r.s.moor(context.Background(), dead, []string{wakePR}) {
		t.Fatal("moor reported no record")
	}
}

func TestAMooredShipGivesItsPRToAShipAPairedStationSentHere(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		station  string
		moorNew  bool
		unpaired bool
		taken    bool
	}{
		"still under way":          {station: thereID, taken: true},
		"moored since":             {station: thereID, moorNew: true, taken: true},
		"its station unpaired":     {station: thereID, unpaired: true},
		"a ship launched here too": {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			r.s.Orders, r.s.StationOf = urlOrder{url: wakePR}, testStationOf
			r.s.StationName = func() string { return "Bosun Mac" }
			r.mooredCarrying(t, wakePR, layerURL(9))
			ship, session := r.sentLaunch(t, tc.station)
			if tc.moorNew {
				r.exitAndMoorSent(t, session)
			}
			if tc.unpaired {
				if err := r.s.ClearLaunchingFleet(thereID); err != nil {
					t.Fatal(err)
				}
			}

			r.s.PollMoored(context.Background())

			want := []string{wakePR, layerURL(9)}
			if tc.taken {
				want = []string{layerURL(9)}
			}
			f := &mooredFixture{s: r.s, home: r.home}
			moored, err := moor.List(r.home)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(moored, func(m moor.Record) bool { return m.Session == "saltpaw" }) {
				t.Errorf("moored records = %+v, want Saltpaw still moored", moored)
			}
			for _, m := range moored {
				if m.Session == "saltpaw" && !slices.Equal(m.PRs, want) {
					t.Errorf("Saltpaw's PRs = %v, want %v", m.PRs, want)
				}
				if m.Session == session && !slices.Equal(m.PRs, []string{wakePR}) {
					t.Errorf("the new ship's PRs = %v, want it to keep %s", m.PRs, wakePR)
				}
			}
			notes := f.notices(t)
			if !tc.taken {
				if len(notes) != 0 {
					t.Errorf("notices = %q, want none", notes)
				}
				return
			}
			if len(notes) != 1 || !strings.Contains(notes[0], ship) || !strings.Contains(notes[0], "Bosun Mac") || !strings.Contains(notes[0], wakePR) {
				t.Errorf("notices = %q, want one naming %s, Bosun Mac and %s", notes, ship, wakePR)
			}
		})
	}
}

func TestAMooredShipWithOnlyThePRSentElsewhereHereSailsOff(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.s.Orders, r.s.StationOf = urlOrder{url: wakePR}, testStationOf
	r.s.StationName = func() string { return "Bosun Mac" }
	r.mooredCarrying(t, wakePR)
	r.sentLaunch(t, thereID)

	r.s.PollMoored(context.Background())

	f := &mooredFixture{s: r.s, home: r.home}
	if ev := f.events(t, "saltpaw", "unmoored"); len(ev) != 1 || ev[0]["reason"] != "taken_over" {
		t.Errorf("unmoored events = %v, want one with reason taken_over", ev)
	}
	if notes := f.notices(t); len(notes) != 1 {
		t.Errorf("notices = %q, want one", notes)
	}
}
