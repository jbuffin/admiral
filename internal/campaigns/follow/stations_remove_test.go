package follow

// A child whose ship was on a removed station stays off the board if it has a pull request.

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/ships"
)

func TestOnlyARemovedStationsChildWithoutAPullRequestCanBeLaunchedAgain(t *testing.T) {
	t.Parallel()
	const studio = "22222222222222222222222222222222"
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	withPR, _ := ships.ClaimKey(issURL(21))
	without, _ := ships.ClaimKey(issURL(24))
	holder := func(name string, prs ...moor.PR) ships.Holder {
		return ships.Holder{Ship: ships.Ship{Name: name, Session: name, Fleet: "work", PRs: prs}, Station: "Studio Mac", StationID: studio}
	}
	r.svc.GroupClaims = func() map[string]ships.Holder {
		return map[string]ships.Holder{
			withPR:  holder("dory", moor.PR{URL: "https://github.com/acme/widgets/pull/40", State: "OPEN"}),
			without: holder("nemo"),
		}
	}

	if err := r.svc.KeepStationPRs(studio); err != nil {
		t.Fatal(err)
	}
	r.svc.GroupClaims = nil

	check := func(when string) {
		t.Helper()
		code, body := r.do("GET", "/api/campaigns/"+c.ID, nil)
		var got struct{ Root peerNode }
		if code != http.StatusOK || json.Unmarshal(body, &got) != nil {
			t.Fatalf("GET campaign = %d %s", code, body)
		}
		orders := r.svc.Snapshot(c.ID).Orders
		if n := got.Root.child(issURL(24)); n == nil || n.Status != "ready" {
			t.Errorf("%s, child 24 without a pull request = %+v, want ready", when, n)
		}
		if _, ok := orders[issURL(24)]; !ok {
			t.Errorf("%s, child 24 has no order", when)
		}
		n := got.Root.child(issURL(21))
		if n == nil || n.Status == "ready" || n.Status == "claimed-no-ship" {
			t.Errorf("%s, child 21 with a pull request = %+v, want neither ready nor unclaimed", when, n)
		}
		if _, ok := orders[issURL(21)]; ok {
			t.Errorf("%s, child 21 is still offered to launch", when)
		}
	}
	check("after the removal")

	store, err := OpenStore(r.storeHome)
	if err != nil {
		t.Fatal(err)
	}
	r.svc.Store = store
	check("after a restart")
}
