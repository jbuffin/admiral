package github

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
)

func TestFindGhLooksOnTheEnvironmentsPathThenTheBaseEnvironments(t *testing.T) {
	for _, c := range []struct {
		name string
		env  func(dock string) []string
		want string // which folder's gh
	}{
		{"a dock's PATH", func(dock string) []string { return []string{"PATH=" + dock} }, "dock"},
		{"Windows spells it Path", func(dock string) []string {
			t.Cleanup(childenv.SetGOOS("windows"))
			return []string{"Path=" + dock}
		}, "dock"},
		{"an environment with no PATH", func(string) []string { return nil }, "fresh"},
		{"a dock's PATH with no gh", func(string) []string { return []string{"PATH=" + t.TempDir()} }, "fresh"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh, own := childenvtest.SplitPath(t)
			dock := t.TempDir()
			childenvtest.Program(t, own, "gh")
			want := map[string]string{"fresh": childenvtest.Program(t, fresh, "gh"), "dock": childenvtest.Program(t, dock, "gh")}[c.want]
			if got, err := FindGh(c.env(dock)); err != nil || !strings.EqualFold(got, want) {
				t.Errorf("FindGh = %q, %v; want %s", got, err, want)
			}
		})
	}
}
