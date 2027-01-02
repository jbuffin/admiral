package ships

// What the relay asks of this station for AdmiralBot's launch on another one.

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
)

func TestALaunchToAnotherStationRefusesClosedLinksAsALocalOneDoes(t *testing.T) {
	t.Parallel()
	s := claimRig(t).s
	seedItems(s)
	const unknown = "https://github.com/acme/widgets/pull/99"
	lerr, _ := s.ClosedLinks(context.Background(), "work", []string{"see " + mergedItemPR}, nil)
	if lerr == nil || lerr.Status != http.StatusConflict || lerr.Cause != launcher.CauseClosedURLs ||
		!strings.Contains(lerr.Msg, "nothing was launched") || !strings.Contains(lerr.Msg, mergedItemPR+" (merged)") {
		t.Errorf("ClosedLinks = %+v, want the local launch's closed-link refusal", lerr)
	}
	lerr, unchecked := s.ClosedLinks(context.Background(), "work", []string{"see " + mergedItemPR + " and " + unknown}, []string{mergedItemPR})
	if lerr != nil || len(unchecked) != 1 || unchecked[0].URL != unknown || unchecked[0].Reason == "" {
		t.Errorf("ClosedLinks = %+v, %+v; want the known link let through and the unknown one reported", lerr, unchecked)
	}
}

func TestALaunchOnAnotherStationPostsTheSameLineALocalOneWould(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		kind  string
		skill launcher.Skill
		scout bool
	}{
		{"quick_ship", launcher.Skill{Kind: "none"}, false},
		{"scout", launcher.Skill{Kind: "none"}, true},
		{"commodore", launcher.Skill{Kind: "commodore"}, false},
		{"wayfinder", launcher.Skill{Kind: "skill", Name: "wayfinder"}, false},
	} {
		caught := &lineCatcher{}
		s := &Service{PostLaunchLine: caught.post}
		s.PostChatLaunch(launcher.Request{Fleet: "work", Skill: c.skill, Scout: c.scout, Reason: "to look", Text: "look"},
			launcher.ChatShip{Session: "saltpaw", Name: "Saltpaw", Title: "Torn sail", FirstLaunched: "2026-12-31T10:00:00Z", Station: thereID})
		fleets, lines := caught.got()
		want := LaunchLine{Ship: "saltpaw", Name: "Saltpaw", Title: "Torn sail", FirstLaunched: "2026-12-31T10:00:00Z", Kind: c.kind, Reason: "to look", Text: "look", Station: thereID}
		if len(lines) != 1 || fleets[0] != "work" || lines[0] != want {
			t.Errorf("%s: posted %v %+v, want work %+v", c.kind, fleets, lines, want)
		}
	}
}

func TestAnOrderClaimForAdmiralBotNamesAnotherFleetsShipByItsFleetAlone(t *testing.T) {
	t.Parallel()
	ask := func(byFleet string) launcher.OrderAsk {
		return launcher.OrderAsk{Source: "s", OrderID: "o1", Station: thereID, StationName: "Studio Mac", ByFleet: byFleet}
	}
	for name, hold := range map[string]func(t *testing.T, f *mooredFixture){
		"a ship on the order": func(t *testing.T, f *mooredFixture) {
			err := moor.Write(f.home, moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "work", Harness: "claude",
				Source: "s", OrderID: "o1", MooredAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
		},
		"a ship on the order's issue": func(t *testing.T, f *mooredFixture) {
			f.s.Orders = issueOrder{}
			ownClaim(t, f, keyIssueA)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := claimRig(t)
			f.s.Orders = &sourceOrders{}
			hold(t, f)
			_, other := f.s.ClaimOrder(ask("home"))
			if other == nil || !strings.Contains(other.Msg, "a ship in fleet ") || strings.Contains(other.Msg, "Saltpaw") {
				t.Errorf("ClaimOrder for fleet home = %+v, want the holder named by its fleet alone", other)
			}
			_, own := f.s.ClaimOrder(ask("work"))
			if own == nil || !strings.Contains(own.Msg, "Saltpaw") {
				t.Errorf("ClaimOrder for fleet work = %+v, want its own ship named", own)
			}
		})
	}
}
