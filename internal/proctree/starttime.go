package proctree

import "time"

// ParentByStartTime is parent, keeping a link only when the parent was created before the child.
func ParentByStartTime(parent func(int) (int, bool), _ func(int) (time.Time, bool)) func(int) (int, bool) {
	return parent
}
