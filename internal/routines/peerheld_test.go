// A routine on an issue another station's ship claims is skipped, naming the ship and its station.
package routines_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/routines"
	"github.com/jbuffin/admiral/internal/standing"
)

// wantOneSkippedPeerHeld reads the station from the record's JSON, which is what the API serves.
func (h *harness) wantOneSkippedPeerHeld(r routines.Routine) {
	h.t.Helper()
	if failed := h.ofOutcome(r, routines.Failed); len(failed) != 0 {
		h.t.Errorf("failed records = %+v, want none: another station's claim is not a failure", failed)
	}
	skipped := h.ofOutcome(r, routines.Skipped)
	if len(skipped) != 1 {
		h.t.Fatalf("skipped records = %+v (all %+v), want one", skipped, h.records(r))
	}
	b, err := json.Marshal(skipped[0])
	if err != nil {
		h.t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		h.t.Fatal(err)
	}
	if got["reason"] != "ref_has_ship" || got["held_by"] != "dory" || got["held_station"] != "Studio Mac" || got["ship"] != nil {
		h.t.Errorf("record = %s, want reason ref_has_ship, held_by dory, held_station Studio Mac and no ship", b)
	}
}

func (h *harness) refuseForPeerClaim() {
	h.ships.set(func() {
		h.ships.launch = func(int, launcher.Request) (routines.ShipRef, *launcher.Error) {
			return routines.ShipRef{}, &launcher.Error{Status: http.StatusConflict, Msg: "this issue already has a ship (dory on Studio Mac)",
				Cause: launcher.CauseIssueHeld, HeldBy: "dory", HeldStation: "Studio Mac", HeldStationID: "22222222222222222222222222222222"}
		}
	})
}

func TestAnEventOnAnIssueAnotherStationsShipClaimsIsSkippedBeforeAnyLaunch(t *testing.T) {
	h, r, _ := eventRun(t, standing.Ceiling{Level: standing.A4}, nil)
	h.sched.PeerHolder = func(string, string) (string, string, bool) { return "dory", "Studio Mac", true }
	ev := evFrom("Eng")
	ev.Ref = heldIssue
	h.sched.HandleEvent(ev)
	h.wantLaunches(0)
	h.wantOneSkippedPeerHeld(r)
}

func TestALaunchRefusedForAnotherStationsClaimIsSkippedOnEveryRunPath(t *testing.T) {
	t.Run("event", func(t *testing.T) {
		h, r, _ := eventRun(t, standing.Ceiling{Level: standing.A4}, nil)
		h.refuseForPeerClaim()
		ev := evFrom("Eng")
		ev.Ref = heldIssue
		h.sched.HandleEvent(ev)
		h.wantLaunches(1)
		h.wantOneSkippedPeerHeld(r)
	})
	t.Run("scheduled", func(t *testing.T) {
		h := newHarness(t)
		r := h.act(nil)
		h.refuseForPeerClaim()
		h.tickAt(at(0, 9, 0))
		h.wantLaunches(1)
		h.wantOneSkippedPeerHeld(r)
	})
	t.Run("accepted scheduled proposal", func(t *testing.T) {
		h := newHarness(t)
		r, rec := h.proposed(nil)
		h.refuseForPeerClaim()
		// The error only tells the accepting engineer; the record is what this checks.
		_, _ = h.sched.LaunchProposed(context.Background(), "work", r.ID, rec.ID)
		h.wantLaunches(1)
		h.wantOneSkippedPeerHeld(r)
	})
	t.Run("accepted event proposal", func(t *testing.T) {
		h := newHarness(t)
		h.withEvents(standing.PresetLimits(standing.Home))
		r := h.onRoutine(routines.AskFirst, nil)
		ev := evFrom("Eng")
		ev.Ref = heldIssue
		h.sched.HandleEvent(ev)
		rec := h.latest(r)
		if rec.Outcome != routines.Proposed {
			t.Fatalf("record = %+v, want a proposal", rec)
		}
		h.refuseForPeerClaim()
		_, _ = h.sched.LaunchProposed(context.Background(), "work", r.ID, rec.ID)
		h.wantLaunches(1)
		h.wantOneSkippedPeerHeld(r)
	})
}
