package crew_test

// Two facts that differ only in case, spacing or trailing punctuation normalize to the same text.

import (
	"testing"

	"github.com/jbuffin/admiral/internal/crew"
)

func TestNormalizeFactIgnoresCaseSpacingAndTrailingPunctuationOnly(t *testing.T) {
	t.Parallel()
	const fact = "the build needs make"
	for name, other := range map[string]string{
		"case":                 "The Build needs MAKE",
		"runs of spaces":       "the  build   needs make",
		"a tab":                "the build\tneeds make",
		"outer spaces":         "  the build needs make ",
		"a trailing period":    "the build needs make.",
		"a trailing ellipsis":  "the build needs make...",
		"a trailing bang":      "the build needs make!",
		"all of them together": "  The build  needs make. ",
	} {
		if got, want := crew.NormalizeFact(other), crew.NormalizeFact(fact); got != want {
			t.Errorf("%s: NormalizeFact(%q) = %q, want it equal to %q", name, other, got, want)
		}
	}
	for _, pair := range [][2]string{
		{fact, "the build needs cmake"},
		{fact, "the buildneeds make"},
		{"run tmux, git and node", "run tmux git and node"},
		{"use go 1.2", "use go 12"},
	} {
		if crew.NormalizeFact(pair[0]) == crew.NormalizeFact(pair[1]) {
			t.Errorf("NormalizeFact makes %q and %q equal", pair[0], pair[1])
		}
	}
}
