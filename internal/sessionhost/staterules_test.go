package sessionhost

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

// Each state rule is pinned down to its exact argv, because an unset and an empty value read differently in tmux.
func TestStopAnsweredOptions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, value string
		want        []Option
		argv        []string // the set-option a pane write of the option makes
	}{
		{"a route answered the stop", "k3Xa9Qw2 via_station", []Option{{Name: "stop-answered", Value: "k3Xa9Qw2 via_station"}},
			[]string{"set-option", "-p", "-t", "%7", "@admiral-stop-answered", "k3Xa9Qw2 via_station"}},
		{"an empty value clears the mark", "", []Option{{Name: "stop-answered", Unset: true}},
			[]string{"set-option", "-p", "-u", "-q", "-t", "%7", "@admiral-stop-answered"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := StopAnsweredOptions(tc.value)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("StopAnsweredOptions(%q) = %+v, want %+v", tc.value, got, tc.want)
			}
			if argv := setOptionArgs("set-option", true, "%7", got[0]); !slices.Equal(argv, tc.argv) {
				t.Errorf("the write is %q, want %q", argv, tc.argv)
			}
		})
	}
}

// A hook stamps the time in UTC, whatever zone the clock is in.
func TestActivityOptionsStampsRFC3339InUTC(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 9, 10, 30, 5, 0, time.FixedZone("plus two", 2*60*60))
	want := []Option{{Name: "activity", Value: "2026-12-09T08:30:05Z"}}
	if got := ActivityOptions(at); !reflect.DeepEqual(got, want) {
		t.Errorf("ActivityOptions = %+v, want %+v", got, want)
	}
}

// Unsetting is quiet: a ship that never set the option is no error.
func TestUnsetOptionsRemovesEachNameQuietly(t *testing.T) {
	t.Parallel()
	want := []Option{{Name: "reason", Unset: true}, {Name: "state", Unset: true}}
	got := UnsetOptions("reason", "state")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("UnsetOptions = %+v, want %+v", got, want)
	}
	if argv, want := setOptionArgs("set-option", true, "%7", got[0]), []string{"set-option", "-p", "-u", "-q", "-t", "%7", "@admiral-reason"}; !slices.Equal(argv, want) {
		t.Errorf("the write is %q, want %q", argv, want)
	}
}

func TestMapOptionsUnsetsAnEmptyValueAndWritesInNameOrder(t *testing.T) {
	t.Parallel()
	want := []Option{{Name: "prs", Value: "p"}, {Name: "reviewing", Unset: true}}
	if got := MapOptions(map[string]string{"reviewing": "", "prs": "p"}); !reflect.DeepEqual(got, want) {
		t.Errorf("MapOptions = %+v, want %+v", got, want)
	}
}
