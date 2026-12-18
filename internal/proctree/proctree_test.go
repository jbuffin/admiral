package proctree

import "testing"

func TestDescendsFrom(t *testing.T) {
	parents := map[int]int{30: 20, 20: 10, 10: 2, 99: 98, 98: 2}
	parent := func(p int) (int, bool) { n, ok := parents[p]; return n, ok }
	for name, c := range map[string]struct {
		pids []int
		root int
		want bool
	}{
		"the pane itself":    {[]int{10}, 10, true},
		"a grandchild":       {[]int{30}, 10, true},
		"another pane's":     {[]int{99}, 10, false},
		"one of two is not":  {[]int{30, 99}, 10, false},
		"no listener":        {nil, 10, false},
		"an unknown process": {[]int{77}, 10, false},
		"init is no pane":    {[]int{30}, 1, false},
	} {
		if got := DescendsFrom(c.pids, c.root, parent); got != c.want {
			t.Errorf("%s: DescendsFrom = %v, want %v", name, got, c.want)
		}
	}
}
