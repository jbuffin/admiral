// Package proctree tells whether processes belong to another's process tree.
package proctree

// maxAncestors bounds a walk up the tree.
const maxAncestors = 64

// DescendsFrom is true when pids is not empty and each is root or has it among its ancestors.
func DescendsFrom(pids []int, root int, parent func(int) (int, bool)) bool {
	if len(pids) == 0 || root <= 1 {
		return false
	}
	for _, pid := range pids {
		ok := false
		for hops := 0; hops < maxAncestors && pid > 1; hops++ {
			if pid == root {
				ok = true
				break
			}
			var found bool
			if pid, found = parent(pid); !found {
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}
