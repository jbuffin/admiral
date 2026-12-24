package proctree

import (
	"testing"
	"time"
)

// Windows reuses pids, so a parent link counts only when the parent was created before the child.
func TestALinkCountsOnlyWhenTheParentIsOlder(t *testing.T) {
	at := func(s int) time.Time { return time.Date(2026, 1, 1, 0, 0, s, 0, time.UTC) }
	parents := map[int]int{30: 20, 20: 10, 41: 10, 51: 10, 61: 60, 60: 10, 71: 10}
	created := map[int]time.Time{10: at(1), 20: at(2), 30: at(3), 41: at(0), 51: at(1), 61: at(5), 71: at(9)}
	parent := ParentByStartTime(
		func(p int) (int, bool) { n, ok := parents[p]; return n, ok },
		func(p int) (time.Time, bool) { v, ok := created[p]; return v, ok })
	for name, c := range map[string]struct {
		pid  int
		want bool
	}{
		"each parent older":                {30, true},
		"the parent's pid was reused":      {41, false},
		"created at the same instant":      {51, false},
		"a link's creation time is unread": {61, false},
		"a direct child":                   {71, true},
	} {
		if got := DescendsFrom([]int{c.pid}, 10, parent); got != c.want {
			t.Errorf("%s: DescendsFrom = %v, want %v", name, got, c.want)
		}
	}
}
