package takeover_test

// The older ship yields: a moored ship drops a PR that a later-launched ship on another station carries.

import (
	"testing"

	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/takeover"
)

const (
	pr7 = "https://github.com/acme/widgets/pull/7"
	pr9 = "https://github.com/acme/widgets/pull/9"

	t1 = "2026-12-01T10:00:00Z"
	t2 = "2026-12-02T10:00:00Z"
)

func key(u string) (string, bool) { return ships.PRKey(u) }

func mine(first string, prs ...string) takeover.Mine {
	return takeover.Mine{Session: "nelson", StationID: "here", FirstLaunched: first, PRs: prs}
}

func peer(first string, prs ...string) takeover.Peer {
	return takeover.Peer{Session: "dory", Name: "Dory", Station: "Studio Mac", StationID: "there", FirstLaunched: first, PRs: prs}
}

func prs(taken []takeover.Taken) []string {
	var out []string
	for _, t := range taken {
		out = append(out, t.PR)
	}
	return out
}

func TestALaterShipOnAnotherStationTakesThePR(t *testing.T) {
	t.Parallel()
	got := takeover.Dropped(mine(t1, pr7), []takeover.Peer{peer(t2, pr7)}, key)
	if len(got) != 1 || got[0].PR != pr7 || got[0].By.Session != "dory" || got[0].By.Name != "Dory" || got[0].By.Station != "Studio Mac" || got[0].By.StationID != "there" {
		t.Fatalf("Dropped = %+v, want %s taken by dory (Dory) on Studio Mac (there)", got, pr7)
	}
}

func TestAnEarlierShipOnAnotherStationTakesNothing(t *testing.T) {
	t.Parallel()
	if got := takeover.Dropped(mine(t2, pr7), []takeover.Peer{peer(t1, pr7)}, key); len(got) != 0 {
		t.Fatalf("Dropped = %+v, want none: the newer ship keeps the PR", got)
	}
}

func TestLaunchedStandsInForAMissingFirstLaunched(t *testing.T) {
	t.Parallel()
	m := takeover.Mine{Session: "nelson", StationID: "here", Launched: t1, PRs: []string{pr7}}
	p := takeover.Peer{Session: "dory", StationID: "there", Launched: t2, PRs: []string{pr7}}
	if got := takeover.Dropped(m, []takeover.Peer{p}, key); len(got) != 1 {
		t.Fatalf("Dropped = %+v, want the PR dropped by the peer's later launched stamp", got)
	}
	m.Launched, p.Launched = t2, t1
	if got := takeover.Dropped(m, []takeover.Peer{p}, key); len(got) != 0 {
		t.Fatalf("Dropped = %+v, want none when the peer's launched stamp is earlier", got)
	}
}

func TestFirstLaunchedWinsOverLaunched(t *testing.T) {
	t.Parallel()
	// a wake moves launched but not first_launched, so the woken ship is still the older one
	m := takeover.Mine{Session: "nelson", StationID: "here", FirstLaunched: t1, Launched: "2026-12-03T10:00:00Z", PRs: []string{pr7}}
	if got := takeover.Dropped(m, []takeover.Peer{peer(t2, pr7)}, key); len(got) != 1 {
		t.Fatalf("Dropped = %+v, want the PR dropped: first_launched %s is older than %s", got, t1, t2)
	}
}

// yields is whether a drops anything to b, as each station evaluates it.
func yields(a, b takeover.Mine, bp takeover.Peer) bool {
	return len(takeover.Dropped(a, []takeover.Peer{bp}, key)) > 0
}

func TestExactlyOneOfTwoShipsYieldsWhicheverStationRunsTheCheck(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		aSess, bSess string
		aSt, bSt     string
		aStamp       string
		bStamp       string
	}{
		{"later stamp", "nelson", "dory", "a", "b", t1, t2},
		{"equal stamps, session name decides", "nelson", "dory", "a", "b", t1, t1},
		{"equal stamps and sessions, station ID decides", "dory", "dory", "a", "b", t1, t1},
		{"an empty stamp is the oldest", "nelson", "dory", "a", "b", "", t1},
		{"two empty stamps, session name decides", "nelson", "dory", "a", "b", "", ""},
		{"two empty stamps and equal sessions, station ID decides", "dory", "dory", "a", "b", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := takeover.Mine{Session: c.aSess, StationID: c.aSt, FirstLaunched: c.aStamp, PRs: []string{pr7}}
			b := takeover.Mine{Session: c.bSess, StationID: c.bSt, FirstLaunched: c.bStamp, PRs: []string{pr7}}
			asPeer := func(m takeover.Mine) takeover.Peer {
				return takeover.Peer{Session: m.Session, Name: m.Session, Station: "S" + m.StationID, StationID: m.StationID, FirstLaunched: m.FirstLaunched, PRs: m.PRs}
			}
			aYields, bYields := yields(a, b, asPeer(b)), yields(b, a, asPeer(a))
			if aYields == bYields {
				t.Fatalf("a yields = %v, b yields = %v; want exactly one", aYields, bYields)
			}
		})
	}
}

func TestAnEmptyStampYieldsToAStampedShip(t *testing.T) {
	t.Parallel()
	if got := takeover.Dropped(mine("", pr7), []takeover.Peer{peer(t1, pr7)}, key); len(got) != 1 {
		t.Errorf("a ship with no stamp, against a stamped peer: Dropped = %+v, want the PR dropped", got)
	}
	if got := takeover.Dropped(mine(t1, pr7), []takeover.Peer{peer("", pr7)}, key); len(got) != 0 {
		t.Errorf("a stamped ship, against a peer with no stamp: Dropped = %+v, want none", got)
	}
}

func TestAPRCarriedOnlyInAPeersURLCounts(t *testing.T) {
	t.Parallel()
	p := takeover.Peer{Session: "dory", StationID: "there", FirstLaunched: t2, URL: pr7}
	if got := takeover.Dropped(mine(t1, pr7), []takeover.Peer{p}, key); len(got) != 1 {
		t.Fatalf("Dropped = %+v, want the PR taken by a ship launched on it from My PRs", got)
	}
}

func TestAStackURLInAPeersURLTakesNothing(t *testing.T) {
	t.Parallel()
	p := takeover.Peer{Session: "dory", StationID: "there", FirstLaunched: t2, URL: "https://github.com/acme/widgets/stack/7"}
	if got := takeover.Dropped(mine(t1, pr7), []takeover.Peer{p}, key); len(got) != 0 {
		t.Fatalf("Dropped = %+v, want none: a stack is not a PR", got)
	}
}

func TestAnIssueURLInAPeersURLTakesNothing(t *testing.T) {
	t.Parallel()
	p := takeover.Peer{Session: "dory", StationID: "there", FirstLaunched: t2, URL: "https://github.com/acme/widgets/issues/7"}
	if got := takeover.Dropped(mine(t1, pr7), []takeover.Peer{p}, key); len(got) != 0 {
		t.Fatalf("Dropped = %+v, want none: issue 7 is not PR 7", got)
	}
}

func TestSpellingVariantsOfAPRMatch(t *testing.T) {
	t.Parallel()
	for _, spelled := range []string{
		"https://GitHub.com/Acme/Widgets/pull/7",
		"https://github.com/acme/widgets/pull/7/",
		"https://github.com/acme/widgets/pull/007",
		"https://github.com/acme/widgets/pull/7/files",
		"https://github.com/acme/widgets/pull/7#issuecomment-1",
	} {
		got := takeover.Dropped(mine(t1, pr7), []takeover.Peer{peer(t2, spelled)}, key)
		if len(got) != 1 || got[0].PR != pr7 {
			t.Errorf("peer spells the PR %q: Dropped = %+v, want %s dropped as the record spells it", spelled, got, pr7)
		}
	}
}

func TestOnlyTheTakenPRsAreDroppedInTheRecordsOrder(t *testing.T) {
	t.Parallel()
	const pr11 = "https://github.com/acme/widgets/pull/11"
	got := prs(takeover.Dropped(mine(t1, pr7, pr9, pr11), []takeover.Peer{peer(t2, pr11, pr7)}, key))
	if len(got) != 2 || got[0] != pr7 || got[1] != pr11 {
		t.Fatalf("dropped = %v, want [%s %s]", got, pr7, pr11)
	}
}

func TestAPRTwoPeersCarryIsDroppedOnce(t *testing.T) {
	t.Parallel()
	other := peer(t2, pr7)
	other.Session, other.StationID = "marlin", "third"
	if got := takeover.Dropped(mine(t1, pr7), []takeover.Peer{peer(t2, pr7), other}, key); len(got) != 1 {
		t.Fatalf("Dropped = %+v, want one entry for the PR", got)
	}
}

func TestAShipIsNeverTakenOverByItself(t *testing.T) {
	t.Parallel()
	self := takeover.Peer{Session: "nelson", StationID: "here", FirstLaunched: t2, PRs: []string{pr7}}
	if got := takeover.Dropped(mine(t1, pr7), []takeover.Peer{self}, key); len(got) != 0 {
		t.Fatalf("Dropped = %+v, want none: the peer entry is the moored ship itself", got)
	}
}

func TestNoPeersDropsNothing(t *testing.T) {
	t.Parallel()
	if got := takeover.Dropped(mine(t1, pr7), nil, key); len(got) != 0 {
		t.Fatalf("Dropped = %+v, want none", got)
	}
}

func TestStampsCompareAsTimesAndGarbageNeverTakes(t *testing.T) {
	t.Parallel()
	// the same instant in another offset is a tie, which the session name settles: "dory" sorts before "nelson"
	if got := takeover.Dropped(mine("2026-12-01T10:00:00Z", pr7), []takeover.Peer{peer("2026-12-01T12:00:00+02:00", pr7)}, key); len(got) != 0 {
		t.Errorf("an equal instant in another offset: Dropped = %+v, want a tie that the session name settles against the peer", got)
	}
	if got := takeover.Dropped(mine("2026-12-01T10:00:00Z", pr7), []takeover.Peer{peer("2026-12-01T09:00:00-02:00", pr7)}, key); len(got) != 1 {
		t.Errorf("09:00-02:00 is 11:00Z: Dropped = %+v, want the PR dropped, though as text the stamp sorts before 10:00Z", got)
	}
	if got := takeover.Dropped(mine("2026-12-01T10:00:00Z", pr7), []takeover.Peer{peer("2026-12-01T10:00:00.5Z", pr7)}, key); len(got) != 1 {
		t.Errorf("a later fractional second: Dropped = %+v, want the PR dropped", got)
	}
	for _, junk := range []string{"~", "9999", "zzz", "2026-12-02 10:00:00"} {
		if got := takeover.Dropped(mine(t1, pr7), []takeover.Peer{peer(junk, pr7)}, key); len(got) != 0 {
			t.Errorf("peer stamp %q took a PR: %+v", junk, got)
		}
	}
}
