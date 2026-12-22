package github

import (
	"context"
	"slices"
	"testing"
)

func TestAClientWithAFreshEnvironmentReadsItForEveryCall(t *testing.T) {
	value := "A=1"
	c := NewClient("github.com", "", nil, nil)
	c.Fresh = func() []string { return []string{value} }
	for _, want := range []string{"A=1", "A=2"} {
		value = want
		if got := environ(c.base(), "GH_TOKEN", ""); !slices.Contains(got, want) {
			t.Errorf("gh got %q, want %s", got, want)
		}
	}
}

// Two reads could find gh on one PATH and run it under another.
func TestOneGhCallReadsTheEnvironmentOnce(t *testing.T) {
	f := newFake(t)
	f.write(t, "token", "fake-token-work-2\n")
	reads := 0
	c := NewClient("github.com", "", nil, nil)
	c.Fresh = func() []string { reads++; return f.env }
	if _, err := c.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reads != 1 {
		t.Errorf("one gh call read the environment %d times", reads)
	}
}
