// Tests of the route that rewrites the campaigns' list order.

package follow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/testexe"
)

// listed seeds campaigns A to E: B is another fleet's and C has ended.
func listed(t *testing.T) (*rig, map[string]string) {
	t.Helper()
	r := newRig(t, fixtureTree())
	ids := map[string]string{}
	for i, name := range []string{"A", "B", "C", "D", "E"} {
		fleet := "work"
		if name == "B" {
			fleet = "home"
		}
		f, _, err := r.svc.Store.Follow(Followed{URL: fmt.Sprintf("https://github.com/acme/widgets/issues/%d", 50+i), Fleet: fleet, FollowedAt: time.Unix(1000, 0).UTC()})
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = f.ID
	}
	if err := r.svc.Store.Unfollow(ids["C"], time.Unix(2000, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	return r, ids
}

// names reads a campaigns answer back as the seeded letters, in the order served.
func names(t *testing.T, body []byte, ids map[string]string) string {
	t.Helper()
	var got struct{ Campaigns []campaignJSON }
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("campaigns JSON: %v\n%s", err, body)
	}
	out := ""
	for _, c := range got.Campaigns {
		for name, id := range ids {
			if id == c.ID {
				out += name
			}
		}
	}
	return out
}

func served(t *testing.T, r *rig, ids map[string]string) string {
	t.Helper()
	code, body := r.do("GET", "/api/campaigns", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/campaigns = %d %s", code, body)
	}
	return names(t, body, ids)
}

func TestReorderRefillsOnlyTheSentCampaignsSlotsAndAnswersTheWholeList(t *testing.T) {
	t.Parallel()
	r, ids := listed(t)
	// The ?ended filter is not read: the answer always holds every campaign.
	code, body := r.do("PUT", "/api/campaigns/order?ended=false", map[string]any{"ids": []string{ids["E"], ids["A"], ids["D"]}})
	if code != http.StatusOK {
		t.Fatalf("PUT /api/campaigns/order = %d %s, want 200", code, body)
	}
	if got := names(t, body, ids); got != "EBCAD" {
		t.Errorf("answered list = %s, want EBCAD", got)
	}
	_, list := r.do("GET", "/api/campaigns", nil)
	var answered, listedBody any
	if err := json.Unmarshal(body, &answered); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(list, &listedBody); err != nil {
		t.Fatal(err)
	}
	if got := names(t, list, ids); got != "EBCAD" {
		t.Errorf("GET /api/campaigns after the reorder = %s, want EBCAD", got)
	}
	if !reflect.DeepEqual(answered, listedBody) {
		t.Errorf("PUT answered %s, want the same items as GET /api/campaigns: %s", body, list)
	}
}

func TestReorderRefusesABadListWithA400AndKeepsTheListOrder(t *testing.T) {
	t.Parallel()
	r, ids := listed(t)
	body := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}
	list := func(l ...string) string { return body(map[string]any{"ids": l}) }
	for _, c := range []struct{ name, body string }{
		{"invalid JSON", "{"},
		{"missing ids", "{}"},
		{"empty ids", list()},
		{"a duplicate id", list(ids["D"], ids["A"], ids["D"])},
		{"an unknown id", list(ids["D"], "nope")},
		{"ids of two fleets", list(ids["B"], ids["A"])},
	} {
		w := httptest.NewRecorder()
		r.mux.ServeHTTP(w, httptest.NewRequest("PUT", "/api/campaigns/order", strings.NewReader(c.body)))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: PUT = %d %s, want 400", c.name, w.Code, w.Body)
		}
		if got := served(t, r, ids); got != "ABCDE" {
			t.Errorf("%s: list = %s, want ABCDE kept", c.name, got)
		}
	}
}

func TestReorderThatCannotBeSavedAnswers500AndKeepsTheListOrder(t *testing.T) {
	t.Parallel()
	r, ids := listed(t)
	dir := filepath.Dir(r.svc.Store.path)
	if err := testexe.ChmodDir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testexe.ChmodDir(dir, 0o700) })
	code, body := r.do("PUT", "/api/campaigns/order", map[string]any{"ids": []string{ids["E"], ids["A"]}})
	if code != http.StatusInternalServerError {
		t.Errorf("PUT with an unwritable home = %d %s, want 500", code, body)
	}
	if got := served(t, r, ids); got != "ABCDE" {
		t.Errorf("list after a failed save = %s, want ABCDE", got)
	}
}
