package chat

// A crossed ship belongs to its launching fleet: the fleet it runs in on this station stands back, and the launching fleet's AdmiralBot can promise on it.

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/ships"
)

const (
	hereStation  = "11111111111111111111111111111111"
	thereStation = "22222222222222222222222222222222"
)

// crossed is a ship of the fleet it runs in here that another station's fleet launched.
func crossed(s ships.Ship, launchingStation, launchingFleet string) ships.Ship {
	s.LaunchingStation, s.LaunchingFleet = launchingStation, launchingFleet
	return s
}

func TestTheRunningFleetPostsNoShipCardForACrossedShipWhileItsOwnShipsStillGetOne(t *testing.T) {
	t.Parallel()
	x := seeded(t)
	x.observe(time.Minute, []ships.Ship{
		crossed(moored("far-gull", "work", pr7), thereStation, "alpha"),
		moored("calm-otter", "work", pr7),
	})
	x.wantResults("work", "moored")
	if c := shipCardsIn(t, x.r, "work"); len(c) != 1 || c[0].Ship != "calm-otter" {
		t.Errorf("work's ship cards = %+v, want only calm-otter's", c)
	}
	x.wantResults("alpha")
}

func TestTheRunningFleetPostsNoNeedCardForACrossedShipThatNeedsTheEngineer(t *testing.T) {
	r := newNeedRig(t)
	r.setShips(
		crossed(needing("far-gull", "work", "stop", "t-far"), thereStation, "alpha"),
		needing("calm-otter", "work", "stop", "t-near"),
	)
	r.start()
	r.stopCardFor("work", "calm-otter")
	if got := r.cardsFor("work", "far-gull"); len(got) != 0 {
		t.Errorf("work's chat holds %d need cards for the crossed ship, want none", len(got))
	}
}

func TestTheRunningFleetsBriefOmitsACrossedShipItsOwnShipsStay(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	r.set(func() {
		r.ships = []ships.Ship{
			crossed(ships.Ship{Session: "s1", Name: "far-gull", Fleet: "work", Status: ships.StatusNeedsYou, Reason: "stop"}, thereStation, "alpha"),
			{Session: "s2", Name: "calm-otter", Fleet: "work", Status: ships.StatusNeedsYou, Reason: "stop"},
		}
	})
	r.post(t, "/api/chat/notes", `{"text":"anchor"}`, "work")
	r.Tick()
	got := r.brief("work")
	if !strings.Contains(got, "calm-otter") || strings.Contains(got, "far-gull") {
		t.Errorf("work's brief should name calm-otter and not far-gull:\n%s", got)
	}
}

// crossedRig is the launching station: fleet home is the launching fleet, and the relayed list holds what ran elsewhere.
func crossedRig(t *testing.T, relayed ...ships.Ship) *promiseRig {
	t.Helper()
	return newPromiseRigWith(t, func(s *Service) {
		s.StationID = hereStation
		s.StationShips = func() []ships.Ship { return relayed }
	})
}

func farShip(session, launchingStation, launchingFleet string) ships.Ship {
	return crossed(ships.Ship{Session: session, Name: session, Fleet: "work", Station: thereStation, Launched: "2026-11-12T06:00:00Z"}, launchingStation, launchingFleet)
}

func TestTheLaunchingFleetsAdmiralBotCanPromiseOnACrossedShipSailing(t *testing.T) {
	t.Parallel()
	r := crossedRig(t, farShip("far-gull", hereStation, "home"))
	rec := r.do("POST", "/api/chat/commitments", r.body(`{"kind":"ship_anchored","subject":"far-gull"}`, "remind", ""), "home")
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST ship_anchored on a crossed ship = %d %s, want 201", rec.Code, rec.Body)
	}
	if got := r.list(t, "home"); len(got) != 1 || got[0].Trigger.Subject != "far-gull" || got[0].Trigger.Station != thereStation {
		t.Errorf("home lists %+v, want the one commitment on far-gull, recording the station it runs on", got)
	}
}

func TestAShipSailedPromiseOnACrossedShipIsRefusedAndSaysWhy(t *testing.T) {
	t.Parallel()
	r := crossedRig(t, farShip("far-gull", hereStation, "home"))
	rec := r.do("POST", "/api/chat/commitments", r.body(`{"kind":"ship_sailed","subject":"far-gull"}`, "remind", ""), "home")
	if rec.Code < 400 || rec.Code >= 500 || !strings.Contains(rec.Body.String(), "another station") || !strings.Contains(rec.Body.String(), "sailed") {
		t.Errorf("POST ship_sailed on a crossed ship = %d %s, want a 4xx saying sailed isn't supported yet for a ship on another station", rec.Code, rec.Body)
	}
	if got := r.list(t, "home"); len(got) != 0 {
		t.Errorf("home lists %+v, want nothing stored", got)
	}
}

func TestAPromiseOnAShipTheFleetDidNotLaunchIsRefused(t *testing.T) {
	t.Parallel()
	for name, far := range map[string]ships.Ship{
		"another fleet's crossed ship":                                   farShip("far-gull", hereStation, "other"),
		"another station's crossed ship":                                 farShip("far-gull", "33333333333333333333333333333333", "home"),
		"a ship no one crossed":                                          farShip("far-gull", "", ""),
		"a fleet launched ship that only shares the running fleet's key": farShip("far-gull", thereStation, "work"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// The control is home's own crossing, so the refusal below can't pass for a list that holds nothing.
			r := crossedRig(t, far, farShip("ours", hereStation, "home"))
			if rec := r.do("POST", "/api/chat/commitments", r.body(`{"kind":"ship_anchored","subject":"ours"}`, "remind", ""), "home"); rec.Code != http.StatusCreated {
				t.Fatalf("POST on its own crossed ship = %d %s, want 201", rec.Code, rec.Body)
			}
			if rec := r.do("POST", "/api/chat/commitments", r.body(`{"kind":"ship_anchored","subject":"far-gull"}`, "remind", ""), "home"); rec.Code < 400 || rec.Code >= 500 {
				t.Errorf("POST on %s = %d %s, want a 4xx", name, rec.Code, rec.Body)
			}
		})
	}
}

func TestTheRunningFleetCannotPromiseOnItsOwnCrossedShip(t *testing.T) {
	t.Parallel()
	r := newPromiseRigWith(t, func(s *Service) {
		s.StationID = thereStation
		local := s.Ships
		s.Ships = func() []ships.Ship {
			return append(local(), crossed(ships.Ship{Session: "far-gull", Fleet: "work", Launched: "2026-11-12T06:00:00Z"}, hereStation, "alpha"))
		}
	})
	if rec := r.do("POST", "/api/chat/commitments", r.body(`{"kind":"ship_anchored","subject":"far-gull"}`, "remind", ""), "work"); rec.Code < 400 || rec.Code >= 500 {
		t.Errorf("POST ship_anchored on the running fleet's crossed ship = %d %s, want a 4xx: the ship is alpha's", rec.Code, rec.Body)
	}
}

func TestTheRunningFleetQueuesNoReportTurnForACrossedShipThatAnchors(t *testing.T) {
	t.Parallel()
	x := newReporting(t)
	far := crossed(launchedBy(quickBot("far-gull"), "chat:m1"), thereStation, "alpha")
	x.observe(time.Minute, []ships.Ship{far})
	anchored := far
	anchored.Status = ships.StatusAnchored
	x.observe(2*time.Minute, []ships.Ship{anchored})
	x.control(3 * time.Minute)
	x.want("control-gull:anchored")
}
