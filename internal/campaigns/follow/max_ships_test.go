// A campaign's own maximum: the route, the JSON, the store and the resolved cap.
package follow

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

type maxShipsJSON struct {
	MaxShips *int `json:"max_ships"`
	Default  int  `json:"max_ships_default"`
}

func maxShipsOf(t *testing.T, r *rig, method, path string, body any) maxShipsJSON {
	t.Helper()
	code, b := r.do(method, path, body)
	var got maxShipsJSON
	if code != http.StatusOK || json.Unmarshal(b, &got) != nil {
		t.Fatalf("%s %s = %d %s, want 200 with the campaign", method, path, code, b)
	}
	return got
}

func TestACampaignsMaximumOverridesTheStationDefaultUntilCleared(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	path := "/api/campaigns/" + c.ID

	if got := maxShipsOf(t, r, "GET", path, nil); got.MaxShips != nil || got.Default != 3 {
		t.Errorf("unset campaign shows %+v, want no value of its own and default 3", got)
	}
	if got := r.svc.Snapshot(c.ID).MaxShips; got != 3 {
		t.Errorf("resolved cap = %d, want the default 3", got)
	}
	for _, own := range []int{1, 100} {
		got := maxShipsOf(t, r, "PUT", path+"/max-ships", map[string]any{"max_ships": own})
		if got.MaxShips == nil || *got.MaxShips != own || got.Default != 3 {
			t.Errorf("PUT %d answered %+v", own, got)
		}
		if got := r.svc.Snapshot(c.ID).MaxShips; got != own {
			t.Errorf("resolved cap = %d, want the campaign's %d", got, own)
		}
	}
	if got := maxShipsOf(t, r, "PUT", path+"/max-ships", map[string]any{"max_ships": nil}); got.MaxShips != nil {
		t.Errorf("after clearing = %+v, want no value of its own", got)
	}
	if got := r.svc.Snapshot(c.ID).MaxShips; got != 3 {
		t.Errorf("resolved cap after clearing = %d, want 3", got)
	}
}

func TestAStoredMaximumOutsideOneToAHundredFollowsTheDefault(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	for _, bad := range []int{0, -1, 101} {
		if err := r.svc.Store.SetMaxShips(c.ID, &bad); err != nil {
			t.Fatal(err)
		}
		if got := r.svc.Snapshot(c.ID).MaxShips; got != 3 {
			t.Errorf("stored %d resolves to %d, want the default 3", bad, got)
		}
	}
}

func TestACampaignsMaximumSurvivesAReopenedStore(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	maxShipsOf(t, r, "PUT", "/api/campaigns/"+c.ID+"/max-ships", map[string]any{"max_ships": 5})
	r.idle()
	again, err := OpenStore(r.storeHome)
	if err != nil {
		t.Fatal(err)
	}
	f, ok := again.Get(c.ID)
	if !ok || f.MaxShips == nil || *f.MaxShips != 5 {
		t.Errorf("reopened campaign %+v, want max ships 5", f.MaxShips)
	}
}

func TestACampaignsMaximumRefusesWhatIsOutsideOneToAHundred(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	for _, bad := range []any{0, 101, -1, "5", 2.5} {
		code, b := r.do("PUT", "/api/campaigns/"+c.ID+"/max-ships", map[string]any{"max_ships": bad})
		if code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
			t.Errorf("max_ships %v = %d %s, want 400 or 422", bad, code, b)
		}
	}
}

func TestACampaignsMaximumOnAnUnknownCampaignIsNotFound(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	code, b := r.do("PUT", "/api/campaigns/nope/max-ships", map[string]any{"max_ships": 5})
	if code != http.StatusNotFound || !strings.Contains(string(b), "no such campaign") {
		t.Errorf("= %d %s, want 404 no such campaign", code, b)
	}
}
