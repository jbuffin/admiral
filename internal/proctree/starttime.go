package proctree

import "time"

// ParentByStartTime is parent, keeping a link only when the parent was created before the child.
func ParentByStartTime(parent func(int) (int, bool), created func(int) (time.Time, bool)) func(int) (int, bool) {
	return func(pid int) (int, bool) {
		n, ok := parent(pid)
		if !ok {
			return 0, false
		}
		up, upOK := created(n)
		own, ownOK := created(pid)
		if !upOK || !ownOK || !up.Before(own) {
			return 0, false
		}
		return n, true
	}
}
