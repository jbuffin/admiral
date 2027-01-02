package follow

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/ships"
)

// countClaims supplies both claim maps, empty, and counts how often each is taken.
func (r *rig) countClaims() (own, group *atomic.Int32) {
	own, group = new(atomic.Int32), new(atomic.Int32)
	r.svc.Claims = func() map[string]string { own.Add(1); return nil }
	r.svc.GroupClaims = func() map[string]ships.Holder { group.Add(1); return nil }
	return own, group
}

func TestTheCampaignListTakesTheClaimsOncePerRequestHoweverManyCampaigns(t *testing.T) {
	t.Parallel()
	one := func(t *testing.T) (*rig, []string) {
		r := newRig(t, fixtureTree())
		f, _, err := r.svc.Store.Follow(Followed{URL: rootURL, Fleet: "work", FollowedAt: time.Unix(1000, 0).UTC()})
		if err != nil {
			t.Fatal(err)
		}
		return r, []string{f.ID}
	}
	several := func(t *testing.T) (*rig, []string) {
		r, ids := listed(t)
		return r, []string{ids["E"], ids["A"]}
	}
	for name, seed := range map[string]func(*testing.T) (*rig, []string){"one campaign": one, "several": several} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, order := seed(t)
			own, group := r.countClaims()
			for _, req := range []struct {
				method, path string
				body         any
			}{{"GET", "/api/campaigns", nil}, {"PUT", "/api/campaigns/order", map[string]any{"ids": order}}} {
				own.Store(0)
				group.Store(0)
				if code, body := r.do(req.method, req.path, req.body); code != http.StatusOK {
					t.Fatalf("%s %s = %d %s", req.method, req.path, code, body)
				}
				if o, g := own.Load(), group.Load(); o != 1 || g != 1 {
					t.Errorf("%s %s took Claims %d times and GroupClaims %d times, want 1 of each", req.method, req.path, o, g)
				}
			}
		})
	}
}

func (r *rig) serveWith(ctx context.Context, method, path, body string) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	r.mux.ServeHTTP(httptest.NewRecorder(), req.WithContext(ctx))
}

func TestACampaignListWhoseClientLeavesStopsBeingBuilt(t *testing.T) {
	t.Parallel()
	t.Run("while the first campaign is built", func(t *testing.T) {
		t.Parallel()
		r, _ := listed(t)
		ctx, leave := context.WithCancel(t.Context())
		built := 0 // Commitment is asked once for each campaign built
		r.svc.Commitment = func(string, string) (CampaignCommitment, bool) {
			built++
			leave()
			return CampaignCommitment{}, false
		}
		r.serveWith(ctx, "GET", "/api/campaigns", "")
		if built != 1 {
			t.Errorf("built %d campaigns, want only the one under way when the client left", built)
		}
	})
	t.Run("before it starts", func(t *testing.T) {
		t.Parallel()
		r, ids := listed(t)
		own, group := r.countClaims()
		gone, leave := context.WithCancel(t.Context())
		leave()
		r.serveWith(gone, "GET", "/api/campaigns", "")
		order, _ := json.Marshal(map[string]any{"ids": []string{ids["E"], ids["A"]}})
		r.serveWith(gone, "PUT", "/api/campaigns/order", string(order))
		if o, g := own.Load(), group.Load(); o != 0 || g != 0 {
			t.Errorf("took Claims %d times and GroupClaims %d times for a client already gone, want none", o, g)
		}
		var saved []string
		for _, f := range r.svc.Store.List() {
			saved = append(saved, f.ID)
		}
		if want := []string{ids["E"], ids["B"], ids["C"], ids["D"], ids["A"]}; !slices.Equal(saved, want) {
			t.Errorf("order kept = %v, want %v: a gone client's reorder is still saved", saved, want)
		}
	})
}

func TestEachCampaignInTheListEqualsItsOwnPageWithoutTheTree(t *testing.T) {
	t.Parallel()
	r := newRig(t, sliceTree())
	first := r.follow(rootURL)
	r.gh.set(iss{num: 60, labels: []string{"wayfinder:map"}, kids: []iss{
		{num: 61, labels: []string{"ready-for-agent"}},
		{num: 62, labels: []string{"ready-for-agent"}},
	}})
	second := r.follow(issURL(60))

	key := func(num int) string {
		k, ok := ships.ClaimKey(issURL(num))
		if !ok {
			t.Fatalf("no claim key for %s", issURL(num))
		}
		return k
	}
	peer := func(name, status string) ships.Holder {
		return ships.Holder{Ship: ships.Ship{Name: name, Status: status}, Station: "Studio Mac"}
	}
	r.svc.Claims = func() map[string]string { return map[string]string{key(31): "Marlin", key(33): "Skate"} }
	r.svc.GroupClaims = func() map[string]ships.Holder {
		return map[string]ships.Holder{
			key(31): {Ship: ships.Ship{Name: "Marlin"}},
			key(33): {Ship: ships.Ship{Name: "Skate", Status: ships.StatusLost}},
			key(32): peer("Dory", ships.StatusUnderway),
			key(37): peer("Wrasse", ships.StatusLost),
			key(61): peer("Blenny", ships.StatusUnderway),
		}
	}

	read := func(path string, into any) {
		t.Helper()
		code, body := r.do("GET", path, nil)
		if err := json.Unmarshal(body, into); err != nil || code != http.StatusOK {
			t.Fatalf("GET %s = %d %s: %v", path, code, body, err)
		}
	}
	var list struct{ Campaigns []map[string]any }
	read("/api/campaigns", &list)
	if len(list.Campaigns) != 2 {
		t.Fatalf("list holds %d campaigns, want 2", len(list.Campaigns))
	}
	// Own, peer and lost claims all count: 31, 32, 33 and 37 in the first, 61 in the second.
	for i, want := range []struct {
		id       string
		underway float64
	}{{first.ID, 4}, {second.ID, 1}} {
		got := list.Campaigns[i]
		var page map[string]any
		read("/api/campaigns/"+want.id, &page)
		delete(got, "root")
		delete(page, "root")
		if !reflect.DeepEqual(got, page) {
			t.Errorf("campaign %d in the list = %v, want its own page's %v", i, got, page)
		}
		counts, _ := got["counts"].(map[string]any)
		if counts["underway"] != want.underway {
			t.Errorf("campaign %d counts = %v, want %v underway", i, counts, want.underway)
		}
	}
}
