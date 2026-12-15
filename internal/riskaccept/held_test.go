// Accepting with launch_held records the risks, replays the held launches and answers one result each.
package riskaccept_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/jbuffin/admiral/internal/riskaccept"
)

type replay struct {
	calls   []string
	results []riskaccept.HeldResult
	// recordedAtCall is whether the risks were already accepted when the replay ran.
	recordedAtCall []bool
	order          *[]string
}

func withReplay(t *testing.T, s *riskaccept.Service, results ...riskaccept.HeldResult) *replay {
	t.Helper()
	r := &replay{results: results, order: &[]string{}}
	s.LaunchHeld = func(_ context.Context, fleet, harness, platform string) []riskaccept.HeldResult {
		r.calls = append(r.calls, fleet+"/"+harness+"/"+platform)
		*r.order = append(*r.order, "launch")
		st, err := s.Store.State(fleet, harness, platform)
		r.recordedAtCall = append(r.recordedAtCall, err == nil && st.Record != nil)
		return r.results
	}
	s.Accepted = func(fleet, harness, platform string) { *r.order = append(*r.order, "accepted") }
	return r
}

var twoResults = []riskaccept.HeldResult{
	{Key: "trigger:t1", What: "Nightly sweep", Outcome: riskaccept.OutcomeStarted, Ship: "saltpaw"},
	{Key: "trigger:t2", What: "Weekly digest", Outcome: riskaccept.OutcomeRefused, Message: "quota: 5-hour window is full"},
}

func TestAcceptingWithLaunchHeldRecordsThenReplaysOnceThenClosesAndAnswersEachLaunch(t *testing.T) {
	s := service(t.TempDir(), "darwin")
	r := withReplay(t, s, twoResults...)
	got := decode[struct {
		Fleet, Harness, Platform string
		Record                   *struct{ IDs []string }
		Held                     []riskaccept.HeldResult
	}](t, write(s, "POST", coPath, `{"ids":["guard-unchecked","writer-no-sandbox","readonly-git-output","advisor-not-consulted","role-is-label"],"launch_held":true}`))
	if !reflect.DeepEqual(r.calls, []string{"work/copilot/darwin"}) {
		t.Fatalf("replay calls = %v, want one for work/copilot/darwin", r.calls)
	}
	if !reflect.DeepEqual(r.recordedAtCall, []bool{true}) {
		t.Errorf("risks recorded when the replay ran = %v, want true (the replay launches only once accepted)", r.recordedAtCall)
	}
	if !reflect.DeepEqual(*r.order, []string{"launch", "accepted"}) {
		t.Errorf("order = %v, want the replay before Accepted closes the item", *r.order)
	}
	if got.Record == nil || got.Fleet != "work" || !reflect.DeepEqual(got.Held, twoResults) {
		t.Errorf("answer = %+v, want the entry plus held %+v", got, twoResults)
	}
}

func TestAcceptingWithoutLaunchHeldReplaysNothingAndAnswersNoHeldList(t *testing.T) {
	s := service(t.TempDir(), "darwin")
	r := withReplay(t, s, twoResults...)
	// Positive first: the same accept with launch_held does replay, so the negative below runs on a live path.
	write(s, "POST", coPath, `{"ids":["guard-unchecked","writer-no-sandbox","readonly-git-output","advisor-not-consulted","role-is-label"],"launch_held":true}`)
	if len(r.calls) != 1 {
		t.Fatalf("calls = %v after launch_held, want 1", r.calls)
	}
	rec := write(s, "POST", coPath, coBody)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 1 || raw["held"] != nil {
		t.Errorf("calls = %v, held = %s, want no replay and no held key without launch_held", r.calls, raw["held"])
	}
}

func TestLaunchHeldWithoutTheMergeTokenIsRefusedAndNothingIsRecordedOrReplayed(t *testing.T) {
	s := service(t.TempDir(), "darwin")
	r := withReplay(t, s, twoResults...)
	body := `{"ids":["guard-unchecked","writer-no-sandbox","readonly-git-output","advisor-not-consulted","role-is-label"],"launch_held":true}`
	write(s, "POST", coPath, body)
	if len(r.calls) != 1 {
		t.Fatalf("calls = %v with the token, want 1", r.calls)
	}
	s2 := service(t.TempDir(), "darwin")
	r2 := withReplay(t, s2, twoResults...)
	if rec := send(s2, "POST", coPath, body); rec.Code != http.StatusForbidden {
		t.Errorf("status %d without the token, want 403", rec.Code)
	}
	if len(r2.calls) != 0 {
		t.Errorf("replay calls = %v without the token, want none", r2.calls)
	}
	if e := find(t, s2, "work", "copilot", "darwin"); e.Record != nil {
		t.Errorf("record = %+v without the token, want none", e.Record)
	}
}

func TestLaunchHeldWithIdsOffTheListIsA400AndReplaysNothing(t *testing.T) {
	s := service(t.TempDir(), "darwin")
	r := withReplay(t, s, twoResults...)
	write(s, "POST", coPath, `{"ids":["guard-unchecked","writer-no-sandbox","readonly-git-output","advisor-not-consulted","role-is-label"],"launch_held":true}`)
	if len(r.calls) != 1 {
		t.Fatalf("calls = %v for a valid accept, want 1", r.calls)
	}
	if rec := write(s, "POST", coPath, `{"ids":["guard-unchecked"],"launch_held":true}`); rec.Code != http.StatusBadRequest {
		t.Errorf("status %d for a short id list, want 400", rec.Code)
	}
	if len(r.calls) != 1 {
		t.Errorf("replay calls = %v after a refused accept, want still 1", r.calls)
	}
}
