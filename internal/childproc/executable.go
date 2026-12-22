package childproc

import (
	"slices"
	"strings"
)

// RunnableExts are the extensions of pathext a process can be started from, in its order; all four when it is empty.
func RunnableExts(pathext string) []string {
	all := []string{".com", ".exe", ".bat", ".cmd"}
	if pathext == "" {
		return all
	}
	var out []string
	for _, e := range strings.Split(strings.ToLower(pathext), ";") {
		if slices.Contains(all, e) {
			out = append(out, e)
		}
	}
	return out
}
