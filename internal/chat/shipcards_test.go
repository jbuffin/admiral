package chat

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/chatlog"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/ships"
)

var t0 = time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)

// detector is a ShipCards over the rig's home; restart makes a new one over the same home, as a server restart does.
type detector struct {
	t *testing.T
	r *briefRig
	d *ShipCards
}

func newDetector(t *testing.T) *detector {
	r := newBriefRig(t)
	return &detector{t: t, r: r, d: NewShipCards(r.home, r.PostShipCard)}
}

func (x *detector) restart() { x.d = NewShipCards(x.r.home, x.r.PostShipCard) }

func (x *detector) observe(at time.Duration, snap []ships.Ship, recs ...ShipRecord) {
	x.t.Helper()
	if err := x.d.Observe(snap, recs, t0.Add(at)); err != nil {
		x.t.Fatalf("Observe = %v", err)
	}
}

// results is the results of the ship cards in the fleet's chat, in order.
func (x *detector) results(fleet string) []string {
	x.t.Helper()
	var out []string
	for _, c := range shipCardsIn(x.t, x.r, fleet) {
		out = append(out, c.Result)
	}
	return out
}

func (x *detector) wantResults(fleet string, want ...string) {
	x.t.Helper()
	if got := x.results(fleet); !slices.Equal(got, want) {
		x.t.Errorf("%s chat ship cards = %v, want %v", fleet, got, want)
	}
}

func ship(name, fleet, status string) ships.Ship {
	skill := "tdd"
	return ships.Ship{Session: name, Name: name, Fleet: fleet, Skill: &skill, SkillKind: "skill", Status: status,
		Launched: "2026-11-17T10:00:00Z", FirstLaunched: "2026-11-17T10:00:00Z"}
}

func moored(name, fleet string, prs ...string) ships.Ship {
	s := ship(name, fleet, ships.StatusMoored)
	for _, u := range prs {
		s.PRs = append(s.PRs, moor.PR{URL: u, State: "OPEN"})
	}
	return s
}

func viaBot(s ships.Ship) ships.Ship { s.Via = "admiralbot"; return s }

func ready(s ships.Ship) ships.Ship {
	s.StackReady, s.PolledAt = true, t0.Format(time.RFC3339)
	return s
}

const pr7 = "https://github.com/acme/api/pull/7"

// seeded makes the first pass over a home with an unrelated ship underway, so later passes are not the seed.
func seeded(t *testing.T) *detector {
	x := newDetector(t)
	x.observe(0, []ships.Ship{ship("idle-gull", "home", ships.StatusUnderway)})
	return x
}

func TestAShipThatFirstMoorsWithAnOpenPRPostsOneMooredCardInItsFleetOnly(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{moored("calm-otter", "work", pr7)})
	x.wantResults("work", "moored")
	x.wantResults("home")
	c := shipCardsIn(t, x.r, "work")[0]
	if c.Ship != "calm-otter" || c.Skill != "tdd" || c.SkillKind != "skill" || len(c.PRs) != 1 || c.PRs[0].URL != pr7 || c.PRs[0].Number != 7 {
		t.Errorf("card = %+v, want the ship, its skill and kind and PR 7 with its number read from the URL", c)
	}
}

func TestOnlyTheFirstMoorPostsNotAReMoorOrAnotherPassOrARestart(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	m := moored("calm-otter", "work", pr7)
	x.observe(time.Minute, []ships.Ship{m})
	x.observe(2*time.Minute, []ships.Ship{m})
	// A feedback round wakes the ship and it moors again: Launched moves, FirstLaunched does not.
	woken := ship("calm-otter", "work", ships.StatusUnderway)
	woken.Launched = "2026-11-17T10:05:00Z"
	x.observe(3*time.Minute, []ships.Ship{woken})
	again := m
	again.Launched = "2026-11-17T10:05:00Z"
	x.observe(4*time.Minute, []ships.Ship{again}, ShipRecord{At: t0.Add(4 * time.Minute), Ship: "calm-otter", Event: "moored"})
	x.restart()
	x.observe(5*time.Minute, []ships.Ship{again})
	x.wantResults("work", "moored")
}

func TestAShipThatEndsWithAnErrorPostsOneAnchoredCardInItsFleetOnly(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)})
	a := ship("calm-otter", "work", ships.StatusAnchored)
	x.observe(2*time.Minute, []ships.Ship{a})
	x.observe(3*time.Minute, []ships.Ship{a})
	x.restart()
	x.observe(4*time.Minute, []ships.Ship{a})
	x.wantResults("work", "anchored")
	x.wantResults("home")
}

func TestALiveShipThatEndsCleanWithNoMoorPostsOneSailedOffCardInItsFleetOnly(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)})
	end := ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "ended", Clean: true}
	x.observe(5*time.Minute, nil, end)
	x.observe(6*time.Minute, nil, end)
	x.restart()
	x.observe(7*time.Minute, nil, end)
	x.wantResults("work", "sailed_off")
	x.wantResults("home")
}

func TestACleanEndThatMoorsAfterwardsPostsMooredAndNotSailedOff(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)})
	x.observe(5*time.Minute, []ships.Ship{moored("calm-otter", "work", pr7)},
		ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "ended", Clean: true},
		ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "moored"})
	x.wantResults("work", "moored")
}

func TestAMooredShipWhosePRsAllClosedPostsOneSailedOffCard(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"merged", "closed", "prs_done", "taken_over"} {
		t.Run(reason, func(t *testing.T) {
			x := seeded(t)
			x.observe(time.Minute, []ships.Ship{moored("calm-otter", "work", pr7)})
			gone := ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "unmoored", Reason: reason}
			x.observe(3*time.Minute, nil, gone)
			x.observe(4*time.Minute, nil, gone)
			x.restart()
			x.observe(5*time.Minute, nil, gone)
			x.wantResults("work", "moored", "sailed_off")
			x.wantResults("home")
		})
	}
}

// Only a return to port holds a sail-off back, and its record says so; waiting for a later one would be a race.
func TestAnUnmooringThatIsNoReturnPostsSailedOffOnThePassThatReadsIt(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{moored("calm-otter", "work", pr7)})
	x.observe(2*time.Minute, nil, ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "unmoored", Reason: "closed"})
	x.wantResults("work", "moored", "sailed_off")
}

func TestAnUnmooringForAReturnToPortPostsNoSailedOffCardBeforeItsReturningRecord(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{moored("calm-otter", "work", pr7)})
	x.observe(5*time.Minute, nil, ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "unmoored", Reason: "merged", Returning: true})
	x.wantResults("work", "moored")
}

func TestAMooredShipUnmooredByTheEngineerPostsNoSailedOffCard(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"dismissed", "unfollowed", "stopped"} {
		t.Run(reason, func(t *testing.T) {
			x := seeded(t)
			x.observe(time.Minute, []ships.Ship{moored("calm-otter", "work", pr7)})
			x.observe(3*time.Minute, nil, ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "unmoored", Reason: reason})
			x.wantResults("work", "moored")
		})
	}
}

func TestAShipThatReturnsToPortPostsOneReturnedCardWhoeverLaunchedIt(t *testing.T) {
	t.Parallel()
	for name, s := range map[string]ships.Ship{"engineer": moored("calm-otter", "work", pr7), "admiralbot": viaBot(moored("calm-otter", "work", pr7))} {
		t.Run(name, func(t *testing.T) {
			x := seeded(t)
			x.observe(time.Minute, []ships.Ship{s})
			back := ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "stopped", Returned: true}
			x.observe(3*time.Minute, nil, back)
			x.observe(4*time.Minute, nil, back)
			x.restart()
			x.observe(5*time.Minute, nil, back)
			x.wantResults("work", "moored", "returned")
			x.wantResults("home")
		})
	}
}

func TestStopShipPostsNoCard(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)})
	x.observe(3*time.Minute, nil, ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "stopped"})
	x.wantResults("work")
}

func TestReadyToMergePostsForEveryShipOnceEachPerVoyage(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	bot := viaBot(moored("calm-otter", "work", pr7))
	hand := moored("brisk-finch", "work", "https://github.com/acme/api/pull/9")
	x.observe(time.Minute, []ships.Ship{bot, hand})
	x.wantResults("work", "moored", "moored")
	x.observe(2*time.Minute, []ships.Ship{ready(bot), ready(hand)})
	x.wantResults("work", "moored", "moored", "ready_to_merge", "ready_to_merge")
	var readied []string
	for _, c := range shipCardsIn(t, x.r, "work") {
		if c.Result == "ready_to_merge" {
			readied = append(readied, c.Ship)
		}
	}
	if !slices.Equal(readied, []string{"calm-otter", "brisk-finch"}) {
		t.Errorf("the ready cards are for %v, want the AdmiralBot ship's and the hand-launched ship's", readied)
	}
	// Ready goes away and comes back, and the server restarts: still one each.
	x.observe(3*time.Minute, []ships.Ship{bot, hand})
	x.restart()
	x.observe(4*time.Minute, []ships.Ship{ready(bot), ready(hand)})
	x.wantResults("work", "moored", "moored", "ready_to_merge", "ready_to_merge")
}

func TestAShipNotYetPolledIsNotReadyToMerge(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	m := viaBot(moored("calm-otter", "work", pr7))
	m.StackReady = true // a restart leaves it true-looking until the first poll answers; PolledAt is still empty
	x.observe(time.Minute, []ships.Ship{m})
	x.wantResults("work", "moored")
}

func TestAReusedShipNameWithANewFirstLaunchedPostsItsOwnCards(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{moored("calm-otter", "work", pr7)})
	x.observe(3*time.Minute, nil, ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "unmoored", Reason: "merged"})
	again := moored("calm-otter", "work", "https://github.com/acme/api/pull/12")
	again.Launched, again.FirstLaunched = "2026-11-18T09:00:00Z", "2026-11-18T09:00:00Z"
	x.restart()
	x.observe(time.Hour, []ships.Ship{again})
	x.wantResults("work", "moored", "sailed_off", "moored")
}

func TestShipsAlreadyMooredOrAnchoredOnTheFirstPassPostNothingAndLaterEventsStillPostOnceAfterRestarts(t *testing.T) {
	t.Parallel()
	x := newDetector(t)
	old := []ships.Ship{moored("old-mooring", "work", pr7), ship("old-anchor", "work", ships.StatusAnchored), ready(viaBot(moored("old-ready", "home", pr7)))}
	x.observe(0, old)
	x.wantResults("work")
	x.wantResults("home")

	x.restart()
	x.observe(time.Minute, old)
	x.wantResults("work")
	x.wantResults("home")

	fresh := moored("new-mooring", "work", "https://github.com/acme/api/pull/20")
	x.observe(2*time.Minute, append(slices.Clone(old), fresh))
	x.restart()
	x.observe(3*time.Minute, append(slices.Clone(old), fresh))
	x.wantResults("work", "moored")
	x.wantResults("home")

	// An old ship's later end still posts: the seed holds back only what was already true.
	x.observe(4*time.Minute+ShipSettleGrace, []ships.Ship{fresh, old[1], old[2]}, ShipRecord{At: t0.Add(4 * time.Minute), Ship: "old-mooring", Event: "unmoored", Reason: "merged"})
	x.wantResults("work", "moored", "sailed_off")
}

func TestARecordOfAShipTheDetectorNeverSawPostsNothing(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, nil, ShipRecord{At: t0, Ship: "ghost", Event: "ended", Clean: true})
	x.wantResults("work")
	x.wantResults("home")
}

func TestAMergedShipReturnedToPortPostsOneReturnedCardAndNoSailedOffCard(t *testing.T) {
	t.Parallel()
	at := t0.Add(2 * time.Minute)
	unmoored := ShipRecord{At: at, Ship: "calm-otter", Event: "unmoored", Reason: "merged", Returning: true}
	returning := ShipRecord{At: at, Ship: "calm-otter", Event: "returning"}
	stopped := ShipRecord{At: at.Add(30 * time.Second), Ship: "calm-otter", Event: "stopped", Returned: true}
	t.Run("one batch", func(t *testing.T) {
		x := seeded(t)
		x.observe(time.Minute, []ships.Ship{moored("calm-otter", "work", pr7)})
		x.observe(5*time.Minute, nil, unmoored, returning, stopped)
		x.wantResults("work", "moored", "returned")
	})
	t.Run("separate passes", func(t *testing.T) {
		x := seeded(t)
		x.observe(time.Minute, []ships.Ship{moored("calm-otter", "work", pr7)})
		x.observe(3*time.Minute, nil, unmoored, returning)
		x.wantResults("work", "moored")
		x.observe(5*time.Minute, nil, unmoored, returning, stopped)
		x.restart()
		x.observe(6*time.Minute, nil, unmoored, returning, stopped)
		x.wantResults("work", "moored", "returned")
	})
}

func TestTheEngineersReturnOfALiveShipPostsOneReturnedCard(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)})
	returning := ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "returning"}
	stopped := ShipRecord{At: t0.Add(3 * time.Minute), Ship: "calm-otter", Event: "stopped", Returned: true}
	x.observe(150*time.Second, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)}, returning)
	x.wantResults("work")
	x.observe(4*time.Minute, nil, returning, stopped)
	x.observe(5*time.Minute, nil, returning, stopped)
	x.wantResults("work", "returned")
}

func TestStopShipAfterACleanEndPostsNoSailedOffCard(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)})
	end := ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "ended", Clean: true}
	x.observe(5*time.Minute, nil, end, ShipRecord{At: t0.Add(2*time.Minute + time.Second), Ship: "calm-otter", Event: "stopped"})
	x.wantResults("work")
}

func TestASailOffIsNotDecidedWhileTheShipIsStillInTheSnapshotSailingOff(t *testing.T) {
	t.Parallel()
	end := ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "ended", Clean: true}
	sailing := ship("calm-otter", "work", ships.StatusSailingOff)
	t.Run("a restart before settle finishes, then a moor", func(t *testing.T) {
		x := seeded(t)
		x.observe(time.Minute, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)})
		x.restart()
		x.observe(3*time.Minute, []ships.Ship{sailing}, end)
		x.wantResults("work")
		x.observe(3*time.Minute+10*time.Second, []ships.Ship{moored("calm-otter", "work", pr7)}, end,
			ShipRecord{At: t0.Add(3*time.Minute + 5*time.Second), Ship: "calm-otter", Event: "moored"})
		x.wantResults("work", "moored")
	})
	t.Run("a sail-off with no moor posts once the session leaves the snapshot", func(t *testing.T) {
		x := seeded(t)
		x.observe(time.Minute, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)})
		x.observe(3*time.Minute, []ships.Ship{sailing}, end)
		x.wantResults("work")
		x.observe(4*time.Minute, nil, end)
		x.observe(5*time.Minute, nil, end)
		x.wantResults("work", "sailed_off")
	})
	t.Run("a new voyage under the same name does not hold it", func(t *testing.T) {
		x := seeded(t)
		x.observe(time.Minute, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)})
		again := ship("calm-otter", "work", ships.StatusUnderway)
		again.Launched, again.FirstLaunched = "2026-11-17T10:03:00Z", "2026-11-17T10:03:00Z"
		x.observe(4*time.Minute, []ships.Ship{again}, end)
		x.wantResults("work", "sailed_off")
	})
}

func TestAMergedReturnWhoseUnmooredAndReturningRecordsSplitAcrossASecondPostsOnlyReturned(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{moored("calm-otter", "work", pr7)})
	unmoored := ShipRecord{At: t0.Add(2*time.Minute + 59*time.Second), Ship: "calm-otter", Event: "unmoored", Reason: "merged", Returning: true}
	returning := ShipRecord{At: t0.Add(3 * time.Minute), Ship: "calm-otter", Event: "returning"}
	stopped := ShipRecord{At: t0.Add(4 * time.Minute), Ship: "calm-otter", Event: "stopped", Returned: true}
	x.observe(3*time.Minute+ShipSettleGrace, nil, unmoored)
	x.wantResults("work", "moored")
	x.observe(3*time.Minute+20*time.Second, nil, unmoored, returning)
	x.wantResults("work", "moored")
	x.observe(5*time.Minute, nil, unmoored, returning, stopped)
	x.wantResults("work", "moored", "returned")
}

func TestAReturnThatEndsCleanWithoutStoppingPostsSailedOff(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)})
	returning := ShipRecord{At: t0.Add(90 * time.Second), Ship: "calm-otter", Event: "returning"}
	end := ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "ended", Clean: true}
	x.observe(5*time.Minute, nil, returning, end)
	x.wantResults("work", "sailed_off")
}

func TestAShipMooredAtTheSeedPostsNoReadyToMergeAtItsFirstAnsweredPoll(t *testing.T) {
	t.Parallel()
	x := newDetector(t)
	old := viaBot(moored("calm-otter", "work", pr7))
	x.observe(0, []ships.Ship{old})
	x.restart()
	x.observe(time.Minute, []ships.Ship{ready(old)})
	x.wantResults("work")
	fresh := viaBot(moored("new-otter", "work", "https://github.com/acme/api/pull/20"))
	x.observe(2*time.Minute, []ships.Ship{ready(old), fresh})
	x.observe(3*time.Minute, []ships.Ship{ready(old), ready(fresh)})
	x.wantResults("work", "moored", "ready_to_merge")
	if c := shipCardsIn(t, x.r, "work")[1]; c.Ship != "new-otter" {
		t.Errorf("ready card is %+v, want the ship moored after the seed", c)
	}
}

func TestACardCarriesItsVoyageAndTheShipsName(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	m := moored("calm-otter", "work", pr7)
	m.Name = "Fix the login"
	x.observe(time.Minute, []ships.Ship{m})
	got, err := x.r.history().Recent("work", 500)
	if err != nil {
		t.Fatal(err)
	}
	var cards []struct {
		Text string
		Card struct {
			Ship          string `json:"ship"`
			Name          string `json:"name"`
			FirstLaunched string `json:"first_launched"`
		}
	}
	for _, e := range got {
		if e.Kind == chatlog.KindShipCard {
			var c struct {
				Ship          string `json:"ship"`
				Name          string `json:"name"`
				FirstLaunched string `json:"first_launched"`
			}
			if err := json.Unmarshal(e.Card, &c); err != nil {
				t.Fatal(err)
			}
			cards = append(cards, struct {
				Text string
				Card struct {
					Ship          string `json:"ship"`
					Name          string `json:"name"`
					FirstLaunched string `json:"first_launched"`
				}
			}{e.Text, c})
		}
	}
	if len(cards) != 1 || cards[0].Text != "calm-otter" || cards[0].Card.Ship != "calm-otter" || cards[0].Card.Name != "Fix the login" || cards[0].Card.FirstLaunched != "2026-11-17T10:00:00Z" {
		t.Errorf("cards = %+v, want the session as text and ship, the name and the first_launched stamp", cards)
	}
}

func TestAVoyageWithNoParsableLaunchStampPostsNoCard(t *testing.T) {
	t.Parallel()
	for _, stamp := range []string{"", "yesterday"} {
		x := seeded(t)
		m := moored("calm-otter", "work", pr7)
		m.Launched, m.FirstLaunched = stamp, stamp
		x.observe(time.Minute, []ships.Ship{m})
		x.wantResults("work")
	}
}

func scout(name, fleet string) ships.Ship {
	s := ship(name, fleet, ships.StatusUnderway)
	s.Skill, s.SkillKind, s.Scout = nil, "none", true
	return s
}

// A scout's end writes a KILL `ended` and then a `stopped` marked scout; a clean `ended` is never what it writes.
func scoutEnd() []ShipRecord {
	return []ShipRecord{
		{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "ended"},
		{At: t0.Add(2*time.Minute + time.Second), Ship: "calm-otter", Event: "stopped", Scout: true},
	}
}

func TestAScoutThatRunsToItsEndPostsOneSailedOffCardInItsFleetOnly(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{scout("calm-otter", "work")})
	end := scoutEnd()
	x.observe(2*time.Minute+10*time.Second, nil, end...)
	x.wantResults("work")
	x.observe(5*time.Minute, nil, end...)
	x.observe(6*time.Minute, nil, end...)
	x.restart()
	x.observe(7*time.Minute, nil, end...)
	x.wantResults("work", "sailed_off")
	x.wantResults("home")
	if cards := shipCardsIn(t, x.r, "work"); len(cards) != 1 || cards[0].Ship != "calm-otter" || cards[0].SkillKind != "scout" {
		t.Errorf("cards = %+v, want the scout's own with skill_kind scout", cards)
	}
}

func TestAScoutStillInTheSnapshotPostsNoSailedOffCardYet(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{scout("calm-otter", "work")})
	x.observe(5*time.Minute, []ships.Ship{scout("calm-otter", "work")}, scoutEnd()...)
	x.wantResults("work")
	x.observe(6*time.Minute, nil, scoutEnd()...)
	x.observe(7*time.Minute, nil, scoutEnd()...)
	x.wantResults("work", "sailed_off")
}

func TestAScoutStopAloneMakesTheCardAScoutsEvenWhenTheShipWasNeverListedAsOne(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)})
	x.observe(5*time.Minute, nil, scoutEnd()...)
	if cards := shipCardsIn(t, x.r, "work"); len(cards) != 1 || cards[0].SkillKind != "scout" {
		t.Errorf("cards = %+v, want one with skill_kind scout", cards)
	}
}

func TestAScoutStopAnOlderBuildSavedPostsNothingAfterTheUpgradeButALaterOneStillPosts(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{scout("calm-otter", "work")})
	x.observe(2*time.Minute, []ships.Ship{scout("calm-otter", "work")})
	old, err := os.ReadFile(x.d.path)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(old, &state); err != nil {
		t.Fatal(err)
	}
	delete(state, "Scouts")
	if old, err = json.Marshal(state); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(x.d.path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	x.restart()
	x.observe(5*time.Minute, nil, scoutEnd()...)
	x.observe(6*time.Minute, nil, scoutEnd()...)
	x.wantResults("work")
	later := ship("calm-lark", "work", ships.StatusUnderway)
	later.Scout = true
	x.observe(7*time.Minute, []ships.Ship{later})
	x.observe(10*time.Minute, nil, append(scoutEnd(), ShipRecord{At: t0.Add(8 * time.Minute), Ship: "calm-lark", Event: "stopped", Scout: true})...)
	x.wantResults("work", "sailed_off")
}

func TestStopShipOfALiveShipPostsNoCardAlthoughItsKilledEndIsLogged(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{ship("calm-otter", "work", ships.StatusUnderway)})
	x.observe(5*time.Minute, nil,
		ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "ended"},
		ShipRecord{At: t0.Add(2*time.Minute + time.Second), Ship: "calm-otter", Event: "stopped"})
	x.wantResults("work")
}

func TestTheKindOfAMooredShipsCardIsDecidedOnTheServer(t *testing.T) {
	t.Parallel()
	noSkill := func(s ships.Ship, kind string) ships.Ship { s.Skill, s.SkillKind = nil, kind; return s }
	for name, tc := range map[string]struct {
		ship ships.Ship
		want string
	}{
		"an AdmiralBot ship with no skill is a quick ship":               {viaBot(noSkill(moored("calm-otter", "work", pr7), "")), "quick"},
		"an AdmiralBot ship whose skill kind reads none is a quick ship": {viaBot(noSkill(moored("calm-otter", "work", pr7), "none")), "quick"},
		"an AdmiralBot ship with a skill keeps its skill":                {viaBot(moored("calm-otter", "work", pr7)), "skill"},
		"a Commodore ship is Commodore, even launched by AdmiralBot":     {viaBot(noSkill(moored("calm-otter", "work", pr7), "commodore")), "commodore"},
		"a Commodore ship the engineer launched is Commodore":            {noSkill(moored("calm-otter", "work", pr7), "commodore"), "commodore"},
		"an engineer's ship with no skill has none":                      {noSkill(moored("calm-otter", "work", pr7), ""), "none"},
	} {
		t.Run(name, func(t *testing.T) {
			x := seeded(t)
			x.observe(time.Minute, []ships.Ship{tc.ship})
			got := shipCardsIn(t, x.r, "work")
			if len(got) != 1 || got[0].SkillKind != tc.want {
				t.Errorf("cards = %+v, want one with skill_kind %q", got, tc.want)
			}
		})
	}
}

func TestTheCardOfAShipWithASettledTitleCarriesItAndAShipNotYetTitledCarriesNone(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	titled := moored("calm-otter", "work", pr7)
	titled.Name, titled.Title, titled.Titled = "Calm Otter", "Fix the login redirect", true
	plain := moored("brisk-heron", "work", "https://github.com/acme/api/pull/8")
	plain.Name = "Brisk Heron"
	// moored before the Titler named it: its title is still its prompt's first line
	plain.Title = "Read the logs and fix the 500."
	x.observe(time.Minute, []ships.Ship{titled, plain})
	byShip := map[string]shipCardView{}
	for _, c := range shipCardsIn(t, x.r, "work") {
		byShip[c.Ship] = c
	}
	if c := byShip["calm-otter"]; c.Title != "Fix the login redirect" {
		t.Errorf("titled ship's card = %+v, want its title", c)
	}
	if c := byShip["brisk-heron"]; c.Title != "" {
		t.Errorf("untitled ship's card = %+v, want no title", c)
	}
}

// A scout without findings: its `ended` is a kill that carries result failed, and its `stopped` follows.
func failedScoutEnd() []ShipRecord {
	return []ShipRecord{
		{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "ended", Result: "failed"},
		{At: t0.Add(2*time.Minute + time.Second), Ship: "calm-otter", Event: "stopped", Scout: true},
	}
}

func TestAScoutThatLeftNoFindingsPostsOneFailedCardAndNoSailedOffCard(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{scout("calm-otter", "work")})
	end := failedScoutEnd()
	x.observe(2*time.Minute+10*time.Second, nil, end...)
	x.wantResults("work")
	x.observe(5*time.Minute, nil, end...)
	x.observe(6*time.Minute, nil, end...)
	x.restart()
	x.observe(7*time.Minute, nil, end...)
	x.wantResults("work", "failed")
	x.wantResults("home")
}

func TestAScoutThatLeftNoFindingsAndExitedCleanOnItsOwnPostsFailedNotSailedOff(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{scout("calm-otter", "work")})
	x.observe(5*time.Minute, nil, ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "ended", Clean: true, Result: "failed"})
	x.observe(6*time.Minute, nil, ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "ended", Clean: true, Result: "failed"})
	x.wantResults("work", "failed")
}

func TestAFailedScoutStillInTheSnapshotPostsNoFailedCardYet(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{scout("calm-otter", "work")})
	x.observe(5*time.Minute, []ships.Ship{scout("calm-otter", "work")}, failedScoutEnd()...)
	x.wantResults("work")
	x.observe(6*time.Minute, nil, failedScoutEnd()...)
	x.observe(7*time.Minute, nil, failedScoutEnd()...)
	x.wantResults("work", "failed")
}

func TestAFailedScoutStopAnOlderBuildSavedPostsNoLateFailedCardButALaterOneStillPosts(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{scout("calm-otter", "work")})
	x.observe(2*time.Minute, []ships.Ship{scout("calm-otter", "work")})
	old, err := os.ReadFile(x.d.path)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(old, &state); err != nil {
		t.Fatal(err)
	}
	delete(state, "Scouts")
	if old, err = json.Marshal(state); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(x.d.path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	x.restart()
	x.observe(5*time.Minute, nil, failedScoutEnd()...)
	x.observe(6*time.Minute, nil, failedScoutEnd()...)
	x.wantResults("work")
	later := ship("calm-lark", "work", ships.StatusUnderway)
	later.Scout = true
	x.observe(7*time.Minute, []ships.Ship{later})
	x.observe(10*time.Minute, nil, append(failedScoutEnd(),
		ShipRecord{At: t0.Add(8 * time.Minute), Ship: "calm-lark", Event: "ended", Result: "failed"},
		ShipRecord{At: t0.Add(8*time.Minute + time.Second), Ship: "calm-lark", Event: "stopped", Scout: true})...)
	x.wantResults("work", "failed")
}

func TestAScoutThatSailedOffBeforeTheResultWasReadPostsNoSecondFailedCardWhenItsRecordsGainOne(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{scout("calm-otter", "work")})
	plain := []ShipRecord{
		{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "ended"},
		{At: t0.Add(2*time.Minute + time.Second), Ship: "calm-otter", Event: "stopped", Scout: true},
	}
	x.observe(5*time.Minute, nil, plain...)
	x.wantResults("work", "sailed_off")
	x.restart()
	x.observe(6*time.Minute, nil, failedScoutEnd()...)
	x.observe(7*time.Minute, nil, failedScoutEnd()...)
	x.wantResults("work", "sailed_off")
}

func TestPostedShipCardsAreTheFleetsCardsLoggedAfterTheTimeWithTheirVoyage(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	before := time.Now().Add(-time.Hour)
	for _, c := range []ShipCard{
		{Ship: "s-dory", Name: "dory", FirstLaunched: "v1", Result: ShipMoored, PRs: []ShipCardPR{{URL: "https://github.com/o/r/pull/7", Number: 7}}},
		{Ship: "s-skiff", Name: "skiff", FirstLaunched: "v2", Result: ShipSailedOff},
	} {
		if err := r.PostShipCard("work", c); err != nil {
			t.Fatal(err)
		}
	}
	got := r.PostedShipCards("work", before)
	if len(got) != 2 || got[0].Ship != "s-dory" || got[0].Voyage != "v1" || got[0].Result != ShipMoored || len(got[0].PRs) != 1 || got[0].PRs[0] != "https://github.com/o/r/pull/7" || got[0].At.IsZero() {
		t.Fatalf("cards = %+v, want dory's moored card with its voyage, PR and logged time, then skiff's", got)
	}
	if got[1].Name != "skiff" || got[1].Voyage != "v2" {
		t.Errorf("second card = %+v, want skiff on voyage v2", got[1])
	}
	if later := r.PostedShipCards("work", time.Now().Add(time.Hour)); len(later) != 0 {
		t.Errorf("cards after the future = %+v, want none", later)
	}
	if other := r.PostedShipCards("home", before); len(other) != 0 {
		t.Errorf("home's cards = %+v, want none: cards are per fleet", other)
	}
}

func TestCardsSettledInOnePassPostInTheOrderTheirShipsEndedTiesByShipName(t *testing.T) {
	t.Parallel()
	x := newDetector(t)
	x.observe(time.Minute, []ships.Ship{ship("ship-h", "work", ships.StatusUnderway), ship("ship-g", "work", ships.StatusUnderway),
		scout("scout-f", "work"), ship("ship-e", "work", ships.StatusUnderway), ship("ship-d", "work", ships.StatusUnderway),
		ship("ship-b", "work", ships.StatusUnderway), ship("ship-a", "work", ships.StatusUnderway)})
	clean := func(name string, when time.Duration) ShipRecord {
		return ShipRecord{At: t0.Add(when), Ship: name, Event: "ended", Clean: true}
	}
	x.observe(10*time.Minute, nil,
		clean("ship-b", 7*time.Minute), clean("ship-a", 7*time.Minute), clean("ship-d", 6*time.Minute), clean("ship-e", 5*time.Minute),
		clean("ship-g", 3*time.Minute), clean("ship-h", 2*time.Minute),
		ShipRecord{At: t0.Add(4 * time.Minute), Ship: "scout-f", Event: "ended"},
		ShipRecord{At: t0.Add(4*time.Minute + time.Second), Ship: "scout-f", Event: "stopped", Scout: true})
	var got []string
	for _, c := range shipCardsIn(x.t, x.r, "work") {
		got = append(got, c.Ship)
	}
	want := []string{"ship-h", "ship-g", "scout-f", "ship-e", "ship-d", "ship-a", "ship-b"}
	if !slices.Equal(got, want) {
		t.Errorf("work chat ship cards = %v, want %v", got, want)
	}
}

// farDetector is the launching station's detector: home's ships run on thereStation.
type farDetector struct{ *detector }

// newFarDetector has seeded both this station and thereStation, whose list is empty.
func newFarDetector(t *testing.T) farDetector {
	x := farDetector{seeded(t)}
	x.wire()
	x.observeFar(0, there(nil))
	return x
}

func (x farDetector) wire() {
	x.r.StationID = hereStation
	x.d.LaunchingStation(x.r.Service)
}

func (x farDetector) restart() { x.detector.restart(); x.wire() }

func (x farDetector) observeFar(at time.Duration, stations ...CrossedStation) {
	x.t.Helper()
	if err := x.d.Observe([]ships.Ship{ship("idle-gull", "home", ships.StatusUnderway)}, nil, t0.Add(at), stations...); err != nil {
		x.t.Fatal(err)
	}
}

// there is a whole station with the records of every listed ship, and of every ship a record names, fetched.
func there(list []ships.Ship, recs ...ShipRecord) CrossedStation {
	s := CrossedStation{ID: thereStation, Name: "Studio", Whole: true, Ships: list, Records: map[string][]ShipRecord{}}
	for _, sh := range list {
		s.Records[sh.Session] = nil
	}
	for _, r := range recs {
		s.Records[r.Ship] = append(s.Records[r.Ship], r)
	}
	return s
}

// far is a ship home launched that runs on thereStation, in a fleet this station does not have.
func far(name, status string) ships.Ship {
	s := crossed(ship(name, "theirs", status), hereStation, "home")
	s.Station = thereStation
	return s
}

func farMoored(name string) ships.Ship {
	s := far(name, ships.StatusMoored)
	s.PRs = []moor.PR{{URL: pr7, State: "OPEN"}}
	return s
}

func cleanEnd(ship string, at time.Duration) ShipRecord {
	return ShipRecord{At: t0.Add(at), Ship: ship, Event: "ended", Clean: true}
}

// farCards is "<ship>:<result>" of each ship card in the fleet's chat.
func (x farDetector) farCards(fleet string) []string {
	x.t.Helper()
	var out []string
	for _, c := range shipCardsIn(x.t, x.r, fleet) {
		out = append(out, c.Ship+":"+c.Result)
	}
	return out
}

func (x farDetector) wantFar(want ...string) {
	x.t.Helper()
	if got := x.farCards("home"); !slices.Equal(got, want) {
		x.t.Errorf("home's ship cards = %v, want %v", got, want)
	}
}

func TestACrossedShipsResultPostsOneCardInItsLaunchingFleetOnly(t *testing.T) {
	t.Parallel()
	const settled = 5*time.Minute + time.Hour
	for name, tc := range map[string]struct {
		result string
		then   func(x farDetector)
	}{
		"moored": {"moored", func(x farDetector) {
			x.observeFar(2*time.Minute, there([]ships.Ship{farMoored("far-gull")}))
		}},
		"anchored": {"anchored", func(x farDetector) {
			x.observeFar(2*time.Minute, there([]ships.Ship{far("far-gull", ships.StatusAnchored)}))
		}},
		"sailed off": {"sailed_off", func(x farDetector) {
			x.observeFar(5*time.Minute, there(nil, cleanEnd("far-gull", 4*time.Minute)))
			x.observeFar(settled, there(nil, cleanEnd("far-gull", 4*time.Minute)))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := newFarDetector(t)
			x.observeFar(time.Minute, there([]ships.Ship{far("far-gull", ships.StatusUnderway)}))
			tc.then(x)
			tc.then(x)
			x.restart()
			tc.then(x)
			x.wantFar("far-gull:" + tc.result)
			x.wantResults("theirs")
			x.wantResults("work")
			cards := servedCards(t, x.r, "home")
			if len(cards) != 1 {
				t.Fatalf("%d ship cards served, want 1", len(cards))
			}
			if c := cards[0]; c["station"] != thereStation {
				t.Errorf("card station = %v, want the station the ship runs on, %s", c["station"], thereStation)
			}
			es, err := x.r.history().Recent("home", 500)
			if err != nil {
				t.Fatal(err)
			}
			want := "ship-@" + thereStation + "-far-gull-2026-11-17T10:00:00Z-" + tc.result
			if !slices.ContainsFunc(es, func(e chatlog.Entry) bool { return e.ID == want }) {
				t.Errorf("no entry %q in home's chat: %+v", want, es)
			}
		})
	}
}

func TestACrossedShipIsCardedOnlyForAFleetOfThisStationThatLaunchedIt(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*ships.Ship){
		"a fleet this station lacks": func(s *ships.Ship) { s.LaunchingFleet = "alpha" },
		"another station's launch":   func(s *ships.Ship) { s.LaunchingStation = "33333333333333333333333333333333" },
		"no one's crossing":          func(s *ships.Ship) { s.LaunchingStation, s.LaunchingFleet = "", "" },
		"no launching fleet":         func(s *ships.Ship) { s.LaunchingFleet = "" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := newFarDetector(t)
			other := farMoored("far-gull")
			change(&other)
			x.observeFar(time.Minute, there([]ships.Ship{other, farMoored("ours")}))
			x.wantFar("ours:moored")
			x.wantResults("theirs")
			x.wantResults("alpha")
		})
	}
}

func TestACrossedAndALocalShipOfOneSessionAndStampKeepTheirOwnCardsAndRecords(t *testing.T) {
	t.Parallel()
	x := newFarDetector(t)
	local := ship("calm-otter", "home", ships.StatusUnderway)
	step := func(at time.Duration, snap []ships.Ship, localRecs []ShipRecord, st CrossedStation) {
		t.Helper()
		if err := x.d.Observe(snap, localRecs, t0.Add(at), st); err != nil {
			t.Fatal(err)
		}
	}
	both := there([]ships.Ship{far("calm-otter", ships.StatusUnderway)})
	step(time.Minute, []ships.Ship{local}, nil, both)
	// The far ship ends clean; that record says nothing of the local one, which only leaves the list.
	step(5*time.Minute, nil, nil, there(nil, cleanEnd("calm-otter", 4*time.Minute)))
	step(time.Hour, nil, nil, there(nil, cleanEnd("calm-otter", 4*time.Minute)))
	x.wantFar("calm-otter:sailed_off")
	// The local one ends clean afterwards, and gets its own card, with no station.
	step(2*time.Hour, nil, []ShipRecord{cleanEnd("calm-otter", 90*time.Minute)}, there(nil, cleanEnd("calm-otter", 4*time.Minute)))
	x.wantFar("calm-otter:sailed_off", "calm-otter:sailed_off")
	cards := servedCards(t, x.r, "home")
	if len(cards) == 2 {
		if _, ok := cards[1]["station"]; cards[0]["station"] != thereStation || ok {
			t.Errorf("stations = %v and %v, want the far card's only", cards[0]["station"], cards[1]["station"])
		}
	}
}

func TestALocalShipsEndDoesNotEndACrossedShipOfItsName(t *testing.T) {
	t.Parallel()
	x := newFarDetector(t)
	x.observeFar(time.Minute, there([]ships.Ship{far("calm-otter", ships.StatusUnderway)}))
	// The local log ends a ship of that name; the far station's log says nothing.
	for _, at := range []time.Duration{5 * time.Minute, time.Hour} {
		if err := x.d.Observe(nil, []ShipRecord{cleanEnd("calm-otter", 4*time.Minute)}, t0.Add(at), there(nil, ShipRecord{At: t0, Ship: "calm-otter", Event: "launched"})); err != nil {
			t.Fatal(err)
		}
	}
	x.wantFar()
	x.observeFar(2*time.Hour, there(nil, cleanEnd("calm-otter", 90*time.Minute)))
	x.observeFar(3*time.Hour, there(nil, cleanEnd("calm-otter", 90*time.Minute)))
	x.wantFar("calm-otter:sailed_off")
}

func TestAStationThatIsNotWholePostsNothingAndThenWhatItsListAndRecordsShow(t *testing.T) {
	t.Parallel()
	x := newFarDetector(t)
	x.observeFar(time.Minute, there([]ships.Ship{far("far-gull", ships.StatusUnderway), far("far-tern", ships.StatusUnderway)}))
	// Offline: an empty list. Partly reported: a list that may be missing ships.
	offline := CrossedStation{ID: thereStation, Name: "Studio"}
	partial := there([]ships.Ship{farMoored("far-gull")})
	partial.Whole = false
	for at := 2 * time.Minute; at < 2*time.Hour; at += 20 * time.Minute {
		x.observeFar(at, offline)
		x.observeFar(at+time.Minute, partial)
	}
	x.wantFar()
	x.observeFar(3*time.Hour, there([]ships.Ship{farMoored("far-gull"), far("far-tern", ships.StatusUnderway)}))
	x.wantFar("far-gull:moored")
}

func TestACrossedShipThatLeavesTheListWithNoRecordOfItsEndPostsNothing(t *testing.T) {
	t.Parallel()
	x := newFarDetector(t)
	x.observeFar(time.Minute, there([]ships.Ship{far("far-gull", ships.StatusUnderway), far("far-tern", ships.StatusUnderway)}))
	gone := there(nil, cleanEnd("far-tern", 2*time.Minute), ShipRecord{At: t0, Ship: "far-gull", Event: "launched"})
	x.observeFar(5*time.Minute, gone)
	x.observeFar(24*time.Hour, gone)
	x.wantFar("far-tern:sailed_off")
}

func TestACrossedShipWaitsForItsOwnRecordsAndOthersDoNot(t *testing.T) {
	t.Parallel()
	x := newFarDetector(t)
	st := there([]ships.Ship{farMoored("far-gull"), farMoored("far-tern")})
	delete(st.Records, "far-gull")
	x.observeFar(time.Minute, st)
	x.wantFar("far-tern:moored")
	x.observeFar(2*time.Minute, there([]ships.Ship{farMoored("far-gull"), farMoored("far-tern")}))
	x.wantFar("far-tern:moored", "far-gull:moored")
}

func TestACrossedShipThatLeftTheListBeforeItsRecordsWereReadStillPostsItsEnd(t *testing.T) {
	t.Parallel()
	x := newFarDetector(t)
	st := there([]ships.Ship{far("far-gull", ships.StatusUnderway)})
	delete(st.Records, "far-gull")
	x.observeFar(time.Minute, st)
	x.observeFar(2*time.Minute, CrossedStation{ID: thereStation, Whole: true})
	x.observeFar(3*time.Minute, there(nil, cleanEnd("far-gull", 90*time.Second)))
	x.observeFar(time.Hour, there(nil, cleanEnd("far-gull", 90*time.Second)))
	x.wantFar("far-gull:sailed_off")
}

func TestTheFirstWholeListOfAStationPostsNothingForShipsAlreadyMooredOrEnded(t *testing.T) {
	t.Parallel()
	x := farDetector{seeded(t)}
	x.wire()
	// Not whole yet: this is not the list that seeds.
	early := there([]ships.Ship{farMoored("old-gull")})
	early.Whole = false
	x.observeFar(0, early)
	first := there([]ships.Ship{farMoored("old-gull"), far("old-tern", ships.StatusAnchored), farMoored("slow-skua"), far("far-gull", ships.StatusUnderway)},
		cleanEnd("old-gone", -time.Hour))
	delete(first.Records, "slow-skua")
	x.observeFar(time.Minute, first)
	x.restart()
	next := there([]ships.Ship{farMoored("old-gull"), far("old-tern", ships.StatusAnchored), farMoored("slow-skua"), farMoored("far-gull")},
		cleanEnd("old-gone", -time.Hour))
	x.observeFar(2*time.Minute, next)
	x.observeFar(time.Hour, next)
	x.wantFar("far-gull:moored")
}

func TestARemovedStationPostsNothingAndSeedsAgainWhenItReturns(t *testing.T) {
	t.Parallel()
	x := newFarDetector(t)
	x.observeFar(time.Minute, there([]ships.Ship{far("far-gull", ships.StatusUnderway)}))
	x.observeFar(2 * time.Minute)
	x.observeFar(3 * time.Minute)
	back := there([]ships.Ship{farMoored("far-gull"), far("far-tern", ships.StatusUnderway)})
	x.observeFar(4*time.Minute, back)
	x.wantFar()
	x.observeFar(5*time.Minute, there([]ships.Ship{farMoored("far-gull"), farMoored("far-tern")}))
	x.wantFar("far-tern:moored")
}

// The far station's clock stamps the records, so only this station's clock may time the settle grace.
func TestACrossedSailOffSettlesByThisStationsClockWhateverTheFarClockSays(t *testing.T) {
	t.Parallel()
	for name, skew := range map[string]time.Duration{"an hour ahead": time.Hour, "an hour behind": -time.Hour} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := newFarDetector(t)
			listed := far("far-gull", ships.StatusUnderway)
			listed.FirstLaunched = t0.Add(skew).Format(time.RFC3339) // its launch is on that clock too
			x.observeFar(time.Minute, there([]ships.Ship{listed}))
			gone := there(nil, cleanEnd("far-gull", 5*time.Minute+skew))
			x.observeFar(5*time.Minute, gone)
			x.restart()
			x.observeFar(5*time.Minute+ShipSettleGrace-time.Second, gone)
			x.wantFar()
			x.observeFar(5*time.Minute+ShipSettleGrace+time.Second, gone)
			x.wantFar("far-gull:sailed_off")
		})
	}
}

// A local scout that only leaves the list sails off; a crossed one needs its station's record of the end.
func TestACrossedScoutThatOnlyLeavesTheListPostsNothing(t *testing.T) {
	t.Parallel()
	x := newFarDetector(t)
	line := ships.LaunchLine{Ship: "far-gull", FirstLaunched: "2026-11-17T10:00:00Z", Station: thereStation, Kind: "scout", Reason: "r", Text: "look"}
	if err := x.r.PostLaunchLine("home", line); err != nil {
		t.Fatal(err)
	}
	scout := far("far-gull", ships.StatusUnderway)
	scout.Scout = true
	x.observeFar(time.Minute, there([]ships.Ship{scout, far("far-tern", ships.StatusUnderway)}))
	gone := there(nil, cleanEnd("far-tern", 2*time.Minute), ShipRecord{At: t0, Ship: "far-gull", Event: "launched"})
	x.observeFar(5*time.Minute, gone)
	x.observeFar(24*time.Hour, gone)
	x.wantFar("far-tern:sailed_off")
}

func TestACrossedCardTakesItsTitleFromTheLaunchLineElseTheShipAndLinksOnlyHTTPSPRs(t *testing.T) {
	t.Parallel()
	x := newFarDetector(t)
	line := ships.LaunchLine{Ship: "far-lined", FirstLaunched: "2026-11-17T10:00:00Z", Station: thereStation, Kind: "quick_ship", Reason: "r", Text: "do it", Title: "Asked here"}
	if err := x.r.PostLaunchLine("home", line); err != nil {
		t.Fatal(err)
	}
	titled := func(name, title string, titling bool) ships.Ship {
		s := farMoored(name)
		s.Title, s.Titling = title, titling
		return s
	}
	bad := titled("far-bad", "two\nlines", false)
	bad.PRs = []moor.PR{{URL: "javascript:alert(1)"}, {URL: "http://github.com/acme/api/pull/8"}, {URL: pr7}}
	x.observeFar(time.Minute, there([]ships.Ship{titled("far-lined", "Named there", false), titled("far-named", "Named there", false), titled("far-titling", "half a ti", true), bad}))
	got := map[any]map[string]any{}
	for _, c := range servedCards(t, x.r, "home") {
		got[c["ship"]] = c
	}
	for ship, want := range map[string]any{"far-lined": "Asked here", "far-named": "Named there", "far-titling": nil} {
		if c := got[ship]; c == nil || c["title"] != want {
			t.Errorf("%s's card = %v, want title %v", ship, c, want)
		}
	}
	c := got["far-bad"]
	if title, _ := c["title"].(string); title == "" || strings.Contains(title, "\n") {
		t.Errorf("far-bad's title = %q, want it on one line", title)
	}
	if prs, _ := c["prs"].([]any); len(prs) != 1 || prs[0].(map[string]any)["url"] != pr7 {
		t.Errorf("far-bad's prs = %v, want the https one only", c["prs"])
	}
}

func TestACrossedShipWithNoFirstLaunchStampIsKeyedByItsLaunch(t *testing.T) {
	t.Parallel()
	x := newFarDetector(t)
	s := farMoored("far-gull")
	s.FirstLaunched = ""
	x.observeFar(time.Minute, there([]ships.Ship{s}))
	x.observeFar(2*time.Minute, there([]ships.Ship{s}))
	x.wantFar("far-gull:moored")
	if cards := servedCards(t, x.r, "home"); len(cards) == 1 && cards[0]["first_launched"] != s.Launched {
		t.Errorf("first_launched = %v, want %s", cards[0]["first_launched"], s.Launched)
	}
}

// voyageCards is "<result>@<first_launched>" of each ship card in home's chat.
func (x farDetector) voyageCards() []string {
	x.t.Helper()
	var out []string
	for _, c := range servedCards(x.t, x.r, "home") {
		out = append(out, fmt.Sprintf("%v@%v", c["result"], c["first_launched"]))
	}
	return out
}

// reused is a second far-gull, launched there two hours after the first.
func reused(status string) ships.Ship {
	s := far("far-gull", status)
	s.FirstLaunched = t0.Add(2 * time.Hour).Format(time.RFC3339)
	return s
}

func TestEachRecordOfAReusedCrossedNameGoesToOneVoyage(t *testing.T) {
	t.Parallel()
	const first, second = "2026-11-17T10:00:00Z", "2026-11-17T12:00:00Z"
	stopped := ShipRecord{At: t0.Add(2 * time.Minute), Ship: "far-gull", Event: "stopped"}
	for name, tc := range map[string]struct {
		firstEnd, secondEnd ShipRecord
		want                []string
	}{
		"the first was stopped, the second ends": {stopped, cleanEnd("far-gull", 125*time.Minute), []string{"sailed_off@" + second}},
		"the first sailed off, the second returns to port": {
			cleanEnd("far-gull", 2*time.Minute),
			ShipRecord{At: t0.Add(125 * time.Minute), Ship: "far-gull", Event: "stopped", Returned: true},
			[]string{"sailed_off@" + first, "returned@" + second},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := newFarDetector(t)
			x.observeFar(time.Minute, there([]ships.Ship{far("far-gull", ships.StatusUnderway)}))
			x.observeFar(3*time.Minute, there(nil, tc.firstEnd))
			x.observeFar(time.Hour, there(nil, tc.firstEnd))
			x.observeFar(121*time.Minute, there([]ships.Ship{reused(ships.StatusUnderway)}, tc.firstEnd))
			gone := there(nil, tc.firstEnd, tc.secondEnd)
			x.observeFar(126*time.Minute, gone)
			x.observeFar(3*time.Hour, gone)
			if got := x.voyageCards(); !slices.Equal(got, tc.want) {
				t.Errorf("cards = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSameNamedShipsOfTwoStationsEndingInOneSecondPostInStationOrder(t *testing.T) {
	t.Parallel()
	const other = "33333333333333333333333333333333"
	x := newFarDetector(t)
	names := []string{"far-auk", "far-gull", "far-skua", "far-tern"}
	both := func(listed bool) []CrossedStation {
		var out []CrossedStation
		for _, id := range []string{other, thereStation} {
			var list []ships.Ship
			var recs []ShipRecord
			for _, n := range names {
				if listed {
					s := far(n, ships.StatusUnderway)
					s.Station = id
					list = append(list, s)
				} else {
					recs = append(recs, cleanEnd(n, 2*time.Minute))
				}
			}
			st := there(list, recs...)
			st.ID = id
			out = append(out, st)
		}
		return out
	}
	x.observeFar(0, CrossedStation{ID: thereStation, Whole: true}, CrossedStation{ID: other, Whole: true})
	x.observeFar(time.Minute, both(true)...)
	x.observeFar(3*time.Minute, both(false)...)
	x.observeFar(time.Hour, both(false)...)
	var got, want []string
	for _, c := range servedCards(t, x.r, "home") {
		got = append(got, fmt.Sprintf("%v@%v", c["ship"], c["station"]))
	}
	for _, n := range names {
		want = append(want, n+"@"+thereStation, n+"@"+other)
	}
	if !slices.Equal(got, want) {
		t.Errorf("cards = %v, want %v", got, want)
	}
}
