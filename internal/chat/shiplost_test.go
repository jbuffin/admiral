// A ship listed as lost posts one Lost card in its fleet's chat.
package chat

import (
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/ships"
)

// lostEnd is what a loss writes: an ended record that is neither clean nor failed.
var lostEnd = ShipRecord{At: t0.Add(2 * time.Minute), Ship: "calm-otter", Event: "ended"}

func TestALostShipPostsOneLostCardAlsoOverARestartAndDismiss(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	up := ship("calm-otter", "work", ships.StatusUnderway)
	lost := ship("calm-otter", "work", ships.StatusLost)
	x.observe(time.Minute, []ships.Ship{up})
	x.restart()
	x.observe(2*time.Minute, []ships.Ship{lost}, lostEnd)
	x.wantResults("work", "lost")
	x.wantResults("home")

	x.restart()
	x.observe(5*time.Minute, []ships.Ship{lost}, lostEnd)
	x.observe(6*time.Minute, nil, lostEnd, ShipRecord{At: t0.Add(5 * time.Minute), Ship: "calm-otter", Event: "dismissed"})
	x.observe(7*time.Minute, nil, lostEnd)
	x.wantResults("work", "lost")
}

func TestAShipLostASecondTimePostsASecondCard(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	up := ship("calm-otter", "work", ships.StatusUnderway)
	lost := ship("calm-otter", "work", ships.StatusLost)
	x.observe(time.Minute, []ships.Ship{up})
	x.observe(2*time.Minute, []ships.Ship{lost}, lostEnd)
	x.observe(3*time.Minute, []ships.Ship{up}, lostEnd)
	x.observe(4*time.Minute, []ships.Ship{lost}, lostEnd, ShipRecord{At: t0.Add(4 * time.Minute), Ship: "calm-otter", Event: "ended"})
	x.wantResults("work", "lost", "lost")
}

func TestALossQueuesNoReportTurn(t *testing.T) {
	t.Parallel()
	x := newReporting(t)
	x.observe(time.Minute, []ships.Ship{quickBot("calm-otter")})
	x.observe(2*time.Minute, []ships.Ship{withStatus(quickBot("calm-otter"), ships.StatusLost)}, lostEnd)
	x.control(3 * time.Minute)
	x.wantResults("work", "lost", "anchored")
	x.want("control-gull:anchored")
}

func TestALostScoutDoesNotHoldItsGroupsReport(t *testing.T) {
	t.Parallel()
	g := newGrouping(t)
	a, b := botScout("scout-a", turnOne), botScout("scout-b", turnOne)
	g.observe(time.Minute, []ships.Ship{a, b})
	a.Status = ships.StatusLost
	gone := ShipRecord{At: at(2 * time.Minute), Ship: "scout-a", Event: "ended"}
	g.observe(2*time.Minute, []ships.Ship{a, b}, gone)
	ends := join([]ShipRecord{gone}, sailedOff("scout-b", 4*time.Minute))
	g.observe(5*time.Minute, []ships.Ship{a}, ends...)
	g.observe(6*time.Minute, []ships.Ship{a}, ends...)
	dismissed := join(ends, []ShipRecord{{At: at(7 * time.Minute), Ship: "scout-a", Event: "dismissed"}})
	g.observe(7*time.Minute, nil, dismissed...)
	g.observe(8*time.Minute, nil, dismissed...)
	g.wantResults("work", "lost", "sailed_off")
	g.wantTurns("scout-a+scout-b<-scout-b:sailed_off")
}

func TestOnlyAResumeThatStartedItsConversationMakesALaterLossNews(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		started bool
		want    []string
	}{
		{"it ended before its conversation started", false, []string{"lost"}},
		{"it started and was lost again", true, []string{"lost", "lost"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x := seeded(t)
			up := ship("calm-otter", "work", ships.StatusUnderway)
			resuming, lost := up, ship("calm-otter", "work", ships.StatusLost)
			resuming.Resuming = true
			woken := ShipRecord{At: t0.Add(3 * time.Minute), Ship: "calm-otter", Event: "woken"}
			x.observe(time.Minute, []ships.Ship{up})
			x.observe(2*time.Minute, []ships.Ship{lost}, lostEnd)
			x.observe(3*time.Minute, []ships.Ship{resuming}, lostEnd, woken)
			if tc.started {
				x.observe(4*time.Minute, []ships.Ship{up}, lostEnd, woken)
			}
			x.observe(5*time.Minute, []ships.Ship{lost}, lostEnd, woken, ShipRecord{At: t0.Add(5 * time.Minute), Ship: "calm-otter", Event: "ended"})
			x.wantResults("work", tc.want...)
		})
	}
}
