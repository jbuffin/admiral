// Auto-merge for a campaign AdmiralBot works on: recording it from the chat and switching it from the campaign page.
package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/capabilities"
)

// listedAutoMerge is each listed commitment's auto_merge by id; an absent field is off.
func listedAutoMerge(t *testing.T, r *promiseRig) map[string]bool {
	t.Helper()
	rec := r.do("GET", "/api/chat/home/commitments", "", "")
	var body struct {
		Commitments []struct {
			ID        string `json:"id"`
			AutoMerge bool   `json:"auto_merge"`
		} `json:"commitments"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("GET commitments = %d %s", rec.Code, rec.Body)
	}
	out := map[string]bool{}
	for _, c := range body.Commitments {
		out[c.ID] = c.AutoMerge
	}
	return out
}

// workOnWith posts a work-on with extra, a JSON fragment such as `,"auto_merge":true`, and answers the code and commitment id.
func workOnWith(t *testing.T, r *promiseRig, extra string) (int, string, bool) {
	t.Helper()
	rec := r.do("POST", "/api/chat/campaign-commitments", `{"reference":"acme/widgets#20","harness":"claude"`+extra+`}`, "home")
	var c struct {
		ID        string `json:"id"`
		AutoMerge bool   `json:"auto_merge"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil || c.ID == "" {
		t.Fatalf("POST campaign-commitments = %d %s", rec.Code, rec.Body)
	}
	return rec.Code, c.ID, c.AutoMerge
}

func TestAutoMergeAskedForWithTheWorkOnIsRecorded(t *testing.T) {
	t.Parallel()
	r, _ := newCampaignRig(t, "home")
	code, id, on := workOnWith(t, r, `,"auto_merge":true`)
	if code != http.StatusCreated || !on {
		t.Errorf("work-on with auto_merge = %d auto_merge %v, want 201 and true", code, on)
	}
	if !listedAutoMerge(t, r)[id] {
		t.Errorf("the listed commitment has auto-merge off, want on")
	}
}

func TestAutoMergeCanBeAskedForLaterAndARepeatWithoutItLeavesItOn(t *testing.T) {
	t.Parallel()
	r, _ := newCampaignRig(t, "home")
	_, id, _ := workOnWith(t, r, "")
	if listedAutoMerge(t, r)[id] {
		t.Fatal("auto-merge is on without being asked for")
	}

	code, again, on := workOnWith(t, r, `,"auto_merge":true`)
	if code != http.StatusOK || again != id || !on || !listedAutoMerge(t, r)[id] {
		t.Fatalf("asking later = %d id %s auto_merge %v, listed %v; want 200, %s, on", code, again, on, listedAutoMerge(t, r)[id], id)
	}

	if _, _, on := workOnWith(t, r, ""); !on || !listedAutoMerge(t, r)[id] {
		t.Errorf("a repeat that says nothing of auto-merge turned it off")
	}
}

func TestAutoMergeIsTurnedOffByAWorkOnThatSaysSo(t *testing.T) {
	t.Parallel()
	r, _ := newCampaignRig(t, "home")
	_, id, _ := workOnWith(t, r, `,"auto_merge":true`)
	if _, _, on := workOnWith(t, r, `,"auto_merge":false`); on || listedAutoMerge(t, r)[id] {
		t.Errorf("a work-on saying auto_merge false left it on")
	}
}

// An open commitment is already past the autopilot gate, so only its switch is left to set.
func TestARepeatWorkOnSetsAutoMergeWithoutTheAutopilotGate(t *testing.T) {
	t.Parallel()
	r, ff := newCampaignRig(t, "home")
	_, id, _ := workOnWith(t, r, `,"auto_merge":true`)
	err := capabilities.Open(r.home).Record("home", "claude", "2.1.300", capabilities.AutopilotGuard, capabilities.Result{At: promiseT0.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	follows := len(ff.reads())

	rec := r.do("POST", "/api/chat/campaign-commitments", `{"reference":"acme/widgets#20","auto_merge":false}`, "home")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), id) {
		t.Fatalf("repeat on an unproven harness = %d %s, want 200 with commitment %s", rec.Code, rec.Body, id)
	}
	if listedAutoMerge(t, r)[id] {
		t.Error("auto-merge is still on")
	}
	if n := len(ff.reads()); n != follows {
		t.Errorf("the repeat followed the campaign again: %v", ff.reads())
	}
}

func TestSettingAutoMergeToWhatItAlreadyIsRecordsNothing(t *testing.T) {
	t.Parallel()
	r, id, put := pageRig(t, tokenOnly)
	before := r.ledger("home")
	if rec := put(id, `{"on":false}`, "fake-token-merge"); rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	if got := r.ledger("home"); got != before {
		t.Errorf("the ledger grew:\n%s", strings.TrimPrefix(got, before))
	}
}

func tokenOnly(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Admiral-Merge-Token") != "fake-token-merge" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// pageRig is a campaign rig with one commitment, and the engineer's PUT of the campaign page's switch.
func pageRig(t *testing.T, guard func(http.Handler) http.Handler) (*promiseRig, string, func(id, body, token string) *httptest.ResponseRecorder) {
	t.Helper()
	ff := &fakeFollow{fleet: "home"}
	r := newPromiseRigWith(t, func(s *Service) {
		s.FollowCampaign, s.CampaignFleet, s.MergeGuard = ff.follow, ff.owner, guard
	})
	_, id, _ := workOnWith(t, r, "")
	return r, id, func(id, body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", "/api/chat/home/commitments/"+id+"/auto-merge", strings.NewReader(body))
		if token != "" {
			req.Header.Set("X-Admiral-Merge-Token", token)
		}
		rec := httptest.NewRecorder()
		r.mux.ServeHTTP(rec, req)
		return rec
	}
}

func TestAutoMergeIsSwitchedOnAndOffFromTheCampaignPageWithTheMergeToken(t *testing.T) {
	t.Parallel()
	r, id, put := pageRig(t, tokenOnly)
	for _, on := range []bool{true, false} {
		body, _ := json.Marshal(map[string]bool{"on": on})
		rec := put(id, string(body), "fake-token-merge")
		var got struct {
			AutoMerge *bool `json:"auto_merge"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.AutoMerge == nil || *got.AutoMerge != on {
			t.Fatalf("PUT on=%v = %d %s, want 200 with auto_merge %v", on, rec.Code, rec.Body, on)
		}
		if listedAutoMerge(t, r)[id] != on {
			t.Errorf("after PUT on=%v the listed commitment says %v", on, !on)
		}
	}
}

func TestAutoMergeSwitchRefusesWithoutTheTokenAndBadRequests(t *testing.T) {
	t.Parallel()
	r, id, put := pageRig(t, tokenOnly)
	for name, c := range map[string]struct {
		id, body, token string
		status          int
	}{
		"without the merge token": {id, `{"on":true}`, "", http.StatusForbidden},
		"an unknown commitment":   {"000000000000", `{"on":true}`, "fake-token-merge", http.StatusNotFound},
		"a body that is not JSON": {id, `on`, "fake-token-merge", http.StatusBadRequest},
		"data after the object":   {id, `{"on":true} {}`, "fake-token-merge", http.StatusBadRequest},
	} {
		rec := put(c.id, c.body, c.token)
		// the mux's own 404 is plain text: the route's refusals are JSON
		if rec.Code != c.status || (c.status == http.StatusNotFound && !json.Valid(rec.Body.Bytes())) {
			t.Errorf("%s: PUT = %d %s, want %d", name, rec.Code, rec.Body, c.status)
		}
	}
	if listedAutoMerge(t, r)[id] {
		t.Errorf("a refused request turned auto-merge on")
	}
}

func TestAutoMergeSwitchRefusesEverythingWithNoGuardWired(t *testing.T) {
	t.Parallel()
	r, id, put := pageRig(t, nil)
	if rec := put(id, `{"on":true}`, "fake-token-merge"); rec.Code != http.StatusForbidden {
		t.Errorf("PUT with no guard = %d %s, want 403", rec.Code, rec.Body)
	}
	if listedAutoMerge(t, r)[id] {
		t.Errorf("auto-merge was turned on with no guard wired")
	}
}
