package sessionhost

import (
	"reflect"
	"testing"
)

// The writes of one state change, as the hooks make them: the reason first, the stop id minted on needs_you and cleared on working.
func TestStateOptions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		reason  string
		ifUnset bool
		state   string
		// the stop id's write: "mint" for a fresh id, "mint-if-unset" for one only when none stands, "unset", or "" for none
		stop string
		want []Option
	}{
		{name: "needs_you with a reason", reason: "stop", state: "needs_you", stop: "mint",
			want: []Option{{Name: "reason", Value: "stop"}, {Name: "stop-id"}, {Name: "state", Value: "needs_you"}}},
		{name: "needs_you with a reason, if unset", reason: "permission:Bash", ifUnset: true, state: "needs_you", stop: "mint-if-unset",
			want: []Option{{Name: "reason", Value: "permission:Bash", IfUnset: true}, {Name: "stop-id", IfUnset: true}, {Name: "state", Value: "needs_you"}}},
		{name: "needs_you without a reason clears it", state: "needs_you", stop: "mint",
			want: []Option{{Name: "reason", Unset: true}, {Name: "stop-id"}, {Name: "state", Value: "needs_you"}}},
		{name: "needs_you without a reason, if unset, still clears it", ifUnset: true, state: "needs_you", stop: "mint-if-unset",
			want: []Option{{Name: "reason", Unset: true}, {Name: "stop-id", IfUnset: true}, {Name: "state", Value: "needs_you"}}},
		{name: "working clears the reason and the stop id", state: "working", stop: "unset",
			want: []Option{{Name: "reason", Unset: true}, {Name: "stop-id", Unset: true}, {Name: "unsent", Unset: true}, {Name: "state", Value: "working"}}},
		{name: "working with a reason sets it and clears the stop id", reason: "why", state: "working", stop: "unset",
			want: []Option{{Name: "reason", Value: "why"}, {Name: "stop-id", Unset: true}, {Name: "unsent", Unset: true}, {Name: "state", Value: "working"}}},
		{name: "idle touches no stop id", state: "idle",
			want: []Option{{Name: "reason", Unset: true}, {Name: "state", Value: "idle"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := StateOptions(tc.reason, tc.ifUnset, tc.state)
			want := append([]Option(nil), tc.want...)
			if tc.stop == "mint" || tc.stop == "mint-if-unset" {
				if len(got) != 3 || !ValidStopID(got[1].Value) {
					t.Fatalf("StateOptions = %+v, want the stop id's value to be one NewStopID could make", got)
				}
				want[1].Value = got[1].Value
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("StateOptions(%q, %v, %q) = %+v, want %+v", tc.reason, tc.ifUnset, tc.state, got, want)
			}
		})
	}
}

// A needs_you write mints a new id each time, so an answer binds to the prompt it was posted for.
func TestStateOptionsMintsAFreshStopIDEachTime(t *testing.T) {
	t.Parallel()
	a, b := StateOptions("stop", false, "needs_you"), StateOptions("stop", false, "needs_you")
	if len(a) != 3 || len(b) != 3 || a[1].Value == b[1].Value {
		t.Errorf("two needs_you writes gave stop ids %+v and %+v, want two different ids", a, b)
	}
}
