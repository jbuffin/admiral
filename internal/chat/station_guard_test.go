package chat

// A paired station switches a campaign's auto-merge without a merge token, since that station already guarded its own engineer.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPairedStationNeedsNoMergeTokenToSwitchACampaignsAutoMerge(t *testing.T) {
	t.Parallel()
	ff := &fakeFollow{fleet: "home"}
	var svc *Service
	r := newPromiseRigWith(t, func(s *Service) {
		s.FollowCampaign, s.CampaignFleet, s.MergeGuard = ff.follow, ff.owner, tokenOnly
		svc = s
	})
	_, id, _ := workOnWith(t, r, "")
	// Wired after the routes are registered, as the guard may be.
	svc.StationOf = func(r *http.Request) string { return r.Header.Get("X-Test-Station") }
	put := func(station string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", "/api/chat/home/commitments/"+id+"/auto-merge", strings.NewReader(`{"on":true}`))
		if station != "" {
			req.Header.Set("X-Test-Station", station)
		}
		rec := httptest.NewRecorder()
		r.mux.ServeHTTP(rec, req)
		return rec
	}
	if rec := put(""); rec.Code != http.StatusForbidden || listedAutoMerge(t, r)[id] {
		t.Errorf("no station and no token = %d %s, want 403 and auto-merge off", rec.Code, rec.Body)
	}
	if rec := put("station-b"); rec.Code != http.StatusOK || !listedAutoMerge(t, r)[id] {
		t.Errorf("a station's switch = %d %s, want 200 and auto-merge on", rec.Code, rec.Body)
	}
}
