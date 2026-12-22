package github

import (
	"slices"
	"testing"
)

func TestAClientWithAFreshEnvironmentReadsItForEveryCall(t *testing.T) {
	value := "A=1"
	c := NewClient("github.com", "", nil, nil)
	c.Fresh = func() []string { return []string{value} }
	for _, want := range []string{"A=1", "A=2"} {
		value = want
		if got := c.environ("GH_TOKEN", ""); !slices.Contains(got, want) {
			t.Errorf("gh got %q, want %s", got, want)
		}
	}
}
